package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/remote"
)

const (
	connectorMacGarden = "macintosh-garden"
	defaultGardenHost  = "ftp.macintosh.garden:21"
	defaultGardenUser  = "mirror"
	defaultGardenPass  = "mirror"
	gardenListingTTL   = 6 * time.Hour
	gardenMinSpacing   = 5 * time.Second
)

type macGardenConnector struct{}

func init() {
	registerConnector(macGardenConnector{})
}

func (macGardenConnector) connectorID() string   { return connectorMacGarden }
func (macGardenConnector) connectorName() string { return "Macintosh Garden (FTP mirror)" }
func (macGardenConnector) siteURL() string       { return "ftp://ftp.macintosh.garden/" }
func (macGardenConnector) enabledIn(cfg serverConfig) bool {
	return cfg.extraBool(keyGardenEnabled)
}
func (macGardenConnector) caps() connectorCaps {
	return connectorCaps{Search: true, Browse: true}
}
func (macGardenConnector) minSpacing() time.Duration { return gardenMinSpacing }

type gardenIndexedFile struct {
	Path    string `json:"path"`
	Dir     string `json:"dir"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	ModTime string `json:"mod_time,omitempty"`
}

func gardenConnSettings(cfg serverConfig, roots []string) (host, user, pass string, err error) {
	host = strings.TrimSpace(cfg.extraStr(keyGardenHost))
	if host == "" {
		host = defaultGardenHost
	}
	user = strings.TrimSpace(cfg.extraStr(keyGardenUser))
	pass = cfg.extraStr(keyGardenPassword)
	if strings.TrimSpace(cfg.ArchiveSiteCredentialsFile) != "" {
		sc, serr := loadSiteCredentials(cfg.ArchiveSiteCredentialsFile, roots)
		if serr != nil {
			return "", "", "", serr
		}
		if c, ok := sc.Sites[connectorMacGarden]; ok {
			if c.Login != "" {
				user = c.Login
			}
			if c.Password != "" {
				pass = c.Password
			}
		}
	}
	if user == "" {
		user = defaultGardenUser
	}
	if pass == "" {
		pass = defaultGardenPass
	}
	return host, user, pass, nil
}

func gardenListCached(ctx context.Context, rt *archiveRuntime, cfg serverConfig, dir string) ([]remote.FTPEntry, bool, error) {
	dir = strings.Trim(strings.TrimSpace(dir), "/")
	if hasDotDotSegment(dir) || strings.Contains(dir, "\\") {
		return nil, false, fmt.Errorf("%w: invalid FTP path %q", errArchiveBadInput, dir)
	}
	cacheKey := "garden|list|" + dir

	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.settings.Enabled {
		return nil, false, errConnectorDisabled
	}
	if err := rt.prepare(); err != nil {
		return nil, false, err
	}
	if body, ok := rt.cacheGet(cacheKey); ok {
		var entries []remote.FTPEntry
		if json.Unmarshal(body, &entries) == nil {
			return entries, true, nil
		}
	}
	if err := rt.pausedErrorLocked(); err != nil {
		return nil, false, err
	}
	if err := rt.waitSpacingLocked(ctx); err != nil {
		return nil, false, err
	}
	host, user, pass, err := gardenConnSettings(cfg, rt.settings.Roots)
	if err != nil {
		return nil, false, err
	}
	rt.last = rt.now()
	c, err := remote.DialFTP(ctx, host, remote.FTPOptions{
		Timeout:      45 * time.Second,
		AllowPrivate: rt.settings.AllowPrivate,
	})
	if err != nil {
		if errors.Is(err, remote.ErrPrivateIP) {
			return nil, false, fmt.Errorf("%w: %v", errFetchPrivateIP, err)
		}
		return nil, false, fmt.Errorf("cannot reach Macintosh Garden FTP mirror: %w", err)
	}
	defer c.Close()
	if err := c.Login(ctx, user, pass); err != nil {
		return nil, false, err
	}
	entries, err := c.List(ctx, dir)
	rt.last = rt.now()
	if err != nil {
		return nil, false, err
	}
	if raw, merr := json.Marshal(entries); merr == nil {
		rt.cachePut(cacheKey, raw, gardenListingTTL)
	}
	return entries, false, nil
}

// gardenIndexCached lists the FTP mirror root and any top-level category
// directories (apps, games, manuals) in a single FTP session, caching both
// the directory listings and the flat filename index for 6 hours.
func gardenIndexCached(ctx context.Context, rt *archiveRuntime, cfg serverConfig) ([]gardenIndexedFile, bool, error) {
	const indexKey = "garden|index|v1"

	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.settings.Enabled {
		return nil, false, errConnectorDisabled
	}
	if err := rt.prepare(); err != nil {
		return nil, false, err
	}
	if body, ok := rt.cacheGet(indexKey); ok {
		var idx []gardenIndexedFile
		if json.Unmarshal(body, &idx) == nil {
			return idx, true, nil
		}
	}
	if err := rt.pausedErrorLocked(); err != nil {
		return nil, false, err
	}
	if err := rt.waitSpacingLocked(ctx); err != nil {
		return nil, false, err
	}
	host, user, pass, err := gardenConnSettings(cfg, rt.settings.Roots)
	if err != nil {
		return nil, false, err
	}
	rt.last = rt.now()
	c, err := remote.DialFTP(ctx, host, remote.FTPOptions{
		Timeout:      60 * time.Second,
		AllowPrivate: rt.settings.AllowPrivate,
	})
	if err != nil {
		if errors.Is(err, remote.ErrPrivateIP) {
			return nil, false, fmt.Errorf("%w: %v", errFetchPrivateIP, err)
		}
		return nil, false, fmt.Errorf("cannot reach Macintosh Garden FTP mirror: %w", err)
	}
	defer c.Close()
	if err := c.Login(ctx, user, pass); err != nil {
		return nil, false, err
	}
	rootEntries, err := c.List(ctx, "")
	if err != nil {
		rt.last = rt.now()
		return nil, false, err
	}
	if raw, merr := json.Marshal(rootEntries); merr == nil {
		rt.cachePut("garden|list|", raw, gardenListingTTL)
	}
	var idx []gardenIndexedFile
	for _, e := range rootEntries {
		if !e.IsDir {
			idx = append(idx, gardenIndexedFile{
				Path:    e.Name,
				Dir:     "",
				Name:    e.Name,
				Size:    e.Size,
				ModTime: e.ModTime,
			})
			continue
		}
		if hasDotDotSegment(e.Name) || strings.Contains(e.Name, "/") {
			continue
		}
		sub, serr := c.List(ctx, e.Name)
		if serr != nil {
			continue
		}
		if raw, merr := json.Marshal(sub); merr == nil {
			rt.cachePut("garden|list|"+e.Name, raw, gardenListingTTL)
		}
		for _, se := range sub {
			if se.IsDir {
				continue
			}
			idx = append(idx, gardenIndexedFile{
				Path:    e.Name + "/" + se.Name,
				Dir:     e.Name,
				Name:    se.Name,
				Size:    se.Size,
				ModTime: se.ModTime,
			})
		}
	}
	rt.last = rt.now()
	if raw, merr := json.Marshal(idx); merr == nil {
		rt.cachePut(indexKey, raw, gardenListingTTL)
	}
	return idx, false, nil
}

func (macGardenConnector) search(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveSearchOptions) (archiveSearchResult, error) {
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

	entries, cached, err := gardenIndexCached(ctx, rt, cfg)
	if err != nil {
		return archiveSearchResult{}, err
	}
	tokens := strings.Fields(strings.ToLower(q))
	var matched []gardenIndexedFile
	for _, e := range entries {
		low := strings.ToLower(e.Path)
		ok := true
		for _, tok := range tokens {
			if !strings.Contains(low, tok) {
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
		hits = append(hits, archiveSearchHit{
			Identifier: e.Path,
			Title:      e.Name,
			Creator:    e.Dir,
			Year:       e.ModTime,
			MediaType:  "software",
			ItemURL:    "ftp://ftp.macintosh.garden/" + e.Path,
		})
	}
	return archiveSearchResult{
		OK:        true,
		Connector: connectorMacGarden,
		Site:      "Macintosh Garden (FTP mirror)",
		SiteURL:   "ftp://ftp.macintosh.garden/",
		Query:     opts.Query,
		Page:      page,
		Rows:      rows,
		Total:     total,
		Cached:    cached,
		Results:   hits,
	}, nil
}

func (macGardenConnector) item(ctx context.Context, rt *archiveRuntime, cfg serverConfig, id string, showDerived bool) (archiveItemResult, error) {
	dir := strings.Trim(strings.TrimSpace(id), "/")
	if dir != "" && strings.Contains(dir, "/") {
		idx, cached, err := gardenIndexCached(ctx, rt, cfg)
		if err == nil {
			for _, e := range idx {
				if e.Path == dir {
					return archiveItemResult{
						OK:         true,
						Connector:  connectorMacGarden,
						Site:       "Macintosh Garden (FTP mirror)",
						SiteURL:    "ftp://ftp.macintosh.garden/",
						Identifier: e.Path,
						Title:      e.Name,
						Creator:    e.Dir,
						ItemURL:    "ftp://ftp.macintosh.garden/" + e.Path,
						Access:     "open",
						Cached:     cached,
						Files: []archiveItemFile{{
							Name:      e.Path,
							Size:      e.Size,
							Available: true,
							Status:    "available",
							URL:       "ftp://ftp.macintosh.garden/" + e.Path,
						}},
					}, nil
				}
			}
		}
	}
	entries, cached, err := gardenListCached(ctx, rt, cfg, dir)
	if err != nil {
		return archiveItemResult{}, err
	}
	files := make([]archiveItemFile, 0, len(entries))
	for _, e := range entries {
		rel := e.Name
		if dir != "" {
			rel = dir + "/" + e.Name
		}
		status := "available"
		if e.IsDir {
			status = "folder"
		}
		files = append(files, archiveItemFile{
			Name:      rel,
			IsDir:     e.IsDir,
			Size:      e.Size,
			Available: !e.IsDir,
			Status:    status,
			URL:       "ftp://ftp.macintosh.garden/" + rel,
		})
	}
	title := "Macintosh Garden FTP Mirror"
	if dir != "" {
		title += " / " + dir
	}
	return archiveItemResult{
		OK:         true,
		Connector:  connectorMacGarden,
		Site:       "Macintosh Garden (FTP mirror)",
		SiteURL:    "ftp://ftp.macintosh.garden/",
		Identifier: dir,
		Title:      title,
		ItemURL:    "ftp://ftp.macintosh.garden/" + dir,
		Access:     "open",
		Cached:     cached,
		Files:      files,
	}, nil
}

func (macGardenConnector) download(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveDownloadOptions) (archiveDownloadResult, error) {
	fileRel := strings.Trim(strings.TrimSpace(opts.File), "/")
	if fileRel == "" || hasDotDotSegment(fileRel) || strings.ContainsAny(fileRel, "\\\r\n\x00") {
		return archiveDownloadResult{}, fmt.Errorf("%w: invalid FTP file path", errArchiveBadInput)
	}
	if !strings.Contains(fileRel, "/") && opts.Identifier != "" {
		idDir := strings.Trim(strings.TrimSpace(opts.Identifier), "/")
		if idDir != "" && idDir != fileRel && !hasDotDotSegment(idDir) {
			if strings.HasSuffix(idDir, "/"+fileRel) {
				fileRel = idDir
			} else {
				fileRel = idDir + "/" + fileRel
			}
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
	destPath := filepath.Join(opts.Dir, filename)
	if _, err := os.Lstat(destPath); err == nil && !opts.Force {
		return archiveDownloadResult{}, fmt.Errorf("%w: %s already exists", errFetchExists, destPath)
	}

	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.settings.Enabled {
		return archiveDownloadResult{}, errConnectorDisabled
	}
	if err := rt.prepare(); err != nil {
		return archiveDownloadResult{}, err
	}
	if err := rt.pausedErrorLocked(); err != nil {
		return archiveDownloadResult{}, err
	}
	if err := rt.waitSpacingLocked(ctx); err != nil {
		return archiveDownloadResult{}, err
	}
	host, user, pass, err := gardenConnSettings(cfg, rt.settings.Roots)
	if err != nil {
		return archiveDownloadResult{}, err
	}

	rt.last = rt.now()
	c, err := remote.DialFTP(ctx, host, remote.FTPOptions{
		Timeout:      45 * time.Second,
		AllowPrivate: rt.settings.AllowPrivate,
	})
	if err != nil {
		if errors.Is(err, remote.ErrPrivateIP) {
			return archiveDownloadResult{}, fmt.Errorf("%w: %v", errFetchPrivateIP, err)
		}
		return archiveDownloadResult{}, fmt.Errorf("cannot reach Macintosh Garden FTP mirror: %w", err)
	}
	defer c.Close()
	if err := c.Login(ctx, user, pass); err != nil {
		return archiveDownloadResult{}, err
	}

	tmp, err := os.CreateTemp(opts.Dir, ".resfork-ftp-*.tmp")
	if err != nil {
		return archiveDownloadResult{}, err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	n, err := c.Retrieve(ctx, fileRel, tmp, maxBytes)
	rt.last = rt.now()
	if err != nil {
		cleanup()
		if errors.Is(err, remote.ErrTooLarge) {
			return archiveDownloadResult{}, fmt.Errorf("%w: %v", errFetchTooLarge, err)
		}
		return archiveDownloadResult{}, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return archiveDownloadResult{}, err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		_ = os.Remove(tmpPath)
		return archiveDownloadResult{}, err
	}
	if _, err := os.Lstat(destPath); err == nil && !opts.Force {
		_ = os.Remove(tmpPath)
		return archiveDownloadResult{}, fmt.Errorf("%w: %s already exists", errFetchExists, destPath)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return archiveDownloadResult{}, err
	}
	return archiveDownloadResult{
		fetchResult: fetchResult{
			URL:      "ftp://ftp.macintosh.garden/" + fileRel,
			FinalURL: "ftp://ftp.macintosh.garden/" + fileRel,
			Path:     destPath,
			Size:     n,
		},
		Connector:  connectorMacGarden,
		Site:       "Macintosh Garden (FTP mirror)",
		Identifier: path.Dir(fileRel),
		File:       fileRel,
		ItemURL:    "ftp://ftp.macintosh.garden/" + fileRel,
		Access:     "open",
	}, nil
}
