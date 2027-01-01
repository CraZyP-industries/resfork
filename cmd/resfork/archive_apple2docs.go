package main

import (
	"bufio"
	"bytes"
	"context"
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
)

// Apple II Documentation Project connector. It uses the
// mirrors.apple2.org.za HTTPS mirror. The mirror
// publishes a recursive index.txt, so search and manual matching need one
// request instead of crawling every folder. If index.txt is missing, the
// connector walks the folder listings one request at a time.

const (
	connectorApple2Docs     = "apple2-docs"
	apple2DocsName          = "Apple II Documentation Project"
	defaultApple2DocsMirror = "https://mirrors.apple2.org.za/Apple%20II%20Documentation%20Project/"
	apple2DocsTTL           = 24 * time.Hour
	apple2DocsRobotsTTL     = 24 * time.Hour
	apple2DocsPartialTTL    = 5 * time.Minute
	apple2DocsMinSpacing    = 2 * time.Second
	apple2DocsMaxCrawlDirs  = 3000
	apple2DocsMaxCrawlDepth = 12
)

type apple2DocsConnector struct{}

func init() {
	registerConnector(apple2DocsConnector{})
}

func (apple2DocsConnector) connectorID() string   { return connectorApple2Docs }
func (apple2DocsConnector) connectorName() string { return apple2DocsName }
func (apple2DocsConnector) siteURL() string       { return defaultApple2DocsMirror }
func (apple2DocsConnector) enabledIn(cfg serverConfig) bool {
	return cfg.ArchiveApple2DocsEnabled
}
func (apple2DocsConnector) caps() connectorCaps {
	return connectorCaps{Search: true, Browse: true}
}
func (apple2DocsConnector) minSpacing() time.Duration { return apple2DocsMinSpacing }

func apple2DocsMirrorBase(cfg serverConfig) (*url.URL, error) {
	raw := strings.TrimSpace(cfg.ArchiveApple2DocsMirror)
	if raw == "" {
		raw = defaultApple2DocsMirror
	}
	if !strings.HasSuffix(raw, "/") {
		raw += "/"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: archive_apple2_docs_mirror must be an HTTPS URL", errArchiveBadInput)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: archive_apple2_docs_mirror must not contain a username or password", errArchiveBadInput)
	}
	return u, nil
}

// robotsAllows reports whether robots.txt lets ResFork fetch targetPath.
// It follows the usual rules: the group naming ResFork wins, otherwise the
// "*" group applies, and the longest matching rule wins (Allow on a tie).
func robotsAllows(body []byte, targetPath string) bool {
	type rule struct {
		allow   bool
		pattern string
	}
	groups := map[string][]rule{}
	var agents []string
	inAgents := false
	body = bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF})
	sc := bufio.NewScanner(bytes.NewReader(body))
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "user-agent":
			if !inAgents {
				agents = nil
				inAgents = true
			}
			agent := robotsAgent(v)
			agents = append(agents, agent)
			if _, ok := groups[agent]; !ok {
				groups[agent] = []rule{}
			}
		case "allow", "disallow":
			inAgents = false
			if v == "" {
				continue
			}
			for _, a := range agents {
				groups[a] = append(groups[a], rule{allow: k == "allow", pattern: v})
			}
		default:
			inAgents = false
		}
	}
	rules, ok := groups["resfork"]
	if !ok {
		rules = groups["*"]
	}
	best, allowed := -1, true
	normalizedPath := normalizeRobotsPath(targetPath, false)
	for _, r := range rules {
		pattern := normalizeRobotsPath(r.pattern, true)
		if robotsMatch(pattern, normalizedPath) && (len(pattern) > best || (len(pattern) == best && r.allow)) {
			best, allowed = len(pattern), r.allow
		}
	}
	return allowed
}

// robotsAgent recognizes ResFork's product token regardless of case or version.
func robotsAgent(v string) string {
	agent := strings.ToLower(strings.TrimSpace(v))
	token := agent
	if i := strings.IndexAny(token, "/ \t"); i >= 0 {
		token = strings.TrimSpace(token[:i])
	}
	if token == "resfork" {
		return token
	}
	return agent
}

// normalizeRobotsPath puts rules and target paths into the same percent-encoded
// form while preserving wildcards and the end anchor in robots.txt rules.
func normalizeRobotsPath(s string, pattern bool) string {
	const hex = "0123456789ABCDEF"
	encode := func(b *strings.Builder, c byte) {
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	unreserved := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '-' || c == '.' || c == '_' || c == '~'
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' && i+2 < len(s) {
			hi, lo := strings.IndexByte(hex, upperHex(s[i+1])), strings.IndexByte(hex, upperHex(s[i+2]))
			if hi >= 0 && lo >= 0 {
				decoded := byte(hi<<4 | lo)
				if unreserved(decoded) {
					b.WriteByte(decoded)
				} else {
					encode(&b, decoded)
				}
				i += 2
				continue
			}
		}
		switch {
		case unreserved(c), c == '/':
			b.WriteByte(c)
		case pattern && (c == '*' || c == '$' && i == len(s)-1):
			b.WriteByte(c)
		default:
			encode(&b, c)
		}
	}
	return b.String()
}

func upperHex(c byte) byte {
	if c >= 'a' && c <= 'f' {
		return c - 'a' + 'A'
	}
	return c
}

type apple2RobotsError struct {
	path string
}

func (e *apple2RobotsError) Error() string {
	return errArchiveUnavailable.Error() + ": the mirror's robots.txt disallows " + e.path
}

func (e *apple2RobotsError) Unwrap() error { return errArchiveUnavailable }

func robotsMatch(pattern, p string) bool {
	anchored := strings.HasSuffix(pattern, "$")
	pattern = strings.TrimSuffix(pattern, "$")
	parts := strings.Split(pattern, "*")
	pos := 0
	for i, part := range parts {
		if part == "" {
			continue
		}
		if i == 0 {
			if !strings.HasPrefix(p[pos:], part) {
				return false
			}
			pos += len(part)
			continue
		}
		j := strings.Index(p[pos:], part)
		if j < 0 {
			return false
		}
		pos += j + len(part)
	}
	if anchored {
		last := parts[len(parts)-1]
		return strings.HasSuffix(p, last)
	}
	return true
}

// checkApple2DocsRobots fetches robots.txt once per day and refuses paths it disallows.
func checkApple2DocsRobots(ctx context.Context, rt *archiveRuntime, base *url.URL, rel string, isDir bool) error {
	robots := *base
	robots.Path = "/robots.txt"
	robots.RawQuery = ""
	res, err := rt.getBytes(ctx, robots.String(), "robots", apple2DocsRobotsTTL, "text/plain", sameHTTPSHost(base))
	if err != nil {
		if err == errArchiveNotFound {
			return nil
		}
		return err
	}
	target, _ := url.Parse(joinMirrorURL(base, rel, isDir))
	if !robotsAllows(res.Body, target.EscapedPath()) {
		return &apple2RobotsError{path: target.EscapedPath()}
	}
	return nil
}

func parseApple2DocsIndex(data []byte) []string {
	var out []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		line = strings.TrimPrefix(line, "./")
		if line == "" || strings.HasSuffix(line, "/") || strings.HasPrefix(line, "#") {
			continue
		}
		if _, err := cleanMirrorRelPath(line); err != nil || strings.HasPrefix(line, "/") {
			continue
		}
		if !seen[line] {
			seen[line] = true
			out = append(out, line)
		}
	}
	return out
}

// apple2DocsCrawlState serializes index builds so two callers don't crawl twice.
var apple2DocsCrawlMu sync.Mutex

// apple2DocsIndex returns the recursive file list, from cache when fresh.
func apple2DocsIndex(ctx context.Context, rt *archiveRuntime, base *url.URL) ([]string, bool, error) {
	if err := checkApple2DocsRobots(ctx, rt, base, "", true); err != nil {
		return nil, false, err
	}
	apple2DocsCrawlMu.Lock()
	defer apple2DocsCrawlMu.Unlock()

	res, err := rt.getBytes(ctx, joinMirrorURL(base, "index.txt", false), "index", apple2DocsTTL, "text/plain", sameHTTPSHost(base))
	if err == nil {
		return parseApple2DocsIndex(res.Body), res.Cached, nil
	}
	if err != errArchiveNotFound {
		return nil, false, err
	}
	// No index.txt: use a cached crawl, or walk the folders politely.
	if cached, ok := rt.cachedBytes("crawl-index"); ok {
		return parseApple2DocsIndex(cached), true, nil
	}
	files, partial, err := crawlApple2Docs(ctx, rt, base)
	if err != nil {
		return nil, false, err
	}
	ttl := apple2DocsTTL
	if partial {
		ttl = apple2DocsPartialTTL
		slog.Warn("Apple II Documentation Project crawl stopped at its folder limit; returning a partial list", "max_folders", apple2DocsMaxCrawlDirs, "cache_ttl", ttl)
	}
	rt.mu.Lock()
	rt.cachePut(rt.connID()+"|"+rt.accountKey()+"|crawl-index", []byte(strings.Join(files, "\n")), ttl)
	rt.mu.Unlock()
	return files, false, nil
}

func (rt *archiveRuntime) cachedBytes(key string) ([]byte, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if err := rt.prepare(); err != nil {
		return nil, false
	}
	return rt.cacheGet(rt.connID() + "|" + rt.accountKey() + "|" + key)
}

func crawlApple2Docs(ctx context.Context, rt *archiveRuntime, base *url.URL) ([]string, bool, error) {
	type dir struct {
		rel   string
		depth int
	}
	queue := []dir{{"", 0}}
	var files []string
	visited := 0
	partial := false
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if visited >= apple2DocsMaxCrawlDirs {
			partial = true
			break
		}
		visited++
		if err := checkApple2DocsRobots(ctx, rt, base, d.rel, true); err != nil {
			var disallowed *apple2RobotsError
			if errors.As(err, &disallowed) {
				if d.rel == "" {
					return nil, false, err
				}
				continue // Skip this folder and everything below it.
			}
			return nil, false, err
		}
		res, err := rt.getBytes(ctx, joinMirrorURL(base, d.rel, true), "dir|"+d.rel, apple2DocsTTL, "text/html", sameHTTPSHost(base))
		if err != nil {
			if err == errArchiveNotFound && d.rel != "" {
				continue
			}
			return nil, false, err
		}
		for _, e := range parseHTMLDirectoryListing(res.Body, d.rel) {
			if e.IsDir {
				if d.depth+1 <= apple2DocsMaxCrawlDepth {
					queue = append(queue, dir{e.Name, d.depth + 1})
				}
				continue
			}
			files = append(files, e.Name)
		}
	}
	return files, partial, nil
}

// lockDownloadRuntime returns with rt.mu locked once no download is in flight.
// The separate download gate leaves rt.mu available to status callbacks and
// other runtime bookkeeping during a transfer.
func (rt *archiveRuntime) lockDownloadRuntime(ctx context.Context) error {
	for {
		rt.mu.Lock()
		done := rt.downloadDone
		if done == nil {
			return nil
		}
		rt.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (apple2DocsConnector) search(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveSearchOptions) (archiveSearchResult, error) {
	base, err := apple2DocsMirrorBase(cfg)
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
	all, cached, err := apple2DocsIndex(ctx, rt, base)
	if err != nil {
		return archiveSearchResult{}, err
	}
	tokens := strings.Fields(strings.ToLower(q))
	var matched []string
	for _, p := range all {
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
	total := int64(len(matched))
	start := min((page-1)*rows, len(matched))
	end := min(start+rows, len(matched))
	hits := make([]archiveSearchHit, 0, end-start)
	for _, p := range matched[start:end] {
		dir := path.Dir(p)
		if dir == "." {
			dir = ""
		}
		hits = append(hits, archiveSearchHit{
			Identifier: dir,
			Title:      path.Base(p),
			Creator:    dir,
			MediaType:  "texts",
			ItemURL:    joinMirrorURL(base, p, false),
		})
	}
	return archiveSearchResult{
		OK: true, Connector: connectorApple2Docs, Site: apple2DocsName, SiteURL: base.String(),
		Query: opts.Query, SearchURL: base.String(), Page: page, Rows: rows, Total: total,
		Cached: cached, Results: hits,
	}, nil
}

func apple2DocsFormat(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf":
		return "PDF (saved as-is)"
	case ".txt", ".html", ".htm", ".rtf":
		return "Text (saved as-is)"
	}
	if isKeepAsIsArchiveExt(name) {
		return "ShrinkIt (saved as-is)"
	}
	return ""
}

func (apple2DocsConnector) item(ctx context.Context, rt *archiveRuntime, cfg serverConfig, id string, showDerived bool) (archiveItemResult, error) {
	base, err := apple2DocsMirrorBase(cfg)
	if err != nil {
		return archiveItemResult{}, err
	}
	rel, err := cleanMirrorRelPath(id)
	if err != nil {
		return archiveItemResult{}, err
	}
	if err := checkApple2DocsRobots(ctx, rt, base, rel, true); err != nil {
		return archiveItemResult{}, err
	}
	dirURL := joinMirrorURL(base, rel, true)
	res, err := rt.getBytes(ctx, dirURL, "dir|"+rel, apple2DocsTTL, "text/html", sameHTTPSHost(base))
	if err != nil {
		return archiveItemResult{}, err
	}
	entries := parseHTMLDirectoryListing(res.Body, rel)
	for i := range entries {
		entries[i].URL = joinMirrorURL(base, entries[i].Name, entries[i].IsDir)
		if !entries[i].IsDir {
			entries[i].Format = apple2DocsFormat(entries[i].Name)
		}
	}
	title := apple2DocsName
	if rel != "" {
		title = "Apple II Docs / " + rel
	}
	return archiveItemResult{
		OK: true, Connector: connectorApple2Docs, Site: apple2DocsName, SiteURL: base.String(),
		Identifier: rel, Title: title, ItemURL: dirURL, Access: "open",
		Note: "Documentation files are saved as-is.", Cached: res.Cached, Files: entries,
	}, nil
}

func (apple2DocsConnector) download(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveDownloadOptions) (archiveDownloadResult, error) {
	if err := rt.checkArchiveDownloadAllowed(); err != nil {
		return archiveDownloadResult{}, err
	}
	base, err := apple2DocsMirrorBase(cfg)
	if err != nil {
		return archiveDownloadResult{}, err
	}
	fileRel, err := cleanMirrorRelPath(opts.File)
	if err != nil || fileRel == "" || strings.HasSuffix(opts.File, "/") {
		return archiveDownloadResult{}, fmt.Errorf("%w: invalid file path", errArchiveBadInput)
	}
	if !strings.Contains(fileRel, "/") && opts.Identifier != "" {
		if idRel, ierr := cleanMirrorRelPath(opts.Identifier); ierr == nil && idRel != "" && idRel != fileRel {
			fileRel = idRel + "/" + fileRel
		}
	}
	if err := checkApple2DocsRobots(ctx, rt, base, fileRel, false); err != nil {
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
	allow := sameHTTPSHost(base)
	lower := strings.ToLower(fileRel)
	isHTMLName := strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm")

	if err := rt.lockDownloadRuntime(ctx); err != nil {
		return archiveDownloadResult{}, err
	}
	if err := rt.pausedErrorLocked(); err != nil {
		rt.mu.Unlock()
		return archiveDownloadResult{}, err
	}
	release, sharedErr := rt.acquireApple2Mirror(ctx, base)
	if sharedErr != nil {
		rt.mu.Unlock()
		return archiveDownloadResult{}, sharedErr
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
			if !allow(u) {
				return fmt.Errorf("Apple II Documentation Project mirror redirected to a host ResFork doesn't allow")
			}
			return nil
		},
		StatusError: rt.noteDownloadStatus,
		CheckResponse: func(resp *http.Response, tmp string) error {
			ct := resp.Header.Get("Content-Type")
			if mt, _, perr := mime.ParseMediaType(ct); perr == nil {
				ct = mt
			}
			if !isHTMLName && (strings.EqualFold(ct, "text/html") || strings.EqualFold(ct, "application/xhtml+xml") || looksLikeHTML(tmp)) {
				return fmt.Errorf("Apple II Documentation Project mirror returned a web page instead of the file")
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
		fetchResult: res, Connector: connectorApple2Docs, Site: apple2DocsName,
		Identifier: dir, File: fileRel, ItemURL: joinMirrorURL(base, fileRel, false), Access: "open",
	}, nil
}
