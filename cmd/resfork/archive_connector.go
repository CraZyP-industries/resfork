package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Shared archive connector framework. It is kept as small as the Internet
// Archive connector needs: a connector description, an admin switch that is
// off by default, a short-lived cache, a rate limit, and back-off after the
// site asks clients to slow down.

const (
	connectorInternetArchive = "internet-archive"

	archiveSearchTTL  = 30 * time.Minute
	archiveListingTTL = 6 * time.Hour
	archiveMaxJSON    = 8 << 20
	archiveMaxCache   = 64 << 20

	archiveBackoffStart = time.Minute
	archiveBackoffMax   = time.Hour
	archiveMinSpacing   = time.Second
)

// archiveUserAgent identifies ResFork to archive sites, with a link to the
// archive integration page.
func archiveUserAgent() string {
	return "ResFork/" + version + " (+https://crazyp-industries.github.io/resfork/archive-integration/)"
}

// connectorCaps advertises what a connector supports so the UI and CLI can adapt.
type connectorCaps struct {
	Search                 bool `json:"search"`
	Browse                 bool `json:"browse"`
	SupportsAllMedia       bool `json:"supports_all_media,omitempty"`
	SupportsDerived        bool `json:"supports_derived,omitempty"`
	SupportsAuth           bool `json:"supports_auth,omitempty"`
	SupportsFolderDownload bool `json:"supports_folder_download,omitempty"`
}

// archiveConnector describes one archive site that ResFork can search or browse.
type archiveConnector interface {
	connectorID() string
	connectorName() string
	siteURL() string
	enabledIn(cfg serverConfig) bool
}

// sourceConnector is the full runtime interface implemented by each archive connector.
type sourceConnector interface {
	archiveConnector
	caps() connectorCaps
	minSpacing() time.Duration
	search(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveSearchOptions) (archiveSearchResult, error)
	item(ctx context.Context, rt *archiveRuntime, cfg serverConfig, id string, showDerived bool) (archiveItemResult, error)
	download(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveDownloadOptions) (archiveDownloadResult, error)
}

var (
	connectorRegistryMu sync.RWMutex
	connectorRegistry   []sourceConnector
	archiveConnectors   []archiveConnector
)

// registerConnector registers a connector (called from init() in each connector file).
func registerConnector(c sourceConnector) {
	connectorRegistryMu.Lock()
	defer connectorRegistryMu.Unlock()
	for i, existing := range connectorRegistry {
		if existing.connectorID() == c.connectorID() {
			connectorRegistry[i] = c
			archiveConnectors[i] = c
			return
		}
	}
	connectorRegistry = append(connectorRegistry, c)
	archiveConnectors = append(archiveConnectors, c)
}

func findConnector(id string) (sourceConnector, bool) {
	connectorRegistryMu.RLock()
	defer connectorRegistryMu.RUnlock()
	for _, c := range connectorRegistry {
		if c.connectorID() == id {
			return c, true
		}
	}
	return nil, false
}

func listConnectors() []sourceConnector {
	connectorRegistryMu.RLock()
	defer connectorRegistryMu.RUnlock()
	out := make([]sourceConnector, len(connectorRegistry))
	copy(out, connectorRegistry)
	return out
}

func connectorDisabledError(c archiveConnector) error {
	if c == nil || c.connectorID() == connectorInternetArchive {
		return errConnectorDisabled
	}
	key := "archive_" + strings.ReplaceAll(c.connectorID(), "-", "_") + "_enabled"
	return fmt.Errorf("%w: %s is turned off; an administrator can turn it on with %s: true in the config file",
		errConnectorDisabled, c.connectorName(), key)
}

var (
	errConnectorDisabled = errors.New("Internet Archive search is turned off; an administrator can turn it on with archive_internet_archive_enabled: true in the config file")
	errArchivePaused     = errors.New("Internet Archive asked clients to slow down")
	errArchiveNotFound   = errors.New("Internet Archive item not found")
	errArchiveBadInput   = errors.New("invalid archive request")
)

// archiveSettings are the per-process settings shared by the CLI and server.
type archiveSettings struct {
	ConnectorID  string
	Enabled      bool
	MinSpacing   time.Duration
	CacheDir     string
	AllowPrivate bool
	MaxBytes     int64
	Creds        *archiveCredentials
	Roots        []string // directories the cache must stay outside of
}

func (rt *archiveRuntime) connID() string {
	if rt.settings.ConnectorID != "" {
		return rt.settings.ConnectorID
	}
	return connectorInternetArchive
}

func (rt *archiveRuntime) spacing() time.Duration {
	if rt.settings.MinSpacing > 0 {
		return rt.settings.MinSpacing
	}
	return archiveMinSpacing
}

func (rt *archiveRuntime) pauseFilename() string {
	return rt.connID() + "-pause.json"
}

// archiveRuntime holds the cache, rate limit and pause state for connectors.
type archiveRuntime struct {
	mu           sync.Mutex
	settings     archiveSettings
	mem          map[string]archiveCacheEntry
	memSize      int64
	last         time.Time
	downloadDone chan struct{} // non-nil during an Apple II download; guarded by mu
	pause        archivePause
	loaded       bool
	now          func() time.Time
	sleep        func(context.Context, time.Duration) error
}

type archiveCacheEntry struct {
	Body    []byte    `json:"body"`
	Expires time.Time `json:"expires"`
	Stored  time.Time `json:"stored"`
}

type archivePause struct {
	Until    time.Time `json:"until"`
	Failures int       `json:"failures"`
	Reason   string    `json:"reason,omitempty"`
}

func newArchiveRuntime(s archiveSettings) *archiveRuntime {
	return &archiveRuntime{settings: s, mem: map[string]archiveCacheEntry{}, now: time.Now, sleep: sleepContext}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func defaultArchiveCacheDir() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		return ""
	}
	return filepath.Join(base, "resfork", "archive")
}

// prepare checks the cache directory and loads a saved pause once.
func (rt *archiveRuntime) prepare() error {
	if rt.loaded {
		return nil
	}
	rt.loaded = true
	dir := rt.settings.CacheDir
	if dir == "" {
		return nil
	}
	for _, root := range rt.settings.Roots {
		if root == "" {
			continue
		}
		if err := checkArchivePathOutside(dir, root); err != nil {
			rt.settings.CacheDir = ""
			return errors.New("archive_cache_dir must be outside the share root and watch directories")
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		// Fall back to an in-memory cache.
		rt.settings.CacheDir = ""
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, rt.pauseFilename()))
	if err == nil && len(data) < 4096 {
		var p archivePause
		if json.Unmarshal(data, &p) == nil {
			rt.pause = p
		}
	}
	return nil
}

func (rt *archiveRuntime) savePauseLocked() {
	dir := rt.settings.CacheDir
	if dir == "" {
		return
	}
	data, _ := json.Marshal(rt.pause)
	tmp, err := os.CreateTemp(dir, ".pause-*.tmp")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	_ = os.Chmod(tmp.Name(), 0o600)
	_ = os.Rename(tmp.Name(), filepath.Join(dir, rt.pauseFilename()))
}

func (rt *archiveRuntime) accountKey() string {
	c := rt.settings.Creds
	if c == nil || c.data == nil {
		return "anonymous"
	}
	sum := sha256.Sum256([]byte(c.data.AccessKey + "\x00" + c.data.CookieUser))
	return "account-" + hex.EncodeToString(sum[:8])
}

func (rt *archiveRuntime) cachePath(key string) string {
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:]) + ".json"
	if strings.HasPrefix(key, connectorApple2Diskware+"|") {
		name = "apple2-diskware-" + name
	}
	return filepath.Join(rt.settings.CacheDir, "cache", name)
}

func (rt *archiveRuntime) cacheGet(key string) ([]byte, bool) {
	now := rt.now()
	if e, ok := rt.mem[key]; ok {
		if now.Before(e.Expires) {
			return e.Body, true
		}
		delete(rt.mem, key)
		rt.memSize -= int64(len(e.Body))
	}
	if rt.settings.CacheDir == "" {
		return nil, false
	}
	data, err := os.ReadFile(rt.cachePath(key))
	if err != nil || int64(len(data)) > archiveMaxJSON+4096 {
		return nil, false
	}
	var e archiveCacheEntry
	if json.Unmarshal(data, &e) != nil || !now.Before(e.Expires) {
		_ = os.Remove(rt.cachePath(key))
		return nil, false
	}
	rt.memPutLocked(key, e)
	return e.Body, true
}

func (rt *archiveRuntime) memPutLocked(key string, e archiveCacheEntry) {
	if old, ok := rt.mem[key]; ok {
		rt.memSize -= int64(len(old.Body))
	}
	rt.mem[key] = e
	rt.memSize += int64(len(e.Body))
	for rt.memSize > archiveMaxCache/4 && len(rt.mem) > 1 {
		var oldestKey string
		var oldest time.Time
		for k, v := range rt.mem {
			if oldestKey == "" || v.Stored.Before(oldest) {
				oldestKey, oldest = k, v.Stored
			}
		}
		rt.memSize -= int64(len(rt.mem[oldestKey].Body))
		delete(rt.mem, oldestKey)
	}
}

func (rt *archiveRuntime) cachePut(key string, body []byte, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	now := rt.now()
	e := archiveCacheEntry{Body: body, Expires: now.Add(ttl), Stored: now}
	rt.memPutLocked(key, e)
	dir := rt.settings.CacheDir
	if dir == "" {
		return
	}
	cdir := filepath.Join(dir, "cache")
	if os.MkdirAll(cdir, 0o700) != nil {
		return
	}
	rt.pruneDiskLocked(cdir)
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(cdir, ".cache-*.tmp")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	_ = os.Chmod(tmp.Name(), 0o600)
	_ = os.Rename(tmp.Name(), rt.cachePath(key))
}

func (rt *archiveRuntime) pruneDiskLocked(cdir string) {
	entries, err := os.ReadDir(cdir)
	if err != nil {
		return
	}
	var total int64
	type item struct {
		path string
		mod  time.Time
		size int64
	}
	var items []item
	now := rt.now()
	for _, de := range entries {
		info, err := de.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		p := filepath.Join(cdir, de.Name())
		retention := archiveListingTTL
		if strings.HasPrefix(de.Name(), "apple2-diskware-") {
			retention = apple2DiskwareTTL
		}
		if strings.HasSuffix(de.Name(), ".json") && now.Sub(info.ModTime()) > retention {
			_ = os.Remove(p)
			continue
		}
		total += info.Size()
		items = append(items, item{p, info.ModTime(), info.Size()})
	}
	for total > archiveMaxCache && len(items) > 0 {
		oldest := 0
		for i := range items {
			if items[i].mod.Before(items[oldest].mod) {
				oldest = i
			}
		}
		_ = os.Remove(items[oldest].path)
		total -= items[oldest].size
		items = append(items[:oldest], items[oldest+1:]...)
	}
}

// cacheTTL picks how long a response may be cached. A no-store response is
// not cached. A shorter max-age from the site wins.
func cacheTTL(h http.Header, def time.Duration) time.Duration {
	cc := strings.ToLower(h.Get("Cache-Control"))
	if strings.Contains(cc, "no-store") {
		return 0
	}
	for _, part := range strings.Split(cc, ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "max-age="); ok {
			if n, err := strconv.Atoi(strings.Trim(v, "\"")); err == nil && n >= 0 {
				if d := time.Duration(n) * time.Second; d < def {
					return d
				}
			}
		}
	}
	return def
}

func parseRetryAfter(v string, now time.Time) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n < 0 {
			return 0, false
		}
		return time.Duration(n) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

func jitter(d time.Duration) time.Duration {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(d/4)+1))
	if err != nil {
		return d
	}
	return d + time.Duration(n.Int64())
}

// noteThrottleLocked records a pause after 429 or 503.
func (rt *archiveRuntime) noteThrottleLocked(retryAfter string) time.Time {
	now := rt.now()
	rt.pause.Failures++
	var d time.Duration
	if ra, ok := parseRetryAfter(retryAfter, now); ok {
		d = ra
	} else {
		d = archiveBackoffStart
		for i := 1; i < rt.pause.Failures && d < archiveBackoffMax; i++ {
			d *= 2
		}
		if d > archiveBackoffMax {
			d = archiveBackoffMax
		}
		d = jitter(d)
	}
	if d > 24*time.Hour {
		d = 24 * time.Hour
	}
	rt.pause.Until = now.Add(d)
	rt.pause.Reason = "slow down"
	rt.savePauseLocked()
	return rt.pause.Until
}

func (rt *archiveRuntime) pausedErrorLocked() error {
	now := rt.now()
	if now.Before(rt.pause.Until) {
		return fmt.Errorf("%w; ResFork won't contact it again until %s, so please try again later", errArchivePaused, rt.pause.Until.Local().Format("3:04 PM MST"))
	}
	return nil
}

// archiveHTTPResult is a successful JSON response from a connector request.
type archiveHTTPResult struct {
	Body   []byte
	Header http.Header
	Cached bool
}

// getJSON performs one user-started GET to an archive.org API URL, using the
// cache, rate limit and pause rules. Credentials, when configured, are sent
// only to HTTPS archive.org hosts.
func (rt *archiveRuntime) getJSON(ctx context.Context, rawURL, cacheKey string, ttl time.Duration) (archiveHTTPResult, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.settings.Enabled {
		return archiveHTTPResult{}, errConnectorDisabled
	}
	if err := rt.prepare(); err != nil {
		return archiveHTTPResult{}, err
	}
	fullKey := rt.accountKey() + "|" + cacheKey
	if body, ok := rt.cacheGet(fullKey); ok {
		return archiveHTTPResult{Body: body, Cached: true}, nil
	}
	if err := rt.pausedErrorLocked(); err != nil {
		return archiveHTTPResult{}, err
	}
	if wait := rt.spacing() - rt.now().Sub(rt.last); !rt.last.IsZero() && wait > 0 {
		if err := rt.sleep(ctx, wait); err != nil {
			return archiveHTTPResult{}, err
		}
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || !archiveAuthAllowed(parsed) {
		return archiveHTTPResult{}, errors.New("archive connector requests must use HTTPS on archive.org")
	}
	client := newFetchHTTPClient(rt.settings.AllowPrivate)
	creds := rt.settings.Creds
	var at *archiveTransport
	if creds != nil {
		at = &archiveTransport{base: client.Transport, creds: creds, active: true}
		client.Transport = at
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxFetchRedirects {
			return fmt.Errorf("stopped after %d redirects", maxFetchRedirects)
		}
		if !archiveAuthAllowed(req.URL) || isArchiveLogin(req.URL) {
			return errors.New("Internet Archive redirected this request somewhere ResFork won't follow")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return archiveHTTPResult{}, err
	}
	req.Header.Set("User-Agent", archiveUserAgent())
	req.Header.Set("Accept", "application/json")
	rt.last = rt.now()
	resp, err := client.Do(req)
	rt.last = rt.now()
	if err != nil {
		return archiveHTTPResult{}, creds.redactError(fmt.Errorf("cannot reach Internet Archive: %w", err))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		until := rt.noteThrottleLocked(resp.Header.Get("Retry-After"))
		return archiveHTTPResult{}, fmt.Errorf("%w (HTTP %d); ResFork won't contact it again until %s, so please try again later", errArchivePaused, resp.StatusCode, until.Local().Format("3:04 PM MST"))
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		sent := at != nil && at.sent
		return archiveHTTPResult{}, creds.redactError(archiveDeniedError(resp.StatusCode, sent, creds, parsed))
	case resp.StatusCode == http.StatusNotFound:
		return archiveHTTPResult{}, errArchiveNotFound
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return archiveHTTPResult{}, fmt.Errorf("Internet Archive returned HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, archiveMaxJSON+1))
	if err != nil {
		return archiveHTTPResult{}, creds.redactError(fmt.Errorf("reading Internet Archive response: %w", err))
	}
	if len(body) > archiveMaxJSON {
		return archiveHTTPResult{}, errors.New("Internet Archive response is too large")
	}
	if creds.contains(string(body)) {
		return archiveHTTPResult{}, errors.New("refusing to use an Internet Archive response that contains your credentials")
	}
	if !json.Valid(body) {
		return archiveHTTPResult{}, errors.New("Internet Archive returned something that isn't JSON; stopping instead of trying another route")
	}
	if rt.pause.Failures > 0 {
		rt.pause = archivePause{}
		rt.savePauseLocked()
	}
	rt.cachePut(fullKey, body, cacheTTL(resp.Header, ttl))
	return archiveHTTPResult{Body: body, Header: resp.Header}, nil
}

// checkArchiveDownloadAllowed enforces the switch and pause before a download.
func (rt *archiveRuntime) checkArchiveDownloadAllowed() error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.settings.Enabled {
		return errConnectorDisabled
	}
	if err := rt.prepare(); err != nil {
		return err
	}
	return rt.pausedErrorLocked()
}

func (rt *archiveRuntime) noteDownloadStatus(resp *http.Response) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	_ = rt.prepare()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		until := rt.noteThrottleLocked(resp.Header.Get("Retry-After"))
		return fmt.Errorf("%w (HTTP %d); ResFork won't contact it again until %s, so please try again later", errArchivePaused, resp.StatusCode, until.Local().Format("3:04 PM MST"))
	}
	return &fetchHTTPError{Status: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
}


// waitSpacingLocked enforces the connector's minimum spacing between requests.
func (rt *archiveRuntime) waitSpacingLocked(ctx context.Context) error {
	if wait := rt.spacing() - rt.now().Sub(rt.last); !rt.last.IsZero() && wait > 0 {
		if err := rt.sleep(ctx, wait); err != nil {
			return err
		}
	}
	return nil
}

// noteBotBlockLocked pauses a connector for 1 hour after a 403 bot-check refusal.
func (rt *archiveRuntime) noteBotBlockLocked() time.Time {
	now := rt.now()
	rt.pause.Failures++
	rt.pause.Until = now.Add(time.Hour)
	rt.pause.Reason = "site refused request (HTTP 403)"
	rt.savePauseLocked()
	return rt.pause.Until
}

// getBytes performs one user-started GET to rawURL using the connector's cache,
// spacing, concurrency-1 lock, and pause state.
func (rt *archiveRuntime) getBytes(ctx context.Context, rawURL, cacheKey string, ttl time.Duration, accept string, allowURL func(*url.URL) bool) (archiveHTTPResult, error) {
	for {
		rt.mu.Lock()
		done := rt.downloadDone
		if done == nil {
			break
		}
		// Cached data does not contact the mirror, so it can be served during a download.
		if rt.settings.Enabled && rt.prepare() == nil {
			fullKey := rt.connID() + "|" + rt.accountKey() + "|" + cacheKey
			if body, ok := rt.cacheGet(fullKey); ok {
				rt.mu.Unlock()
				return archiveHTTPResult{Body: body, Cached: true}, nil
			}
		}
		rt.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return archiveHTTPResult{}, ctx.Err()
		}
	}
	defer rt.mu.Unlock()
	if !rt.settings.Enabled {
		return archiveHTTPResult{}, errConnectorDisabled
	}
	if err := rt.prepare(); err != nil {
		return archiveHTTPResult{}, err
	}
	fullKey := rt.connID() + "|" + rt.accountKey() + "|" + cacheKey
	if body, ok := rt.cacheGet(fullKey); ok {
		return archiveHTTPResult{Body: body, Cached: true}, nil
	}
	if err := rt.pausedErrorLocked(); err != nil {
		return archiveHTTPResult{}, err
	}
	if err := rt.waitSpacingLocked(ctx); err != nil {
		return archiveHTTPResult{}, err
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (allowURL != nil && !allowURL(parsed)) {
		return archiveHTTPResult{}, fmt.Errorf("%w: URL not allowed for connector %s", errArchiveBadInput, rt.connID())
	}
	if isApple2MirrorConnector(rt.connID()) {
		release, err := rt.acquireApple2Mirror(ctx, parsed)
		if err != nil {
			return archiveHTTPResult{}, err
		}
		defer release()
	}
	client := newFetchHTTPClient(rt.settings.AllowPrivate)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxFetchRedirects {
			return fmt.Errorf("stopped after %d redirects", maxFetchRedirects)
		}
		if allowURL != nil && !allowURL(req.URL) {
			return fmt.Errorf("connector %s redirected to a host ResFork won't follow", rt.connID())
		}
		if hook, ok := ctx.Value(mirrorRedirectKey{}).(mirrorRedirectHook); ok {
			return hook(req)
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return archiveHTTPResult{}, err
	}
	req.Header.Set("User-Agent", archiveUserAgent())
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rt.last = rt.now()
	resp, err := client.Do(req)
	rt.last = rt.now()
	if err != nil {
		return archiveHTTPResult{}, fmt.Errorf("cannot reach %s: %w", rt.connID(), err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		until := rt.noteThrottleLocked(resp.Header.Get("Retry-After"))
		return archiveHTTPResult{}, fmt.Errorf("%w (HTTP %d); ResFork won't contact it again until %s", errArchivePaused, resp.StatusCode, until.Local().Format("3:04 PM MST"))
	case resp.StatusCode == http.StatusForbidden:
		until := rt.noteBotBlockLocked()
		return archiveHTTPResult{}, fmt.Errorf("%w (HTTP 403); site refused the request, pausing until %s", errArchivePaused, until.Local().Format("3:04 PM MST"))
	case resp.StatusCode == http.StatusNotFound:
		return archiveHTTPResult{}, errArchiveNotFound
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return archiveHTTPResult{}, fmt.Errorf("%s returned HTTP %d %s", rt.connID(), resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	const maxBody = 32 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return archiveHTTPResult{}, fmt.Errorf("reading %s response: %w", rt.connID(), err)
	}
	if len(body) > maxBody {
		return archiveHTTPResult{}, fmt.Errorf("%s response is too large", rt.connID())
	}
	if rt.pause.Failures > 0 {
		rt.pause = archivePause{}
		rt.savePauseLocked()
	}
	rt.cachePut(fullKey, body, cacheTTL(resp.Header, ttl))
	return archiveHTTPResult{Body: body, Header: resp.Header}, nil
}
