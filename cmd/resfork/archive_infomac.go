package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"html"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	connectorInfoMac    = "info-mac"
	defaultInfoMacMirror = "https://ftp.nluug.nl/pub/pub/infomac/"
	infoMacListingTTL   = 24 * time.Hour
	infoMacAbstractsTTL = 7 * 24 * time.Hour
	infoMacMinSpacing   = 2 * time.Second
)

type infoMacConnector struct{}

func init() {
	registerConnector(infoMacConnector{})
}

func (infoMacConnector) connectorID() string   { return connectorInfoMac }
func (infoMacConnector) connectorName() string { return "Info-Mac Archive" }
func (infoMacConnector) siteURL() string       { return defaultInfoMacMirror }
func (infoMacConnector) enabledIn(cfg serverConfig) bool {
	return cfg.ArchiveInfoMacEnabled
}
func (infoMacConnector) caps() connectorCaps {
	return connectorCaps{Search: true, Browse: true}
}
func (infoMacConnector) minSpacing() time.Duration { return infoMacMinSpacing }

func infoMacMirrorBase(cfg serverConfig) (*url.URL, error) {
	raw := strings.TrimSpace(cfg.ArchiveInfoMacMirror)
	if raw == "" {
		raw = defaultInfoMacMirror
	}
	if !strings.HasSuffix(raw, "/") {
		raw += "/"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: archive_info_mac_mirror must be an HTTPS URL", errArchiveBadInput)
	}
	return u, nil
}

func sameHTTPSHost(base *url.URL) func(*url.URL) bool {
	return func(u *url.URL) bool {
		return u != nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), base.Hostname())
	}
}

func cleanMirrorRelPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	if strings.Contains(p, "\\") || hasDotDotSegment(p) {
		return "", fmt.Errorf("%w: invalid path %q", errArchiveBadInput, p)
	}
	return p, nil
}

func joinMirrorURL(base *url.URL, rel string, isDir bool) string {
	u := *base
	if rel != "" {
		// Keep Path decoded; URL.String escapes it once. Escaping here as well
		// would turn a space into %2520.
		u.Path = strings.TrimRight(base.Path, "/") + "/" + rel
		u.RawPath = ""
		if isDir {
			u.Path += "/"
		}
	}
	return u.String()
}

type infoMacIndexEntry struct {
	Path    string
	Dir     string
	Name    string
	Size    int64
	ModDate string
	Subject string
}

func parseInfoMacAllFiles(data []byte) []infoMacIndexEntry {
	var out []infoMacIndexEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "lr") || strings.HasPrefix(line, "d") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		size, _ := strconv.ParseInt(fields[1], 10, 64)
		mod := fields[2] + " " + fields[3] + " " + fields[4]
		rel := strings.TrimPrefix(strings.Join(fields[5:], " "), "./")
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" || strings.HasSuffix(rel, "/") || strings.Contains(rel, " -> ") {
			continue
		}
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		out = append(out, infoMacIndexEntry{
			Path:    rel,
			Dir:     dir,
			Name:    path.Base(rel),
			Size:    size,
			ModDate: mod,
		})
	}
	return out
}

func parseInfoMacAbstracts(cat string, data []byte) []infoMacIndexEntry {
	var out []infoMacIndexEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	var cur *infoMacIndexEntry
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "####") {
			if cur != nil && cur.Name != "" {
				out = append(out, *cur)
			}
			fields := strings.Fields(line)
			name := ""
			for _, f := range fields {
				if strings.Contains(f, ".") && !strings.HasPrefix(f, "#") && !strings.HasPrefix(f, "*") {
					name = f
					break
				}
			}
			cur = &infoMacIndexEntry{Dir: cat, Name: name, Path: path.Join(cat, name)}
			continue
		}
		if cur != nil && strings.HasPrefix(line, "Subject:") && cur.Subject == "" {
			cur.Subject = strings.TrimSpace(strings.TrimPrefix(line, "Subject:"))
		}
	}
	if cur != nil && cur.Name != "" {
		out = append(out, *cur)
	}
	return out
}

func (infoMacConnector) search(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveSearchOptions) (archiveSearchResult, error) {
	base, err := infoMacMirrorBase(cfg)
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

	var entries []infoMacIndexEntry
	var cached bool
	if cat, rest, hasColon := strings.Cut(q, ":"); hasColon && isSimpleWord(cat) {
		q = strings.TrimSpace(rest)
		absURL := joinMirrorURL(base, cat+"/00"+cat+"-abstracts.txt", false)
		res, err := rt.getBytes(ctx, absURL, "abstracts|"+cat, infoMacAbstractsTTL, "text/plain", sameHTTPSHost(base))
		if err == nil {
			cached = res.Cached
			entries = parseInfoMacAbstracts(cat, res.Body)
		}
	}
	if len(entries) == 0 {
		idxURL := joinMirrorURL(base, "help/all-files.txt", false)
		res, err := rt.getBytes(ctx, idxURL, "all-files", infoMacAbstractsTTL, "text/plain", sameHTTPSHost(base))
		if err != nil {
			return archiveSearchResult{}, err
		}
		cached = res.Cached
		entries = parseInfoMacAllFiles(res.Body)
	}

	tokens := strings.Fields(strings.ToLower(q))
	var matched []infoMacIndexEntry
	for _, e := range entries {
		hay := strings.ToLower(e.Path + " " + e.Subject)
		ok := true
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				ok = false
				break
			}
		}
		if ok {
			matched = append(matched, e)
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
	for _, e := range matched[start:end] {
		title := e.Name
		if e.Subject != "" {
			title = e.Subject + " (" + e.Name + ")"
		}
		id := e.Dir
		if id == "" {
			id = e.Path
		}
		hits = append(hits, archiveSearchHit{
			Identifier: id,
			Title:      title,
			Creator:    e.Dir,
			Year:       e.ModDate,
			MediaType:  "software",
			ItemURL:    joinMirrorURL(base, e.Dir, true),
		})
	}
	return archiveSearchResult{
		OK:        true,
		Connector: connectorInfoMac,
		Site:      "Info-Mac Archive",
		SiteURL:   base.String(),
		Query:     opts.Query,
		SearchURL: base.String(),
		Page:      page,
		Rows:      rows,
		Total:     total,
		Cached:    cached,
		Results:   hits,
	}, nil
}

func isSimpleWord(s string) bool {
	if s == "" || len(s) > 20 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// Link text may contain markup, such as <strong> around folder names on mirrors.apple2.org.za.
var htmlHrefRe = regexp.MustCompile("(?is)<a\\s+[^>]*href=[\"']([^\"']+)[\"'][^>]*>(.*?)</a>")

func parseHTMLDirectoryListing(body []byte, baseDir string) []archiveItemFile {
	matches := htmlHrefRe.FindAllSubmatch(body, -1)
	seen := map[string]bool{}
	var dirs, files []archiveItemFile
	for _, m := range matches {
		href := strings.TrimSpace(html.UnescapeString(string(m[1])))
		if href == "" || strings.HasPrefix(href, "?") || strings.HasPrefix(href, "#") ||
			strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") ||
			strings.HasPrefix(href, "mailto:") || strings.HasPrefix(href, "/") {
			continue
		}
		if href == "./" || href == "../" || href == "." || href == ".." {
			continue
		}
		isDir := strings.HasSuffix(href, "/")
		rawName := strings.TrimSuffix(href, "/")
		if unesc, err := url.PathUnescape(rawName); err == nil {
			rawName = unesc
		}
		if rawName == "" || strings.HasPrefix(rawName, ".") || strings.HasPrefix(rawName, ":") ||
			strings.Contains(rawName, "/") || strings.Contains(rawName, "\\") {
			continue
		}
		if seen[rawName] {
			continue
		}
		seen[rawName] = true
		rel := rawName
		if baseDir != "" {
			rel = baseDir + "/" + rawName
		}
		entry := archiveItemFile{
			Name:      rel,
			IsDir:     isDir,
			Available: !isDir,
			Status:    "available",
		}
		if isDir {
			entry.Status = "folder"
			dirs = append(dirs, entry)
		} else {
			files = append(files, entry)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name < dirs[j].Name })
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return append(dirs, files...)
}

func (infoMacConnector) item(ctx context.Context, rt *archiveRuntime, cfg serverConfig, id string, showDerived bool) (archiveItemResult, error) {
	base, err := infoMacMirrorBase(cfg)
	if err != nil {
		return archiveItemResult{}, err
	}
	rel, err := cleanMirrorRelPath(id)
	if err != nil {
		return archiveItemResult{}, err
	}
	dirURL := joinMirrorURL(base, rel, true)
	res, err := rt.getBytes(ctx, dirURL, "dir|"+rel, infoMacListingTTL, "text/html", sameHTTPSHost(base))
	if err != nil {
		return archiveItemResult{}, err
	}
	entries := parseHTMLDirectoryListing(res.Body, rel)
	for i := range entries {
		entries[i].URL = joinMirrorURL(base, entries[i].Name, entries[i].IsDir)
	}
	title := "Info-Mac Archive"
	if rel != "" {
		title = "Info-Mac / " + rel
	}
	return archiveItemResult{
		OK:         true,
		Connector:  connectorInfoMac,
		Site:       "Info-Mac Archive",
		SiteURL:    base.String(),
		Identifier: rel,
		Title:      title,
		ItemURL:    dirURL,
		Access:     "open",
		Cached:     res.Cached,
		Files:      entries,
	}, nil
}

func (infoMacConnector) download(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveDownloadOptions) (archiveDownloadResult, error) {
	if err := rt.checkArchiveDownloadAllowed(); err != nil {
		return archiveDownloadResult{}, err
	}
	base, err := infoMacMirrorBase(cfg)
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

	rt.mu.Lock()
	if err := rt.waitSpacingLocked(ctx); err != nil {
		rt.mu.Unlock()
		return archiveDownloadResult{}, err
	}
	rt.last = rt.now()
	rt.mu.Unlock()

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
				return fmt.Errorf("Info-Mac mirror redirected to a host ResFork doesn't allow")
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
				return fmt.Errorf("Info-Mac mirror returned a web page instead of the file")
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
		Connector:   connectorInfoMac,
		Site:        "Info-Mac Archive",
		Identifier:  dir,
		File:        fileRel,
		ItemURL:     joinMirrorURL(base, dir, true),
		Access:      "open",
	}, nil
}
