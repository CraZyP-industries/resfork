package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

func (d *daemon) archiveRuntimeForConnector(c sourceConnector, anonymous bool) (*archiveRuntime, error) {
	var creds *archiveCredentials
	if c.connectorID() == connectorInternetArchive && !anonymous {
		cr, _, err := d.loadArchiveCredentials()
		if err != nil {
			return nil, err
		}
		creds = cr
	}
	cacheDir := d.cfg.ArchiveCacheDir
	if cacheDir == "" {
		cacheDir = defaultArchiveCacheDir()
	}
	id := c.connectorID()
	d.connectorMu.Lock()
	defer d.connectorMu.Unlock()
	if d.connectors == nil {
		d.connectors = map[string]*archiveRuntime{}
	}
	rt := d.connectors[id]
	if rt == nil {
		rt = newArchiveRuntime(archiveSettings{ConnectorID: id})
		d.connectors[id] = rt
	}
	rt.mu.Lock()
	rt.settings.ConnectorID = id
	rt.settings.Enabled = c.enabledIn(d.cfg)
	rt.settings.MinSpacing = c.minSpacing()
	if rt.settings.CacheDir != cacheDir && !rt.loaded {
		rt.settings.CacheDir = cacheDir
	}
	rt.settings.AllowPrivate = d.cfg.AllowPrivateFetch
	rt.settings.MaxBytes = d.maxUploadBytes()
	rt.settings.Creds = creds
	rt.settings.Roots = []string{d.root, d.cfg.Root, d.cfg.Watch}
	rt.mu.Unlock()
	return rt, nil
}

func archiveAPIStatus(err error) int {
	switch {
	case errors.Is(err, errConnectorDisabled):
		return http.StatusForbidden
	case errors.Is(err, errArchiveBadInput), errors.Is(err, errOutsideRoot):
		return http.StatusBadRequest
	case errors.Is(err, errArchiveNotFound):
		return http.StatusNotFound
	case errors.Is(err, errArchivePaused):
		return http.StatusServiceUnavailable
	case errors.Is(err, errArchiveUnavailable):
		return http.StatusForbidden
	case errors.Is(err, errFetchPrivateIP):
		return http.StatusForbidden
	case errors.Is(err, errFetchTooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, errFetchExists):
		return http.StatusConflict
	case errors.Is(err, errArchiveChecksum):
		return http.StatusBadGateway
	}
	return http.StatusBadGateway
}

func intParam(p params, k string, def int) (int, error) {
	if !hasKey(p, k) || p.str(k) == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(p.str(k)))
	if err != nil {
		return 0, fmt.Errorf("%w: %s must be a number", errArchiveBadInput, k)
	}
	return n, nil
}

func (d *daemon) handleArchiveConnectors(w http.ResponseWriter, r *http.Request) {
	type info struct {
		ID      string        `json:"id"`
		Name    string        `json:"name"`
		SiteURL string        `json:"site_url"`
		Enabled bool          `json:"enabled"`
		Caps    connectorCaps `json:"caps"`
	}
	list := []info{}
	for _, c := range listConnectors() {
		list = append(list, info{
			ID:      c.connectorID(),
			Name:    c.connectorName(),
			SiteURL: c.siteURL(),
			Enabled: c.enabledIn(d.cfg),
			Caps:    c.caps(),
		})
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"ok": true, "connectors": list})
}

func (d *daemon) resolveConnector(w http.ResponseWriter, r *http.Request) (sourceConnector, bool) {
	id := strings.TrimSpace(r.PathValue("connector"))
	if id == "" {
		id = connectorInternetArchive
	}
	c, ok := findConnector(id)
	if !ok {
		apiError(w, http.StatusNotFound, fmt.Errorf("unknown archive connector %q", id))
		return nil, false
	}
	if !c.enabledIn(d.cfg) {
		apiError(w, http.StatusForbidden, connectorDisabledError(c))
		return nil, false
	}
	return c, true
}

func (d *daemon) handleArchiveSearch(w http.ResponseWriter, r *http.Request) {
	c, ok := d.resolveConnector(w, r)
	if !ok {
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	page, err := intParam(p, "page", 1)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	rows, err := intParam(p, "rows", archiveDefaultRows)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	rt, err := d.archiveRuntimeForConnector(c, p.boolean("anonymous"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	res, err := c.search(r.Context(), rt, d.cfg, archiveSearchOptions{
		Query:    p.str("q"),
		Page:     page,
		Rows:     rows,
		AllMedia: p.boolean("all_media"),
	})
	if err != nil {
		apiError(w, archiveAPIStatus(err), err)
		return
	}
	writeAPIJSON(w, http.StatusOK, res)
}

func (d *daemon) handleArchiveItem(w http.ResponseWriter, r *http.Request) {
	c, ok := d.resolveConnector(w, r)
	if !ok {
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	id := strings.TrimSpace(p.str("id"))
	if id == "" && !c.caps().Browse {
		apiError(w, http.StatusBadRequest, fmt.Errorf("%w: id is required", errArchiveBadInput))
		return
	}
	rt, err := d.archiveRuntimeForConnector(c, p.boolean("anonymous"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	res, err := c.item(r.Context(), rt, d.cfg, id, p.boolean("show_derived"))
	if err != nil {
		apiError(w, archiveAPIStatus(err), err)
		return
	}
	writeAPIJSON(w, http.StatusOK, res)
}

func checkArchiveSameOrigin(w http.ResponseWriter, r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		if origin == "null" {
			apiError(w, http.StatusForbidden, errors.New("cross-origin archive downloads are not allowed"))
			return false
		}
		o, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(o.Host, r.Host) || (o.Scheme != "http" && o.Scheme != "https") {
			apiError(w, http.StatusForbidden, errors.New("cross-origin archive downloads are not allowed"))
			return false
		}
	}
	if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
		apiError(w, http.StatusForbidden, errors.New("cross-origin archive downloads are not allowed"))
		return false
	}
	return true
}

func isKeepAsIsArchiveExt(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".shk" || ext == ".sdk" || ext == ".bxy"
}

func (d *daemon) handleArchiveDownload(w http.ResponseWriter, r *http.Request) {
	if !checkArchiveSameOrigin(w, r) {
		return
	}
	c, ok := d.resolveConnector(w, r)
	if !ok {
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	id := strings.TrimSpace(p.str("id"))
	file := strings.TrimSpace(p.str("file"))
	if (id == "" && !c.caps().Browse) || (file == "" && !c.caps().SupportsFolderDownload) {
		apiError(w, http.StatusBadRequest, fmt.Errorf("%w: id and file are required", errArchiveBadInput))
		return
	}
	destDir, err := d.resolveUploadDir(strings.TrimSpace(p.str("dir")))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	filename := strings.TrimSpace(p.str("filename"))
	if filename != "" {
		if filename, err = sanitizeUploadFilename(filename); err != nil {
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
	anonymous := p.boolean("anonymous")
	rt, err := d.archiveRuntimeForConnector(c, anonymous)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	force := p.boolean("force")
	res, err := c.download(r.Context(), rt, d.cfg, archiveDownloadOptions{
		Identifier: id, File: file, Dir: destDir, Filename: filename, Backend: backend,
		MaxBytes: d.maxUploadBytes(), Force: force, Anonymous: anonymous,
	})
	if err != nil {
		apiError(w, archiveAPIStatus(err), err)
		return
	}
	if !within(d.root, res.Path) {
		apiError(w, http.StatusForbidden, errOutsideRoot)
		return
	}
	rel := d.relPath(res.Path)
	if d.events != nil {
		d.events.add("info", "archive-download", rel, fmt.Sprintf("downloaded %d bytes from %s (%s)", res.Size, res.Site, res.ItemURL))
	}
	out := archiveDownloadJSON(res)
	out["fetched"] = rel
	var uresPtr *unpackResult
	if p.boolean("unpack") && !res.IsFolder && c.connectorID() == connectorApple2Docs {
		out["unpack_note"] = "Apple II Documentation Project files are saved as-is"
	} else if p.boolean("unpack") && !res.IsFolder && c.connectorID() == connectorApple2Diskware {
		out["unpack_note"] = "Apple II Diskware files are saved as-is"
	} else if p.boolean("unpack") && !res.IsFolder {
		if isKeepAsIsArchiveExt(res.Path) {
			out["unpack_note"] = "ShrinkIt (.shk/.sdk/.bxy) archives are kept as-is"
		} else {
			d.opMu.Lock()
			ures, uerr := unpackOne(res.Path, "", backend, sidecarStyleFor(backend), false, force, io.Discard, true)
			d.opMu.Unlock()
			if uerr != nil {
				out["ok"] = false
				out["error"] = "unpack failed: " + uerr.Error()
				writeAPIJSON(w, http.StatusUnprocessableEntity, out)
				return
			}
			abs := ures
			uresPtr = &abs
			ures.Path = d.relPath(res.Path)
			ures.Output = d.relPath(ures.Output)
			out["unpack"] = ures
		}
	}
	if (p.boolean("auto_fix") || p.boolean("fix")) && !res.IsFolder {
		d.opMu.Lock()
		summary := runAutoFixAfterFetch(res.Path, uresPtr, backend, d.detector(), d.relPath)
		d.opMu.Unlock()
		out["fix"] = summary
		out["fixed"] = summary.Fixed
	}
	if c.connectorID() == connectorApple2Diskware && d.cfg.ArchiveApple2DocsEnabled && apple2DiskExts[strings.ToLower(filepath.Ext(rel))] {
		out["manuals_url"] = "/api/archive/apple2-docs/suggest?path=" + url.QueryEscape(rel)
	}
	writeAPIJSON(w, http.StatusOK, out)
}
