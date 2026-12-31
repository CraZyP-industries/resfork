package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/rsrc"
	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

const (
	defaultFetchConnectTimeout = 30 * time.Second
	defaultFetchOverallTimeout = 10 * time.Minute
	maxFetchRedirects          = 10

	finderFlagInited        uint16 = 0x0100
	finderFlagHasCustomIcon uint16 = 0x0400
	finderFlagHasBundle     uint16 = 0x2000
	finderFlagInvisible     uint16 = 0x4000
	customIconResID         int16  = -16455
)

var (
	errFetchPrivateIP = errors.New("refusing to fetch from loopback, private, or link-local IP address (set --allow-private-fetch / allow_private_fetch to allow)")
	errFetchTooLarge  = errors.New("remote file exceeds maximum download size")
	errFetchExists    = errors.New("destination file already exists (use --force to overwrite)")
)

// isBlockedFetchIP reports whether ip is a loopback, RFC1918 private,
// link-local / cloud metadata, unique-local IPv6, CGNAT, multicast, or
// unspecified address that must be blocked by default to prevent SSRF.
func isBlockedFetchIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok || !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	if addr.Is4() {
		b := addr.As4()
		if b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
			return true
		}
	}
	return false
}

func validateFetchURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported url scheme %q (only http and https are allowed)", u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, errors.New("url is missing a hostname")
	}
	return u, nil
}

// fetchTestHook redirects test requests to a local fake server. It is nil in normal use.
var fetchTestHook func(*http.Transport)

func newFetchHTTPClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   defaultFetchConnectTimeout,
		KeepAlive: 30 * time.Second,
		Control: func(network, address string, c syscall.RawConn) error {
			if allowPrivate {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("%w: bad dial address %q", errFetchPrivateIP, address)
			}
			ip := net.ParseIP(host)
			if isBlockedFetchIP(ip) {
				return fmt.Errorf("%w: %s", errFetchPrivateIP, host)
			}
			return nil
		},
	}
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   defaultFetchConnectTimeout,
		ResponseHeaderTimeout: defaultFetchConnectTimeout,
		ExpectContinueTimeout: 5 * time.Second,
		ForceAttemptHTTP2:     true,
		DisableKeepAlives:     true,
	}
	if fetchTestHook != nil {
		fetchTestHook(tr)
	}
	return &http.Client{
		Transport: tr,
		Timeout:   defaultFetchOverallTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxFetchRedirects {
				return fmt.Errorf("stopped after %d redirects", maxFetchRedirects)
			}
			if _, err := validateFetchURL(req.URL.String()); err != nil {
				return fmt.Errorf("redirect blocked: %w", err)
			}
			return nil
		},
	}
}

// cleanDerivedFilename sanitizes a filename extracted from Content-Disposition
// or a URL path, stripping any directory prefix and rejecting traversal.
func cleanDerivedFilename(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	raw = path.Base(raw)
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			continue
		}
		b.WriteRune(r)
	}
	name := strings.TrimSpace(b.String())
	if name == "" || name == "." || name == ".." {
		return "", false
	}
	cleaned, err := sanitizeUploadFilename(name)
	if err != nil {
		return "", false
	}
	return cleaned, true
}

func filenameFromHTTPResponse(resp *http.Response, fallbackURL *url.URL) string {
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if fn := params["filename"]; fn != "" {
				if cleaned, ok := cleanDerivedFilename(fn); ok {
					return cleaned
				}
			}
		}
	}
	for _, u := range []*url.URL{resp.Request.URL, fallbackURL} {
		if u == nil || u.Path == "" || strings.HasSuffix(u.Path, "/") {
			continue
		}
		base := path.Base(u.Path)
		if unesc, err := url.PathUnescape(base); err == nil {
			base = unesc
		}
		if cleaned, ok := cleanDerivedFilename(base); ok {
			return cleaned
		}
	}
	return "download.bin"
}

type fetchOptions struct {
	URL          string
	Dir          string
	Filename     string
	MaxBytes     int64
	AllowPrivate bool
	Force        bool
	ArchiveAuth  *archiveCredentials

	// UserAgent overrides the default "ResFork/<version>" request header.
	UserAgent string
	// CheckRedirect, when set, is called for every redirect target.
	CheckRedirect func(*url.URL) error
	// CheckResponse, when set, is called with the successful response and the
	// temporary file holding the complete download, before it is moved into
	// place. An error discards the download.
	CheckResponse func(resp *http.Response, tmpPath string) error
	// StatusError, when set, turns a non-success HTTP status into an error.
	// It is not called for Internet Archive login failures.
	StatusError func(resp *http.Response) error
}

// fetchHTTPError is a non-success HTTP status from a remote server.
type fetchHTTPError struct {
	Status     int
	RetryAfter string
}

func (e *fetchHTTPError) Error() string {
	return fmt.Sprintf("remote server returned HTTP %d %s", e.Status, http.StatusText(e.Status))
}

type fetchResult struct {
	URL         string `json:"url"`
	FinalURL    string `json:"final_url"`
	Path        string `json:"fetched"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type,omitempty"`
}

type fetchFixSummary struct {
	Scanned int      `json:"scanned"`
	Fixed   int      `json:"fixed"`
	Paths   []string `json:"paths,omitempty"`
}

// downloadURL fetches opts.URL safely into opts.Dir with SSRF protection, size
// capping, filename sanitization, and atomic temp-file write + rename.
func downloadURL(ctx context.Context, opts fetchOptions) (result fetchResult, retErr error) {
	defer func() {
		if retErr != nil {
			retErr = opts.ArchiveAuth.redactError(retErr)
		}
	}()
	parsed, err := validateFetchURL(opts.URL)
	if err != nil {
		return fetchResult{}, err
	}
	if opts.Dir == "" {
		return fetchResult{}, errors.New("destination directory is required")
	}
	st, err := os.Stat(opts.Dir)
	if err != nil {
		return fetchResult{}, err
	}
	if !st.IsDir() {
		return fetchResult{}, fmt.Errorf("%s is not a directory", opts.Dir)
	}

	var explicitName string
	if strings.TrimSpace(opts.Filename) != "" {
		explicitName, err = sanitizeUploadFilename(opts.Filename)
		if err != nil {
			return fetchResult{}, err
		}
	}

	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 512 << 20
	}

	client := newFetchHTTPClient(opts.AllowPrivate)
	var authTransport *archiveTransport
	if opts.ArchiveAuth != nil {
		authTransport = &archiveTransport{
			base:   client.Transport,
			creds:  opts.ArchiveAuth,
			active: archiveAuthAllowed(parsed),
		}
		client.Transport = authTransport
	}
	checkRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := checkRedirect(req, via); err != nil {
			return err
		}
		if len(via) > 0 && isArchiveLogin(req.URL) && (isArchiveHost(parsed) || isArchiveHost(via[len(via)-1].URL)) {
			return archiveDeniedError(0, authTransport != nil && authTransport.sent, opts.ArchiveAuth, parsed)
		}
		if opts.CheckRedirect != nil {
			return opts.CheckRedirect(req.URL)
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return fetchResult{}, err
	}
	if opts.UserAgent != "" {
		req.Header.Set("User-Agent", opts.UserAgent)
	} else {
		req.Header.Set("User-Agent", "ResFork/"+version)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fetchResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		final := parsed
		if resp.Request != nil && resp.Request.URL != nil {
			final = resp.Request.URL
		}
		if (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) && isArchiveHost(final) {
			return fetchResult{}, archiveDeniedError(resp.StatusCode, authTransport != nil && authTransport.active, opts.ArchiveAuth, parsed)
		}
		if opts.StatusError != nil {
			return fetchResult{}, opts.StatusError(resp)
		}
		return fetchResult{}, &fetchHTTPError{Status: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
	}
	if resp.ContentLength > maxBytes {
		return fetchResult{}, fmt.Errorf("%w (%d bytes > limit %d bytes)", errFetchTooLarge, resp.ContentLength, maxBytes)
	}

	filename := explicitName
	if filename == "" {
		filename = filenameFromHTTPResponse(resp, parsed)
	}
	if opts.ArchiveAuth != nil {
		check := []string{parsed.String(), filename, resp.Header.Get("Content-Disposition"), resp.Header.Get("Content-Type")}
		if resp.Request != nil && resp.Request.URL != nil {
			check = append(check, resp.Request.URL.String(), resp.Request.URL.Path)
		}
		for _, s := range check {
			if opts.ArchiveAuth.contains(s) {
				return fetchResult{}, errors.New("refusing to save download because its URL or metadata contains Internet Archive credentials")
			}
		}
	}

	destPath := filepath.Join(opts.Dir, filename)
	if dst, serr := os.Lstat(destPath); serr == nil {
		if dst.IsDir() {
			return fetchResult{}, fmt.Errorf("%s is a directory", filename)
		}
		if dst.Mode()&os.ModeSymlink != 0 {
			return fetchResult{}, errors.New("refusing to overwrite symlink")
		}
		if !opts.Force {
			return fetchResult{}, fmt.Errorf("%w: %s", errFetchExists, filename)
		}
	} else if !errors.Is(serr, fs.ErrNotExist) {
		return fetchResult{}, serr
	}

	tmp, err := os.CreateTemp(opts.Dir, ".resfork-fetch-*.tmp")
	if err != nil {
		return fetchResult{}, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	written, err := io.Copy(tmp, io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		_ = tmp.Close()
		return fetchResult{}, fmt.Errorf("downloading %s: %w", parsed.Host, err)
	}
	if written > maxBytes {
		_ = tmp.Close()
		return fetchResult{}, fmt.Errorf("%w (limit %d bytes)", errFetchTooLarge, maxBytes)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fetchResult{}, err
	}
	if err := tmp.Close(); err != nil {
		return fetchResult{}, err
	}
	_ = os.Chmod(tmpPath, 0o644)

	if opts.CheckResponse != nil {
		if err := opts.CheckResponse(resp, tmpPath); err != nil {
			return fetchResult{}, err
		}
	}

	if err := moveOutputFile(tmpPath, destPath, opts.Force); err != nil {
		if errors.Is(err, fork.ErrExists) && !opts.Force {
			return fetchResult{}, fmt.Errorf("%w: %s", errFetchExists, filename)
		}
		return fetchResult{}, err
	}
	cleanup = false

	finalURL := parsed.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	ct := resp.Header.Get("Content-Type")
	if mt, _, perr := mime.ParseMediaType(ct); perr == nil && mt != "" {
		ct = mt
	}

	return fetchResult{
		URL:         parsed.String(),
		FinalURL:    finalURL,
		Path:        destPath,
		Name:        filename,
		Size:        written,
		ContentType: ct,
	}, nil
}

// repairDownloadedFile applies Type/Creator detection and Classic Mac Finder
// icon/bundle flag repairs (HasBundle/Inited for BNDL resources, HasCustomIcon
// for -16455 custom icon resources, and Invisible on Icon\r) to one file.
func repairDownloadedFile(path, backend string, det *typecreator.Detector) (bool, error) {
	if isSidecarPath(path) {
		return false, nil
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false, err
	}
	if fork.IsAppleIIFile(path) {
		return false, nil
	}
	obj, err := fork.Load(path)
	if err != nil {
		return false, err
	}

	fi := obj.Meta.FinderInfo
	changed := false

	// 1. Fill missing Type / Creator codes via built-in + custom rules.
	curT, curC := fi.Type(), fi.Creator()
	if det != nil && (!obj.Meta.HasFinder || fork.IsBlank(curT) || fork.IsBlank(curC)) {
		if err := fork.LoadData(obj); err == nil {
			if m, ok := det.Detect(filepath.Base(path), obj.DataFork); ok {
				newT, newC := m.Type, m.Creator
				if obj.Meta.HasFinder {
					if !fork.IsBlank(curT) {
						newT = curT
					}
					if !fork.IsBlank(curC) {
						newC = curC
					}
				}
				if !obj.Meta.HasFinder || newT != curT || newC != curC {
					_ = fi.SetType(newT)
					_ = fi.SetCreator(newC)
					changed = true
				}
			}
		}
	}

	// 2. Repair Finder icon & bundle flags from the resource fork.
	flags := fi.Flags()
	newFlags := flags
	if len(obj.Meta.ResourceFork) > 0 {
		if rf, perr := rsrc.Parse(obj.Meta.ResourceFork); perr == nil {
			hasBNDL := len(rf.ByType("BNDL")) > 0
			if hasBNDL {
				if newFlags&finderFlagHasBundle == 0 {
					newFlags |= finderFlagHasBundle
				}
				if newFlags&finderFlagInited != 0 {
					newFlags &^= finderFlagInited
				}
			}
			hasCustomIcon := false
			for _, iconType := range []string{"ICN#", "icl8", "icl4", "ics#", "ics8", "ics4", "icns"} {
				for _, res := range rf.ByType(iconType) {
					if res.ID == customIconResID {
						hasCustomIcon = true
						break
					}
				}
				if hasCustomIcon {
					break
				}
			}
			if hasCustomIcon {
				newFlags |= finderFlagHasCustomIcon
			} else if newFlags&finderFlagHasCustomIcon != 0 {
				newFlags &^= finderFlagHasCustomIcon
			}
		}
	}
	if filepath.Base(path) == "Icon\r" && newFlags&finderFlagInvisible == 0 {
		newFlags |= finderFlagInvisible
	}
	if newFlags != flags {
		fi.SetFlags(newFlags)
		changed = true
	}

	if !changed {
		return false, nil
	}

	be, style, err := fork.ChooseBackend(path, backend)
	if err != nil {
		return false, err
	}
	if err := fork.StoreMeta(path, be, style, fork.Meta{FinderInfo: fi, HasFinder: true}); err != nil {
		return false, err
	}
	return true, nil
}

// collectFixTargets collects regular non-sidecar files to repair after a fetch
// (either the unpacked outputs, or the fetched file itself).
func collectFixTargets(fetchedPath string, ures *unpackResult) []string {
	seen := map[string]bool{}
	var targets []string
	addPath := func(p string) {
		if p == "" {
			return
		}
		st, err := os.Lstat(p)
		if err != nil {
			return
		}
		if st.IsDir() {
			_ = filepath.WalkDir(p, func(wp string, d fs.DirEntry, werr error) error {
				if werr != nil || d.IsDir() || isSidecarPath(wp) {
					return nil
				}
				if d.Type()&os.ModeSymlink != 0 {
					return nil
				}
				if !seen[wp] {
					seen[wp] = true
					targets = append(targets, wp)
				}
				return nil
			})
			return
		}
		if st.Mode().IsRegular() && !isSidecarPath(p) && !seen[p] {
			seen[p] = true
			targets = append(targets, p)
		}
	}

	if ures != nil {
		if len(ures.Entries) > 0 {
			for _, e := range ures.Entries {
				if !e.IsDir && e.Output != "" {
					addPath(e.Output)
				}
			}
		}
		if ures.Output != "" {
			addPath(ures.Output)
		}
	} else {
		addPath(fetchedPath)
	}
	return targets
}

func runAutoFixAfterFetch(fetchedPath string, ures *unpackResult, backend string, det *typecreator.Detector, relFn func(string) string) fetchFixSummary {
	targets := collectFixTargets(fetchedPath, ures)
	summary := fetchFixSummary{Scanned: len(targets)}
	for _, p := range targets {
		fixed, err := repairDownloadedFile(p, backend, det)
		if err == nil && fixed {
			summary.Fixed++
			if relFn != nil {
				summary.Paths = append(summary.Paths, relFn(p))
			} else {
				summary.Paths = append(summary.Paths, p)
			}
		}
	}
	return summary
}

func cmdFetch(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("fetch", stderr)
	dir := fs.String("dir", ".", "destination directory")
	filename := fs.String("filename", "", "override output filename")
	doUnpack := fs.Bool("unpack", false, "automatically unpack the downloaded archive or container")
	doFix := fs.Bool("fix", false, "automatically repair Type/Creator codes and Classic Mac Finder icon/bundle flags on downloaded/unpacked files")
	fs.BoolVar(doFix, "auto-fix", false, "alias for --fix")
	force := fs.Bool("force", false, "overwrite existing destination file and unpacked outputs")
	backend := fs.String("backend", "xattr", "storage backend for --unpack/--fix: xattr, appledouble, dotunderscore")
	maxMB := fs.Int("max-size-mb", 512, "maximum download size in MiB")
	allowPrivate := fs.Bool("allow-private-fetch", false, "allow fetching from loopback/private/link-local IP addresses")
	asJSON := fs.Bool("json", false, "output JSON")
	archiveFile := fs.String("archive-credentials-file", "", "JSON file with your Internet Archive access and secret keys")
	archiveConfig := fs.String("config", "", "config file to read Internet Archive credentials from")
	anonymous := fs.Bool("anonymous", false, "download without Internet Archive account credentials")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("fetch needs exactly one URL")
	}
	if *maxMB <= 0 {
		return errors.New("--max-size-mb must be positive")
	}
	switch *backend {
	case "xattr", "appledouble", "dotunderscore":
	default:
		return fmt.Errorf("unknown backend %q (want xattr, appledouble, or dotunderscore)", *backend)
	}

	var archiveCreds *archiveCredentials
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["archive-credentials-file"] && *archiveFile == "" {
		return errors.New("--archive-credentials-file needs a path")
	}
	if set["config"] && *archiveConfig == "" {
		return errors.New("--config needs a path")
	}
	if !*anonymous {
		if u, e := validateFetchURL(pos[0]); e == nil && isArchiveHost(u) {
			cfg := defaultServerConfig()
			if *archiveConfig != "" {
				if err := loadConfigFile(*archiveConfig, &cfg); err != nil {
					return err
				}
			}
			cfg.ArchiveAuth.FlagFile = *archiveFile
			// A server-only writable store can also be read by the CLI when
			// the user explicitly supplies the same config file.
			archiveCreds, _, err = cfg.ArchiveAuth.resolve()
			if err != nil {
				return err
			}
		}
	}

	res, err := downloadURL(context.Background(), fetchOptions{
		ArchiveAuth:  archiveCreds,
		URL:          pos[0],
		Dir:          *dir,
		Filename:     *filename,
		MaxBytes:     int64(*maxMB) << 20,
		AllowPrivate: *allowPrivate,
		Force:        *force,
	})
	if err != nil {
		return err
	}

	var ures *unpackResult
	if *doUnpack {
		u, uerr := unpackOne(res.Path, "", *backend, sidecarStyleFor(*backend), false, *force, io.Discard, true)
		if uerr != nil {
			if *asJSON {
				_ = writeJSON(stdout, map[string]any{
					"ok":      false,
					"fetched": res.Path,
					"name":    res.Name,
					"size":    res.Size,
					"url":     res.URL,
					"error":   "unpack failed: " + uerr.Error(),
				})
			}
			return fmt.Errorf("fetched %s but unpack failed: %w", res.Path, uerr)
		}
		ures = &u
	}

	var fixSummary *fetchFixSummary
	if *doFix {
		s := runAutoFixAfterFetch(res.Path, ures, *backend, typecreator.New(), nil)
		fixSummary = &s
	}

	if *asJSON {
		out := map[string]any{
			"ok":           true,
			"url":          res.URL,
			"final_url":    res.FinalURL,
			"fetched":      res.Path,
			"name":         res.Name,
			"size":         res.Size,
			"content_type": res.ContentType,
		}
		if ures != nil {
			out["unpack"] = ures
		}
		if fixSummary != nil {
			out["fix"] = fixSummary
			out["fixed"] = fixSummary.Fixed
		}
		return writeJSON(stdout, out)
	}
	fmt.Fprintf(stdout, "fetched %s -> %s (%d bytes)\n", res.FinalURL, res.Path, res.Size)
	if ures != nil {
		fmt.Fprintf(stdout, "unpacked %s -> %s [%s]\n", ures.Path, ures.Output, ures.Backend)
	}
	if fixSummary != nil {
		fmt.Fprintf(stdout, "fixed %d/%d file(s)\n", fixSummary.Fixed, fixSummary.Scanned)
	}
	return nil
}

// handleFetch serves POST /api/fetch.
// Body: {"url": "https://...", "dir": "<optional relpath>", "filename": "<optional>", "unpack": true|false, "auto_fix": true|false, "force": true|false, "backend": "<optional>"}
func (d *daemon) handleFetch(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	rawURL := strings.TrimSpace(p.str("url"))
	if _, err := validateFetchURL(rawURL); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}

	dir := strings.TrimSpace(p.str("dir"))
	destDir, err := d.resolveUploadDir(dir)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}

	explicitName := strings.TrimSpace(p.str("filename"))
	if explicitName != "" {
		explicitName, err = sanitizeUploadFilename(explicitName)
		if err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
	}

	backend := strings.TrimSpace(p.str("backend"))
	if backend == "" {
		backend = d.cfg.Backend
	}
	switch backend {
	case "xattr", "appledouble", "dotunderscore":
	default:
		apiError(w, http.StatusBadRequest, fmt.Errorf("unknown backend %q (want xattr, appledouble, or dotunderscore)", backend))
		return
	}

	var archiveCreds *archiveCredentials
	if u, e := validateFetchURL(rawURL); e == nil && isArchiveHost(u) && !p.boolean("anonymous") {
		archiveCreds, _, err = d.loadArchiveCredentials()
		if err != nil {
			apiError(w, http.StatusInternalServerError, err)
			return
		}
	}

	force := p.boolean("force")
	doUnpack := p.boolean("unpack")
	doFix := p.boolean("auto_fix") || p.boolean("fix")

	res, err := downloadURL(r.Context(), fetchOptions{
		ArchiveAuth:  archiveCreds,
		URL:          rawURL,
		Dir:          destDir,
		Filename:     explicitName,
		MaxBytes:     d.maxUploadBytes(),
		AllowPrivate: d.cfg.AllowPrivateFetch,
		Force:        force,
	})
	if err != nil {
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, errFetchPrivateIP):
			status = http.StatusForbidden
		case errors.Is(err, errFetchTooLarge):
			status = http.StatusRequestEntityTooLarge
		case errors.Is(err, errFetchExists):
			status = http.StatusConflict
		}
		apiError(w, status, err)
		return
	}

	if !within(d.root, res.Path) {
		_ = os.Remove(res.Path)
		apiError(w, http.StatusForbidden, errOutsideRoot)
		return
	}

	rel := d.relPath(res.Path)
	if d.events != nil {
		d.events.add("info", "fetch", rel, fmt.Sprintf("fetched %d bytes from %s", res.Size, res.FinalURL))
	}

	resp := map[string]any{
		"ok":           true,
		"url":          res.URL,
		"final_url":    res.FinalURL,
		"fetched":      rel,
		"name":         res.Name,
		"size":         res.Size,
		"content_type": res.ContentType,
	}

	var uresPtr *unpackResult
	if doUnpack {
		d.opMu.Lock()
		ures, uerr := unpackOne(res.Path, "", backend, sidecarStyleFor(backend), false, force, io.Discard, true)
		d.opMu.Unlock()
		if uerr != nil {
			writeAPIJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"ok":           false,
				"url":          res.URL,
				"final_url":    res.FinalURL,
				"fetched":      rel,
				"name":         res.Name,
				"size":         res.Size,
				"content_type": res.ContentType,
				"error":        "unpack failed: " + uerr.Error(),
			})
			return
		}
		// Keep absolute paths for auto-fix before rewriting to relative paths for JSON.
		absUnpack := ures
		uresPtr = &absUnpack

		ures.Path = d.relPath(res.Path)
		ures.Output = d.relPath(ures.Output)
		if d.events != nil {
			d.events.add("info", "unpack", ures.Path, "-> "+ures.Output+" ["+ures.Backend+"]")
		}
		resp["unpack"] = ures
	}

	if doFix {
		d.opMu.Lock()
		fixSummary := runAutoFixAfterFetch(res.Path, uresPtr, backend, d.detector(), d.relPath)
		d.opMu.Unlock()
		resp["fix"] = fixSummary
		resp["fixed"] = fixSummary.Fixed
		if fixSummary.Fixed > 0 && d.events != nil {
			d.events.add("info", "fetch-fix", rel, fmt.Sprintf("auto-fixed %d/%d file(s)", fixSummary.Fixed, fixSummary.Scanned))
		}
	}

	writeAPIJSON(w, http.StatusOK, resp)
}
