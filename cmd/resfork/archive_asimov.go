package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const (
	connectorAsimov     = "asimov"
	defaultAsimovMirror = "https://mirrors.apple2.org.za/ftp.apple.asimov.net/"
	asimovTTL           = 24 * time.Hour
	asimovMinSpacing    = 2 * time.Second
)

type asimovConnector struct{}

func init() {
	registerConnector(asimovConnector{})
}

func (asimovConnector) connectorID() string   { return connectorAsimov }
func (asimovConnector) connectorName() string { return "Asimov Apple II Archive" }
func (asimovConnector) siteURL() string       { return defaultAsimovMirror }
func (asimovConnector) enabledIn(cfg serverConfig) bool {
	return cfg.ArchiveAsimovEnabled
}
func (asimovConnector) caps() connectorCaps {
	return connectorCaps{Search: true, Browse: true}
}
func (asimovConnector) minSpacing() time.Duration { return asimovMinSpacing }

func asimovMirrorBase(cfg serverConfig) (*url.URL, error) {
	raw := strings.TrimSpace(cfg.ArchiveAsimovMirror)
	if raw == "" {
		raw = defaultAsimovMirror
	}
	if !strings.HasSuffix(raw, "/") {
		raw += "/"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: archive_asimov_mirror must be an HTTPS URL", errArchiveBadInput)
	}
	return u, nil
}

func parseAsimovSiteIndex(data []byte) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		line = strings.TrimPrefix(line, "./")
		line = strings.TrimPrefix(line, "/")
		if line == "" || strings.HasSuffix(line, "/") {
			continue
		}
		if !strings.Contains(path.Base(line), ".") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func (asimovConnector) search(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveSearchOptions) (archiveSearchResult, error) {
	base, err := asimovMirrorBase(cfg)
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

	idxURL := joinMirrorURL(base, "site_index.txt", false)
	res, err := rt.getBytes(ctx, idxURL, "site_index", asimovTTL, "text/plain", sameHTTPSHost(base))
	if err != nil {
		return archiveSearchResult{}, err
	}
	all := parseAsimovSiteIndex(res.Body)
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
	start := (page - 1) * rows
	if start > len(matched) {
		start = len(matched)
	}
	end := start + rows
	if end > len(matched) {
		end = len(matched)
	}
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
			MediaType:  "software",
			ItemURL:    joinMirrorURL(base, dir, true),
		})
	}
	return archiveSearchResult{
		OK:        true,
		Connector: connectorAsimov,
		Site:      "Asimov Apple II Archive",
		SiteURL:   base.String(),
		Query:     opts.Query,
		SearchURL: base.String(),
		Page:      page,
		Rows:      rows,
		Total:     total,
		Cached:    res.Cached,
		Results:   hits,
	}, nil
}

func (asimovConnector) item(ctx context.Context, rt *archiveRuntime, cfg serverConfig, id string, showDerived bool) (archiveItemResult, error) {
	base, err := asimovMirrorBase(cfg)
	if err != nil {
		return archiveItemResult{}, err
	}
	rel, err := cleanMirrorRelPath(id)
	if err != nil {
		return archiveItemResult{}, err
	}
	dirURL := joinMirrorURL(base, rel, true)
	res, err := rt.getBytes(ctx, dirURL, "dir|"+rel, asimovTTL, "text/html", sameHTTPSHost(base))
	if err != nil {
		return archiveItemResult{}, err
	}
	entries := parseHTMLDirectoryListing(res.Body, rel)
	hasSHK := false
	for i := range entries {
		entries[i].URL = joinMirrorURL(base, entries[i].Name, entries[i].IsDir)
		if !entries[i].IsDir && isKeepAsIsArchiveExt(entries[i].Name) {
			entries[i].Format = "ShrinkIt (saved as-is)"
			hasSHK = true
		}
	}
	title := "Asimov Apple II Archive"
	if rel != "" {
		title = "Asimov / " + rel
	}
	note := ""
	if hasSHK {
		note = "ShrinkIt (.shk/.sdk/.bxy) files are kept as-is when downloaded."
	}
	return archiveItemResult{
		OK:         true,
		Connector:  connectorAsimov,
		Site:       "Asimov Apple II Archive",
		SiteURL:    base.String(),
		Identifier: rel,
		Title:      title,
		ItemURL:    dirURL,
		Access:     "open",
		Note:       note,
		Cached:     res.Cached,
		Files:      entries,
	}, nil
}

func (asimovConnector) download(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveDownloadOptions) (archiveDownloadResult, error) {
	if err := rt.checkArchiveDownloadAllowed(); err != nil {
		return archiveDownloadResult{}, err
	}
	base, err := asimovMirrorBase(cfg)
	if err != nil {
		return archiveDownloadResult{}, err
	}
	fileRel, err := cleanMirrorRelPath(opts.File)
	if err != nil || fileRel == "" {
		return archiveDownloadResult{}, fmt.Errorf("%w: invalid file path", errArchiveBadInput)
	}
	if !strings.Contains(fileRel, "/") && opts.Identifier != "" {
		if idRel, ierr := cleanMirrorRelPath(opts.Identifier); ierr == nil && idRel != "" && idRel != fileRel {
			fileRel = idRel + "/" + fileRel
		}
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
	dlURL := joinMirrorURL(base, fileRel, false)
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
		URL:          dlURL,
		Dir:          opts.Dir,
		Filename:     filename,
		MaxBytes:     maxBytes,
		AllowPrivate: rt.settings.AllowPrivate,
		Force:        opts.Force,
		UserAgent:    archiveUserAgent(),
		CheckRedirect: func(u *url.URL) error {
			if !allow(u) {
				return fmt.Errorf("Asimov mirror redirected to a host ResFork doesn't allow")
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
				return fmt.Errorf("Asimov mirror returned a web page instead of the file")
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
		fetchResult: res,
		Connector:   connectorAsimov,
		Site:        "Asimov Apple II Archive",
		Identifier:  dir,
		File:        fileRel,
		ItemURL:     joinMirrorURL(base, dir, true),
		Access:      "open",
	}, nil
}
