package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/hotline"
	"github.com/CraZyP-industries/resfork/internal/remote"
)

const (
	connectorHotline  = "hotline"
	hotlineCacheTTL   = 10 * time.Minute
	hotlineMinSpacing = time.Second
)

type hotlineConnector struct{}

func init() {
	registerConnector(hotlineConnector{})
}

func (hotlineConnector) connectorID() string   { return connectorHotline }
func (hotlineConnector) connectorName() string { return "Hotline" }
func (hotlineConnector) siteURL() string       { return "hotline://" }
func (hotlineConnector) enabledIn(cfg serverConfig) bool {
	return cfg.ArchiveHotlineEnabled
}
func (hotlineConnector) caps() connectorCaps {
	return connectorCaps{
		Search:                 true,
		Browse:                 true,
		SupportsAuth:           true,
		SupportsFolderDownload: true,
	}
}
func (hotlineConnector) minSpacing() time.Duration { return hotlineMinSpacing }

type hotlineServerSpec struct {
	Key         string
	Name        string
	Address     string
	Description string
	Users       uint16
}

func parseHotlineServerSpecs(raw string) []hotlineServerSpec {
	var out []hotlineServerSpec
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		name, addr, hasEq := strings.Cut(item, "=")
		if !hasEq {
			addr = name
			name = addr
		}
		addr = strings.TrimSpace(addr)
		name = strings.TrimSpace(name)
		if addr == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(addr); err != nil {
			addr = net.JoinHostPort(addr, "5500")
		}
		out = append(out, hotlineServerSpec{
			Key:     addr,
			Name:    name,
			Address: addr,
		})
	}
	return out
}

func splitHotlineID(id string) (addr string, folderPath []string, err error) {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "hotline://")
	id = strings.Trim(id, "/")
	if id == "" {
		return "", nil, fmt.Errorf("%w: hotline server address is required", errArchiveBadInput)
	}
	parts := strings.Split(id, "/")
	addr = strings.TrimSpace(parts[0])
	if addr == "" || strings.ContainsAny(addr, " \t\r\n") {
		return "", nil, fmt.Errorf("%w: invalid hotline server %q", errArchiveBadInput, addr)
	}
	if _, _, splitErr := net.SplitHostPort(addr); splitErr != nil {
		addr = net.JoinHostPort(addr, "5500")
	}
	for _, seg := range parts[1:] {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if seg == "." || seg == ".." || strings.ContainsAny(seg, "\\\x00") {
			return "", nil, fmt.Errorf("%w: invalid hotline folder segment %q", errArchiveBadInput, seg)
		}
		folderPath = append(folderPath, seg)
	}
	return addr, folderPath, nil
}

func (hotlineConnector) search(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveSearchOptions) (archiveSearchResult, error) {
	rt.mu.Lock()
	if !rt.settings.Enabled {
		rt.mu.Unlock()
		return archiveSearchResult{}, errConnectorDisabled
	}
	if err := rt.prepare(); err != nil {
		rt.mu.Unlock()
		return archiveSearchResult{}, err
	}
	rt.mu.Unlock()

	servers := parseHotlineServerSpecs(cfg.ArchiveHotlineServers)
	seen := map[string]bool{}
	for _, s := range servers {
		seen[s.Address] = true
	}

	cached := false
	for _, tr := range strings.Split(cfg.ArchiveHotlineTrackers, ",") {
		tr = strings.TrimSpace(tr)
		if tr == "" {
			continue
		}
		cacheKey := "hotline|tracker|" + tr
		rt.mu.Lock()
		body, ok := rt.cacheGet(cacheKey)
		if !ok {
			if err := rt.waitSpacingLocked(ctx); err != nil {
				rt.mu.Unlock()
				return archiveSearchResult{}, err
			}
			rt.last = rt.now()
			rt.mu.Unlock()
			list, qerr := hotline.QueryTracker(ctx, tr, 15*time.Second, rt.settings.AllowPrivate)
			if qerr != nil {
				if errors.Is(qerr, remote.ErrPrivateIP) {
					return archiveSearchResult{}, fmt.Errorf("%w: %v", errFetchPrivateIP, qerr)
				}
				continue
			}
			body, _ = json.Marshal(list)
			rt.mu.Lock()
			rt.cachePut(cacheKey, body, hotlineCacheTTL)
			rt.mu.Unlock()
		} else {
			cached = true
			rt.mu.Unlock()
		}
		var list []hotline.TrackerServer
		if json.Unmarshal(body, &list) == nil {
			for _, ts := range list {
				addr := ts.Address()
				if seen[addr] {
					continue
				}
				seen[addr] = true
				servers = append(servers, hotlineServerSpec{
					Key:         addr,
					Name:        ts.Name,
					Address:     addr,
					Description: ts.Description,
					Users:       ts.Users,
				})
			}
		}
	}

	q := strings.ToLower(strings.TrimSpace(opts.Query))
	tokens := strings.Fields(q)
	var hits []archiveSearchHit
	for _, s := range servers {
		hay := strings.ToLower(s.Name + " " + s.Description + " " + s.Address)
		ok := true
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		hits = append(hits, archiveSearchHit{
			Identifier: s.Address,
			Title:      s.Name,
			Creator:    s.Description,
			Downloads:  int64(s.Users),
			MediaType:  "hotline-server",
			ItemURL:    "hotline://" + s.Address,
		})
	}
	page, rows := opts.Page, opts.Rows
	if page <= 0 {
		page = 1
	}
	if rows <= 0 {
		rows = archiveDefaultRows
	}
	total := int64(len(hits))
	start := (page - 1) * rows
	if start > len(hits) {
		start = len(hits)
	}
	end := start + rows
	if end > len(hits) {
		end = len(hits)
	}
	return archiveSearchResult{
		OK:        true,
		Connector: connectorHotline,
		Site:      "Hotline",
		SiteURL:   "hotline://",
		Query:     opts.Query,
		Page:      page,
		Rows:      rows,
		Total:     total,
		Cached:    cached,
		Results:   hits[start:end],
	}, nil
}

func hotlineServerCreds(cfg serverConfig, addr string, roots []string) (string, string, error) {
	if strings.TrimSpace(cfg.ArchiveSiteCredentialsFile) == "" {
		return "", "", nil
	}
	sc, err := loadSiteCredentials(cfg.ArchiveSiteCredentialsFile, roots)
	if err != nil {
		return "", "", err
	}
	if c, ok := sc.Hotline.Servers[addr]; ok {
		return c.Login, c.Password, nil
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		if c, ok := sc.Hotline.Servers[host]; ok {
			return c.Login, c.Password, nil
		}
	}
	return "", "", nil
}

func (hotlineConnector) item(ctx context.Context, rt *archiveRuntime, cfg serverConfig, id string, showDerived bool) (archiveItemResult, error) {
	if strings.TrimSpace(id) == "" {
		sres, err := (hotlineConnector{}).search(ctx, rt, cfg, archiveSearchOptions{Page: 1, Rows: 100})
		if err != nil {
			return archiveItemResult{}, err
		}
		files := make([]archiveItemFile, 0, len(sres.Results))
		for _, h := range sres.Results {
			files = append(files, archiveItemFile{
				Name:      h.Identifier,
				IsDir:     true,
				Format:    h.Title,
				Available: false,
				Status:    "server",
				URL:       h.ItemURL,
			})
		}
		return archiveItemResult{
			OK:        true,
			Connector: connectorHotline,
			Site:      "Hotline",
			SiteURL:   "hotline://",
			Title:     "Hotline Servers",
			ItemURL:   "hotline://",
			Access:    "open",
			Files:     files,
		}, nil
	}

	addr, folderPath, err := splitHotlineID(id)
	if err != nil {
		return archiveItemResult{}, err
	}

	cacheKey := "hotline|list|" + addr + "|" + strings.Join(folderPath, "/")
	rt.mu.Lock()
	if !rt.settings.Enabled {
		rt.mu.Unlock()
		return archiveItemResult{}, errConnectorDisabled
	}
	if err := rt.prepare(); err != nil {
		rt.mu.Unlock()
		return archiveItemResult{}, err
	}
	if body, ok := rt.cacheGet(cacheKey); ok {
		rt.mu.Unlock()
		var cachedRes archiveItemResult
		if json.Unmarshal(body, &cachedRes) == nil {
			cachedRes.Cached = true
			return cachedRes, nil
		}
	}
	if err := rt.waitSpacingLocked(ctx); err != nil {
		rt.mu.Unlock()
		return archiveItemResult{}, err
	}
	rt.last = rt.now()
	allowPriv := rt.settings.AllowPrivate
	roots := rt.settings.Roots
	rt.mu.Unlock()

	login, pass, err := hotlineServerCreds(cfg, addr, roots)
	if err != nil {
		return archiveItemResult{}, err
	}
	client, err := hotline.Dial(ctx, addr, hotline.Options{
		Timeout:      25 * time.Second,
		AllowPrivate: allowPriv,
		ClientName:   "ResFork/" + version,
	})
	if err != nil {
		if errors.Is(err, remote.ErrPrivateIP) {
			return archiveItemResult{}, fmt.Errorf("%w: %v", errFetchPrivateIP, err)
		}
		return archiveItemResult{}, err
	}
	defer client.Close()
	if err := client.Login(ctx, login, pass); err != nil {
		return archiveItemResult{}, err
	}
	entries, err := client.ListFiles(ctx, folderPath)
	if err != nil {
		return archiveItemResult{}, err
	}

	files := make([]archiveItemFile, 0, len(entries))
	for _, e := range entries {
		status := "available"
		if e.IsDir {
			status = "folder"
		}
		fmtStr := ""
		if !e.IsDir && len(e.Type) == 4 && len(e.Creator) == 4 {
			fmtStr = e.Type + "/" + e.Creator
		}
		files = append(files, archiveItemFile{
			Name:      e.Name,
			IsDir:     e.IsDir,
			Size:      int64(e.Size),
			Format:    fmtStr,
			Available: true,
			Status:    status,
			URL:       "hotline://" + addr + "/" + strings.Join(append(append([]string(nil), folderPath...), e.Name), "/"),
		})
	}
	title := client.ServerName
	if title == "" {
		title = addr
	}
	if len(folderPath) > 0 {
		title += " / " + strings.Join(folderPath, "/")
	}
	out := archiveItemResult{
		OK:         true,
		Connector:  connectorHotline,
		Site:       "Hotline",
		SiteURL:    "hotline://" + addr,
		Identifier: strings.TrimRight(addr+"/"+strings.Join(folderPath, "/"), "/"),
		Title:      title,
		ItemURL:    "hotline://" + strings.TrimRight(addr+"/"+strings.Join(folderPath, "/"), "/"),
		Access:     "open",
		Files:      files,
	}
	if raw, merr := json.Marshal(out); merr == nil {
		rt.mu.Lock()
		rt.cachePut(cacheKey, raw, hotlineCacheTTL)
		rt.mu.Unlock()
	}
	return out, nil
}

func (hotlineConnector) download(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveDownloadOptions) (archiveDownloadResult, error) {
	if err := rt.checkArchiveDownloadAllowed(); err != nil {
		return archiveDownloadResult{}, err
	}
	addr, folderPath, err := splitHotlineID(opts.Identifier)
	if err != nil {
		return archiveDownloadResult{}, err
	}
	rt.mu.Lock()
	if err := rt.waitSpacingLocked(ctx); err != nil {
		rt.mu.Unlock()
		return archiveDownloadResult{}, err
	}
	rt.last = rt.now()
	allowPriv := rt.settings.AllowPrivate
	roots := rt.settings.Roots
	rt.mu.Unlock()

	login, pass, err := hotlineServerCreds(cfg, addr, roots)
	if err != nil {
		return archiveDownloadResult{}, err
	}
	client, err := hotline.Dial(ctx, addr, hotline.Options{
		Timeout:      30 * time.Second,
		AllowPrivate: allowPriv,
		ClientName:   "ResFork/" + version,
	})
	if err != nil {
		if errors.Is(err, remote.ErrPrivateIP) {
			return archiveDownloadResult{}, fmt.Errorf("%w: %v", errFetchPrivateIP, err)
		}
		return archiveDownloadResult{}, err
	}
	defer client.Close()
	if err := client.Login(ctx, login, pass); err != nil {
		return archiveDownloadResult{}, err
	}

	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 512 << 20
	}
	backend := opts.Backend
	if backend == "" {
		backend = cfg.Backend
	}

	targetName := strings.TrimSpace(opts.File)
	isFolder := false
	var targetFolderPath []string
	var listEntry *hotline.FileEntry

	if targetName == "" {
		isFolder = true
		targetFolderPath = folderPath
	} else {
		if strings.ContainsAny(targetName, "/\\\x00") || targetName == "." || targetName == ".." {
			return archiveDownloadResult{}, fmt.Errorf("%w: invalid hotline file name %q", errArchiveBadInput, targetName)
		}
		entries, lerr := client.ListFiles(ctx, folderPath)
		if lerr != nil {
			return archiveDownloadResult{}, lerr
		}
		for i := range entries {
			if entries[i].Name == targetName {
				listEntry = &entries[i]
				break
			}
		}
		if listEntry == nil {
			return archiveDownloadResult{}, fmt.Errorf("%w: %q not found on Hotline server", errArchiveNotFound, targetName)
		}
		if listEntry.IsDir {
			isFolder = true
			targetFolderPath = append(append([]string(nil), folderPath...), targetName)
		}
	}

	if isFolder {
		outName := opts.Filename
		if outName == "" {
			if targetName != "" {
				outName, _ = cleanDerivedFilename(targetName)
			} else if len(folderPath) > 0 {
				outName, _ = cleanDerivedFilename(folderPath[len(folderPath)-1])
			} else {
				outName = "hotline-download"
			}
		}
		destDir := filepath.Join(opts.Dir, outName)
		if _, err := os.Lstat(destDir); err == nil && !opts.Force {
			return archiveDownloadResult{}, fmt.Errorf("%w: %s already exists", errFetchExists, destDir)
		}
		sum, err := client.DownloadFolder(ctx, targetFolderPath, destDir, hotline.FolderDownloadOptions{
			MaxTotalBytes: maxBytes,
			MaxFiles:      500,
			MaxDepth:      16,
			Spacing:       hotlineMinSpacing,
			Backend:       backend,
			Force:         opts.Force,
		})
		if err != nil {
			if errors.Is(err, hotline.ErrTooLarge) {
				return archiveDownloadResult{}, fmt.Errorf("%w: %v", errFetchTooLarge, err)
			}
			return archiveDownloadResult{}, err
		}
		return archiveDownloadResult{
			fetchResult: fetchResult{
				URL:      "hotline://" + addr + "/" + strings.Join(targetFolderPath, "/"),
				FinalURL: "hotline://" + addr + "/" + strings.Join(targetFolderPath, "/"),
				Path:     destDir,
				Size:     sum.TotalBytes,
			},
			Connector:   connectorHotline,
			Site:        "Hotline",
			Identifier:  opts.Identifier,
			File:        targetName,
			ItemURL:     "hotline://" + addr + "/" + strings.Join(targetFolderPath, "/"),
			Access:      "open",
			IsFolder:    true,
			FolderFiles: sum.Files,
			FolderDirs:  sum.Dirs,
		}, nil
	}

	filename := opts.Filename
	if filename == "" {
		var ok bool
		filename, ok = cleanDerivedFilename(path.Base(targetName))
		if !ok {
			return archiveDownloadResult{}, fmt.Errorf("%w: can't make a safe file name from %q", errArchiveBadInput, targetName)
		}
	}
	destPath := filepath.Join(opts.Dir, filename)
	if _, err := os.Lstat(destPath); err == nil && !opts.Force {
		return archiveDownloadResult{}, fmt.Errorf("%w: %s already exists", errFetchExists, destPath)
	}
	ff, err := client.DownloadFile(ctx, folderPath, targetName, maxBytes)
	if err != nil {
		if errors.Is(err, hotline.ErrTooLarge) {
			return archiveDownloadResult{}, fmt.Errorf("%w: %v", errFetchTooLarge, err)
		}
		return archiveDownloadResult{}, err
	}
	if listEntry != nil {
		if ff.Type == ([4]byte{}) && len(listEntry.Type) == 4 && listEntry.Type != "fldr" {
			copy(ff.Type[:], listEntry.Type)
		}
		if ff.Creator == ([4]byte{}) && len(listEntry.Creator) == 4 {
			copy(ff.Creator[:], listEntry.Creator)
		}
	}
	n, err := hotline.WriteFlatFile(destPath, ff, backend, opts.Force)
	if err != nil {
		return archiveDownloadResult{}, err
	}
	return archiveDownloadResult{
		fetchResult: fetchResult{
			URL:      "hotline://" + addr + "/" + strings.Join(append(append([]string(nil), folderPath...), targetName), "/"),
			FinalURL: "hotline://" + addr + "/" + strings.Join(append(append([]string(nil), folderPath...), targetName), "/"),
			Path:     destPath,
			Size:     n + int64(len(ff.ResourceFork)),
		},
		Connector:  connectorHotline,
		Site:       "Hotline",
		Identifier: opts.Identifier,
		File:       targetName,
		ItemURL:    "hotline://" + addr + "/" + strings.Join(folderPath, "/"),
		Access:     "open",
	}, nil
}
