package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Apple II Diskware connector. The default mirror has no index.txt: missing
// files redirect to /?404=<name>, which returns an HTML page. Search therefore
// walks folder listings and caches the resulting list for 24 hours.

const (
	connectorApple2Diskware     = "apple2-diskware"
	apple2DiskwareName          = "Apple II Diskware"
	defaultApple2DiskwareMirror = "https://mirrors.apple2.org.za/Apple%20II%20Diskware/"
	apple2DiskwareTTL           = 24 * time.Hour
	apple2DiskwareMinSpacing    = 2 * time.Second
	apple2DiskwareMaxCrawlDirs  = 3000
	apple2DiskwareMaxCrawlDepth = 12
)

type apple2DiskwareConnector struct{}

func init() { registerConnector(apple2DiskwareConnector{}) }

func (apple2DiskwareConnector) connectorID() string   { return connectorApple2Diskware }
func (apple2DiskwareConnector) connectorName() string { return apple2DiskwareName }
func (apple2DiskwareConnector) siteURL() string       { return defaultApple2DiskwareMirror }
func (apple2DiskwareConnector) enabledIn(cfg serverConfig) bool {
	return cfg.ArchiveApple2DiskwareEnabled
}
func (apple2DiskwareConnector) caps() connectorCaps {
	return connectorCaps{Search: true, Browse: true}
}
func (apple2DiskwareConnector) minSpacing() time.Duration { return apple2DiskwareMinSpacing }

func apple2DiskwareMirrorBase(cfg serverConfig) (*url.URL, error) {
	raw := strings.TrimSpace(cfg.ArchiveApple2DiskwareMirror)
	if raw == "" {
		raw = defaultApple2DiskwareMirror
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: archive_apple2_diskware_mirror must be an HTTPS URL", errArchiveBadInput)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: archive_apple2_diskware_mirror must not contain a username or password", errArchiveBadInput)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, fmt.Errorf("%w: archive_apple2_diskware_mirror must not contain a query or fragment", errArchiveBadInput)
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
		u.RawPath = ""
	}
	return u, nil
}

func apple2DiskwarePath(p string) (string, error) {
	if strings.HasPrefix(strings.TrimSpace(p), "/") {
		return "", fmt.Errorf("%w: invalid path %q", errArchiveBadInput, p)
	}
	rel, err := cleanMirrorRelPath(p)
	if err != nil || rel == "" {
		return rel, err
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: invalid path %q", errArchiveBadInput, p)
		}
	}
	for _, r := range rel {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: invalid path %q", errArchiveBadInput, p)
		}
	}
	return rel, nil
}

type apple2DiskwareRobots struct{ body []byte }

type mirrorRedirectKey struct{}

type mirrorRedirectHook func(req *http.Request) error

func apple2DiskwareMissingRedirect(u *url.URL) bool {
	return u != nil && (u.Path == "/" || u.Path == "") && u.Query().Has("404")
}

func apple2DiskwareInCollection(base, u *url.URL) bool {
	if u == nil || !sameHTTPSHost(base)(u) || u.User != nil {
		return false
	}
	clean := path.Clean(u.Path)
	if strings.HasSuffix(u.Path, "/") && clean != "/" {
		clean += "/"
	}
	return clean == strings.TrimSuffix(base.Path, "/") || strings.HasPrefix(clean, base.Path)
}

func (r apple2DiskwareRobots) check(base *url.URL, rel string, isDir bool) error {
	check := func(p string, dir bool) error {
		u, err := url.Parse(joinMirrorURL(base, p, dir))
		if err != nil {
			return fmt.Errorf("%w: invalid mirror path", errArchiveBadInput)
		}
		if !robotsAllows(r.body, u.EscapedPath()) {
			return &apple2RobotsError{path: u.EscapedPath()}
		}
		return nil
	}
	if err := check("", true); err != nil {
		return err
	}
	if rel == "" {
		return nil
	}
	parts := strings.Split(rel, "/")
	for i := range parts {
		if err := check(strings.Join(parts[:i+1], "/"), i < len(parts)-1 || isDir); err != nil {
			return err
		}
	}
	return nil
}

func isApple2DiskwareRobotsError(err error) bool {
	var e *apple2RobotsError
	return errors.As(err, &e)
}

func (rt *archiveRuntime) ensureApple2DiskwareSpacing() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.settings.MinSpacing < apple2DiskwareMinSpacing {
		rt.settings.MinSpacing = apple2DiskwareMinSpacing
	}
}

func (rt *archiveRuntime) apple2DiskwareRedirect(ctx context.Context, base, u *url.URL, robots apple2DiskwareRobots) error {
	if apple2DiskwareMissingRedirect(u) {
		return errArchiveNotFound
	}
	if !apple2DiskwareInCollection(base, u) {
		return fmt.Errorf("Apple II Diskware mirror redirected to a location ResFork doesn't allow")
	}
	rel := strings.Trim(strings.TrimPrefix(u.Path, base.Path), "/")
	if u.Path == strings.TrimSuffix(base.Path, "/") {
		rel = ""
	}
	if err := robots.check(base, rel, strings.HasSuffix(u.Path, "/")); err != nil {
		return err
	}
	// A followed redirect is another request; keep the minimum spacing.
	return rt.sleep(ctx, apple2DiskwareMinSpacing)
}

func (rt *archiveRuntime) apple2DiskwareGet(ctx context.Context, base *url.URL, rel string, isDir bool, kind string, robots apple2DiskwareRobots) (archiveHTTPResult, error) {
	if err := robots.check(base, rel, isDir); err != nil {
		return archiveHTTPResult{}, err
	}
	raw := joinMirrorURL(base, rel, isDir)
	hook := mirrorRedirectHook(func(req *http.Request) error {
		return rt.apple2DiskwareRedirect(ctx, base, req.URL, robots)
	})
	accept := "text/html"
	if !isDir {
		accept = "text/plain"
	}
	res, err := rt.getBytes(context.WithValue(ctx, mirrorRedirectKey{}, hook), raw, kind+"|"+raw, apple2DiskwareTTL, accept, sameHTTPSHost(base))
	if errors.Is(err, errArchiveNotFound) {
		return archiveHTTPResult{}, errArchiveNotFound
	}
	var robotsErr *apple2RobotsError
	if errors.As(err, &robotsErr) {
		return archiveHTTPResult{}, robotsErr
	}
	return res, err
}

func loadApple2DiskwareRobots(ctx context.Context, rt *archiveRuntime, base *url.URL) (apple2DiskwareRobots, error) {
	robots := *base
	robots.Path = "/robots.txt"
	robots.RawPath = ""
	robots.RawQuery = ""
	raw := robots.String()
	hook := mirrorRedirectHook(func(req *http.Request) error {
		if req.URL.User != nil {
			return fmt.Errorf("Apple II Diskware mirror redirected robots.txt to a URL with credentials")
		}
		return rt.sleep(ctx, apple2DiskwareMinSpacing)
	})
	res, err := rt.getBytes(context.WithValue(ctx, mirrorRedirectKey{}, hook), raw, "robots|"+raw, apple2DiskwareTTL, "text/plain", sameHTTPSHost(base))
	if err != nil {
		if errors.Is(err, errArchiveNotFound) {
			return apple2DiskwareRobots{}, nil
		}
		return apple2DiskwareRobots{}, err
	}
	return apple2DiskwareRobots{body: res.Body}, nil
}

func apple2DiskwareIsHTML(ct string, body []byte) bool {
	if mt, _, err := mime.ParseMediaType(ct); err == nil {
		ct = mt
	}
	if strings.EqualFold(ct, "text/html") || strings.EqualFold(ct, "application/xhtml+xml") {
		return true
	}
	head := strings.ToLower(strings.TrimSpace(string(bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF}))))
	return strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html")
}

type apple2DiskwareIndexData struct {
	Files   []string `json:"files"`
	Partial bool     `json:"partial,omitempty"`
}

var apple2DiskwareIndexMu sync.Mutex

func apple2DiskwareIndex(ctx context.Context, rt *archiveRuntime, base *url.URL) (apple2DiskwareIndexData, apple2DiskwareRobots, bool, error) {
	robots, err := loadApple2DiskwareRobots(ctx, rt, base)
	if err != nil {
		return apple2DiskwareIndexData{}, robots, false, err
	}
	if err := robots.check(base, "", true); err != nil {
		return apple2DiskwareIndexData{}, robots, false, err
	}
	apple2DiskwareIndexMu.Lock()
	defer apple2DiskwareIndexMu.Unlock()

	key := "search-index|" + base.String()
	if cached, ok := rt.cachedBytes(key); ok {
		var data apple2DiskwareIndexData
		if json.Unmarshal(cached, &data) == nil {
			return data, robots, true, nil
		}
	}

	var data apple2DiskwareIndexData
	useCrawl := true
	err = robots.check(base, "index.txt", false)
	if err == nil {
		var res archiveHTTPResult
		res, err = rt.apple2DiskwareGet(ctx, base, "index.txt", false, "index", robots)
		switch {
		case err == nil:
			if !apple2DiskwareIsHTML(res.Header.Get("Content-Type"), res.Body) {
				for _, p := range parseApple2DocsIndex(res.Body) {
					if clean, perr := apple2DiskwarePath(p); perr == nil && clean == p {
						data.Files = append(data.Files, p)
					}
				}
				useCrawl = false
			}
		case err != errArchiveNotFound:
			return apple2DiskwareIndexData{}, robots, false, err
		}
	} else if !isApple2DiskwareRobotsError(err) {
		return apple2DiskwareIndexData{}, robots, false, err
	}

	if useCrawl {
		data, err = crawlApple2Diskware(ctx, rt, base)
		if err != nil {
			return apple2DiskwareIndexData{}, robots, false, err
		}
	}
	ttl := apple2DiskwareTTL
	if data.Partial {
		ttl = 5 * time.Minute
		slog.Warn("Apple II Diskware crawl reached its limit; returning a partial list", "cache_ttl", ttl)
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return apple2DiskwareIndexData{}, robots, false, err
	}
	rt.mu.Lock()
	rt.cachePut(rt.connID()+"|"+rt.accountKey()+"|"+key, encoded, ttl)
	rt.mu.Unlock()
	return data, robots, false, nil
}

func crawlApple2Diskware(ctx context.Context, rt *archiveRuntime, base *url.URL) (apple2DiskwareIndexData, error) {
	type dir struct {
		rel   string
		depth int
	}
	queue := []dir{{"", 0}}
	seen := map[string]bool{"": true}
	var data apple2DiskwareIndexData
	visited := 0
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return apple2DiskwareIndexData{}, err
		}
		d := queue[0]
		queue = queue[1:]
		if visited >= apple2DiskwareMaxCrawlDirs {
			data.Partial = true
			break
		}
		visited++
		// Check robots.txt for each folder, refreshing it if it expired.
		robots, err := loadApple2DiskwareRobots(ctx, rt, base)
		if err != nil {
			return apple2DiskwareIndexData{}, err
		}
		res, err := rt.apple2DiskwareGet(ctx, base, d.rel, true, "dir", robots)
		if err != nil {
			if d.rel != "" && (err == errArchiveNotFound || isApple2DiskwareRobotsError(err)) {
				continue
			}
			return apple2DiskwareIndexData{}, err
		}
		for _, e := range parseHTMLDirectoryListing(res.Body, d.rel) {
			if clean, err := apple2DiskwarePath(e.Name); err != nil || clean == "" || clean != e.Name {
				continue
			}
			if !e.IsDir {
				data.Files = append(data.Files, e.Name)
				continue
			}
			if seen[e.Name] {
				continue
			}
			seen[e.Name] = true
			if d.depth+1 <= apple2DiskwareMaxCrawlDepth {
				queue = append(queue, dir{e.Name, d.depth + 1})
			} else {
				data.Partial = true
			}
		}
	}
	return data, nil
}

func (apple2DiskwareConnector) search(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveSearchOptions) (archiveSearchResult, error) {
	base, err := apple2DiskwareMirrorBase(cfg)
	if err != nil {
		return archiveSearchResult{}, err
	}
	q := strings.TrimSpace(opts.Query)
	if len(q) > 300 {
		return archiveSearchResult{}, fmt.Errorf("%w: search query is too long", errArchiveBadInput)
	}
	page, rows := opts.Page, opts.Rows
	if page <= 0 {
		page = 1
	}
	if rows <= 0 {
		rows = archiveDefaultRows
	}
	if rows > archiveMaxRows {
		rows = archiveMaxRows
	}
	rt.ensureApple2DiskwareSpacing()
	data, robots, cached, err := apple2DiskwareIndex(ctx, rt, base)
	if err != nil {
		return archiveSearchResult{}, err
	}
	tokens := strings.Fields(strings.ToLower(q))
	var matched []string
	for _, p := range data.Files {
		if robots.check(base, p, false) != nil {
			continue
		}
		low := strings.ToLower(p)
		ok := true
		for _, tok := range tokens {
			if !strings.Contains(low, tok) {
				ok = false
				break
			}
		}
		if ok {
			matched = append(matched, p)
		}
	}
	start := len(matched)
	if page-1 <= len(matched)/rows {
		start = min((page-1)*rows, len(matched))
	}
	end := min(start+rows, len(matched))
	hits := make([]archiveSearchHit, 0, end-start)
	for _, p := range matched[start:end] {
		dir := path.Dir(p)
		if dir == "." {
			dir = ""
		}
		hits = append(hits, archiveSearchHit{
			Identifier: dir, Title: path.Base(p), Creator: dir, MediaType: "software",
			ItemURL: joinMirrorURL(base, p, false),
		})
	}
	return archiveSearchResult{
		OK: true, Connector: connectorApple2Diskware, Site: apple2DiskwareName, SiteURL: base.String(),
		Query: opts.Query, SearchURL: base.String(), Page: page, Rows: rows, Total: int64(len(matched)),
		Cached: cached, Partial: data.Partial, Results: hits,
	}, nil
}

func apple2DiskwareFormat(name string) string {
	switch ext := strings.ToLower(path.Ext(name)); ext {
	case ".dsk", ".po", ".do", ".2mg", ".2img", ".nib", ".woz", ".dc", ".image":
		return strings.ToUpper(strings.TrimPrefix(ext, ".")) + " disk image (saved as-is)"
	case ".shk", ".sdk", ".bxy":
		return "ShrinkIt (saved as-is)"
	}
	if f := apple2DocsFormat(name); f != "" {
		return f
	}
	return "File (saved as-is)"
}

func (apple2DiskwareConnector) item(ctx context.Context, rt *archiveRuntime, cfg serverConfig, id string, showDerived bool) (archiveItemResult, error) {
	base, err := apple2DiskwareMirrorBase(cfg)
	if err != nil {
		return archiveItemResult{}, err
	}
	rel, err := apple2DiskwarePath(id)
	if err != nil {
		return archiveItemResult{}, err
	}
	rt.ensureApple2DiskwareSpacing()
	robots, err := loadApple2DiskwareRobots(ctx, rt, base)
	if err != nil {
		return archiveItemResult{}, err
	}
	res, err := rt.apple2DiskwareGet(ctx, base, rel, true, "dir", robots)
	if err != nil {
		return archiveItemResult{}, err
	}
	entries := []archiveItemFile{}
	for _, e := range parseHTMLDirectoryListing(res.Body, rel) {
		if clean, err := apple2DiskwarePath(e.Name); err != nil || clean == "" || clean != e.Name {
			continue
		}
		e.URL = joinMirrorURL(base, e.Name, e.IsDir)
		if !e.IsDir {
			e.Format = apple2DiskwareFormat(e.Name)
		}
		entries = append(entries, e)
	}
	title := apple2DiskwareName
	if rel != "" {
		title = apple2DiskwareName + " / " + rel
	}
	return archiveItemResult{
		OK: true, Connector: connectorApple2Diskware, Site: apple2DiskwareName, SiteURL: base.String(),
		Identifier: rel, Title: title, ItemURL: joinMirrorURL(base, rel, true), Access: "open",
		Note:   "Disk images and archives are saved as-is. Rights to the software remain with the original rights holders.",
		Cached: res.Cached, Files: entries,
	}, nil
}

func (apple2DiskwareConnector) download(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveDownloadOptions) (archiveDownloadResult, error) {
	if err := rt.checkArchiveDownloadAllowed(); err != nil {
		return archiveDownloadResult{}, err
	}
	base, err := apple2DiskwareMirrorBase(cfg)
	if err != nil {
		return archiveDownloadResult{}, err
	}
	fileRel, err := apple2DiskwarePath(opts.File)
	if err != nil || fileRel == "" || strings.HasSuffix(opts.File, "/") {
		return archiveDownloadResult{}, fmt.Errorf("%w: invalid file path", errArchiveBadInput)
	}
	if !strings.Contains(fileRel, "/") && opts.Identifier != "" {
		idRel, ierr := apple2DiskwarePath(opts.Identifier)
		if ierr != nil {
			return archiveDownloadResult{}, ierr
		}
		if idRel != "" && idRel != fileRel {
			fileRel = idRel + "/" + fileRel
		}
	}
	rt.ensureApple2DiskwareSpacing()
	robots, err := loadApple2DiskwareRobots(ctx, rt, base)
	if err != nil {
		return archiveDownloadResult{}, err
	}
	if err := robots.check(base, fileRel, false); err != nil {
		return archiveDownloadResult{}, err
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 512 << 20
	}
	filename := opts.Filename
	if filename == "" {
		var ok bool
		filename, ok = cleanDerivedFilename(path.Base(fileRel))
		if !ok {
			return archiveDownloadResult{}, fmt.Errorf("%w: can't make a safe file name from %q", errArchiveBadInput, fileRel)
		}
	}
	lower := strings.ToLower(fileRel)
	isHTMLName := strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm")

	if err := rt.lockDownloadRuntime(ctx); err != nil {
		return archiveDownloadResult{}, err
	}
	if err := rt.pausedErrorLocked(); err != nil {
		rt.mu.Unlock()
		return archiveDownloadResult{}, err
	}
	target, perr := url.Parse(joinMirrorURL(base, fileRel, false))
	if perr != nil {
		rt.mu.Unlock()
		return archiveDownloadResult{}, fmt.Errorf("%w: invalid file path", errArchiveBadInput)
	}
	release, perr := rt.acquireApple2Mirror(ctx, target)
	if perr != nil {
		rt.mu.Unlock()
		return archiveDownloadResult{}, perr
	}
	defer release()
	err = rt.waitSpacingLocked(ctx)
	rt.last = rt.now()
	if err != nil {
		rt.mu.Unlock()
		return archiveDownloadResult{}, err
	}
	done := make(chan struct{})
	rt.downloadDone = done
	rt.mu.Unlock()
	defer func() {
		rt.mu.Lock()
		rt.last = rt.now()
		rt.downloadDone = nil
		close(done)
		rt.mu.Unlock()
	}()

	res, err := downloadURL(ctx, fetchOptions{
		URL:          joinMirrorURL(base, fileRel, false),
		Dir:          opts.Dir,
		Filename:     filename,
		MaxBytes:     maxBytes,
		AllowPrivate: rt.settings.AllowPrivate,
		Force:        opts.Force,
		UserAgent:    archiveUserAgent(),
		CheckRedirect: func(u *url.URL) error {
			return rt.apple2DiskwareRedirect(ctx, base, u, robots)
		},
		StatusError: func(resp *http.Response) error {
			if resp.StatusCode == http.StatusForbidden {
				rt.mu.Lock()
				defer rt.mu.Unlock()
				until := rt.noteBotBlockLocked()
				return fmt.Errorf("%w (HTTP 403); site refused the request, pausing until %s", errArchivePaused, until.Local().Format("3:04 PM MST"))
			}
			return rt.noteDownloadStatus(resp)
		},
		CheckResponse: func(resp *http.Response, tmp string) error {
			ct := resp.Header.Get("Content-Type")
			if mt, _, perr := mime.ParseMediaType(ct); perr == nil {
				ct = mt
			}
			if !isHTMLName && (strings.EqualFold(ct, "text/html") || strings.EqualFold(ct, "application/xhtml+xml") || looksLikeHTML(tmp)) {
				return fmt.Errorf("Apple II Diskware mirror returned a web page instead of the file")
			}
			return nil
		},
	})
	if err != nil {
		return archiveDownloadResult{}, err
	}
	dir := path.Dir(fileRel)
	if dir == "." {
		dir = ""
	}
	return archiveDownloadResult{
		fetchResult: res, Connector: connectorApple2Diskware, Site: apple2DiskwareName,
		Identifier: dir, File: fileRel, ItemURL: joinMirrorURL(base, fileRel, false), Access: "open",
	}, nil
}
