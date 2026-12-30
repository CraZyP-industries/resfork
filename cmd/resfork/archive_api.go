package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// archiveRuntimeFor returns the daemon's shared connector runtime, refreshed
// with the current credentials. The caller must not hold d.archiveMu.
func (d *daemon) archiveRuntimeFor(anonymous bool) (*archiveRuntime, error) {
	var creds *archiveCredentials
	if !anonymous {
		c, _, err := d.loadArchiveCredentials()
		if err != nil {
			return nil, err
		}
		creds = c
	}
	cacheDir := d.cfg.ArchiveCacheDir
	if cacheDir == "" {
		cacheDir = defaultArchiveCacheDir()
	}
	d.connectorMu.Lock()
	defer d.connectorMu.Unlock()
	if d.connectors == nil {
		d.connectors = newArchiveRuntime(archiveSettings{})
	}
	rt := d.connectors
	rt.mu.Lock()
	rt.settings.Enabled = d.cfg.ArchiveInternetArchiveEnabled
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

// handleArchiveConnectors serves GET /api/archive/connectors.
func (d *daemon) handleArchiveConnectors(w http.ResponseWriter, r *http.Request) {
	type info struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		SiteURL string `json:"site_url"`
		Enabled bool   `json:"enabled"`
	}
	list := []info{}
	for _, c := range archiveConnectors {
		list = append(list, info{c.connectorID(), c.connectorName(), c.siteURL(), c.enabledIn(d.cfg)})
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"ok": true, "connectors": list})
}

func (d *daemon) requireConnector(w http.ResponseWriter) bool {
	if !d.cfg.ArchiveInternetArchiveEnabled {
		apiError(w, http.StatusForbidden, errConnectorDisabled)
		return false
	}
	return true
}

// handleArchiveSearch serves GET /api/archive/internet-archive/search.
func (d *daemon) handleArchiveSearch(w http.ResponseWriter, r *http.Request) {
	if !d.requireConnector(w) {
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
	rt, err := d.archiveRuntimeFor(p.boolean("anonymous"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	res, err := archiveSearch(r.Context(), rt, archiveSearchOptions{Query: p.str("q"), Page: page, Rows: rows, AllMedia: p.boolean("all_media")})
	if err != nil {
		apiError(w, archiveAPIStatus(err), err)
		return
	}
	writeAPIJSON(w, http.StatusOK, res)
}

// handleArchiveItem serves GET /api/archive/internet-archive/item.
func (d *daemon) handleArchiveItem(w http.ResponseWriter, r *http.Request) {
	if !d.requireConnector(w) {
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	id := strings.TrimSpace(p.str("id"))
	if id == "" {
		apiError(w, http.StatusBadRequest, fmt.Errorf("%w: id is required", errArchiveBadInput))
		return
	}
	rt, err := d.archiveRuntimeFor(p.boolean("anonymous"))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	res, err := archiveItem(r.Context(), rt, id, p.boolean("show_derived"))
	if err != nil {
		apiError(w, archiveAPIStatus(err), err)
		return
	}
	writeAPIJSON(w, http.StatusOK, res)
}

// checkArchiveSameOrigin rejects browser requests from other sites.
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

// handleArchiveDownload serves POST /api/archive/internet-archive/download.
// Body: {"id": "...", "file": "...", "dir": "<optional>", "filename": "<optional>",
// "unpack": bool, "auto_fix": bool, "force": bool, "backend": "<optional>", "anonymous": bool}
func (d *daemon) handleArchiveDownload(w http.ResponseWriter, r *http.Request) {
	if !checkArchiveSameOrigin(w, r) {
		return
	}
	if d.cfg.ReadOnly {
		apiError(w, http.StatusForbidden, errors.New("server is in read-only mode"))
		return
	}
	if !d.requireConnector(w) {
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	id := strings.TrimSpace(p.str("id"))
	file := p.str("file")
	if id == "" || strings.TrimSpace(file) == "" {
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
	rt, err := d.archiveRuntimeFor(anonymous)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	force := p.boolean("force")
	res, err := archiveDownload(r.Context(), rt, archiveDownloadOptions{
		Identifier: id, File: file, Dir: destDir, Filename: filename,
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
		d.events.add("info", "archive-download", rel, fmt.Sprintf("downloaded %d bytes from Internet Archive item %s", res.Size, res.ItemURL))
	}
	out := archiveDownloadJSON(res)
	out["fetched"] = rel
	var uresPtr *unpackResult
	if p.boolean("unpack") {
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
	if p.boolean("auto_fix") || p.boolean("fix") {
		d.opMu.Lock()
		summary := runAutoFixAfterFetch(res.Path, uresPtr, backend, d.detector(), d.relPath)
		d.opMu.Unlock()
		out["fix"] = summary
		out["fixed"] = summary.Fixed
	}
	writeAPIJSON(w, http.StatusOK, out)
}
