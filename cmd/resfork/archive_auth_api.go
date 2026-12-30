package main

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func (d *daemon) archiveStatusLocked() (map[string]any, error) {
	c, source, err := d.loadArchiveCredentialsLocked()
	if err != nil {
		return nil, err
	}
	writable := d.cfg.ArchiveAuth.Store != "" && !d.cfg.ReadOnly && (source == "" || source == "saved")
	return map[string]any{
		"ok":         true,
		"configured": c != nil,
		"source":     source,
		"writable":   writable,
	}, nil
}

func (d *daemon) handleGetArchiveCredentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	d.archiveMu.Lock()
	defer d.archiveMu.Unlock()
	status, err := d.archiveStatusLocked()
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, status)
}

// checkArchiveWrite requires the caller to hold d.archiveMu.
func (d *daemon) checkArchiveWrite(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if d.cfg.ReadOnly {
		apiError(w, http.StatusForbidden, errors.New("server is in read-only mode"))
		return false
	}
	if r.URL.RawQuery != "" {
		apiError(w, http.StatusBadRequest, errors.New("archive credential changes don't accept query parameters"))
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		o, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(o.Host, r.Host) || (o.Scheme != "http" && o.Scheme != "https") {
			apiError(w, http.StatusForbidden, errors.New("cross-origin credential changes are not allowed"))
			return false
		}
	}
	if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
		apiError(w, http.StatusForbidden, errors.New("cross-origin credential changes are not allowed"))
		return false
	}
	store := d.cfg.ArchiveAuth.Store
	if store == "" {
		apiError(w, http.StatusBadRequest, errors.New("saving Internet Archive credentials is disabled (set --archive-credentials-store or archive_credentials_store)"))
		return false
	}

	// Resolve higher-priority sources without reading the saved store, so a
	// damaged saved file can still be replaced or deleted.
	a := d.cfg.ArchiveAuth
	a.Store = ""
	_, source, err := a.resolve()
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return false
	}
	if source != "" {
		apiError(w, http.StatusConflict, errors.New("Internet Archive credentials are configured by a flag, environment variable, or config file; change them there"))
		return false
	}
	for _, p := range []string{store, d.archiveConfigPath} {
		if err := checkArchivePathOutside(p, d.root, d.cfg.Root, d.cfg.Watch); err != nil {
			apiError(w, http.StatusForbidden, err)
			return false
		}
	}
	if st, err := os.Lstat(store); err == nil {
		if !st.Mode().IsRegular() {
			apiError(w, http.StatusConflict, errors.New("archive credentials store must be a regular file, not a symlink or directory"))
			return false
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		apiError(w, http.StatusInternalServerError, errors.New("cannot access archive credentials store"))
		return false
	}
	return true
}

func saveArchiveCredentials(path string, d *archiveCredentials) error {
	data, err := json.Marshal(d.data)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".resfork-credentials-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func (d *daemon) handlePutArchiveCredentials(w http.ResponseWriter, r *http.Request) {
	d.archiveMu.Lock()
	defer d.archiveMu.Unlock()
	if !d.checkArchiveWrite(w, r) {
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		apiError(w, http.StatusUnsupportedMediaType, errors.New("send credentials as an application/json body"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10+1))
	if err != nil || len(body) > 64<<10 {
		apiError(w, http.StatusBadRequest, errors.New("cannot read credentials body, or body is too large"))
		return
	}
	data, err := decodeArchiveSecrets(body)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	c, err := makeArchiveCredentials(data, "request")
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	if err := saveArchiveCredentials(d.cfg.ArchiveAuth.Store, c); err != nil {
		apiError(w, http.StatusInternalServerError, errors.New("cannot save Internet Archive credentials"))
		return
	}
	if d.events != nil {
		d.events.add("info", "archive-credentials", "", "saved Internet Archive credentials")
	}
	status, err := d.archiveStatusLocked()
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, status)
}

func (d *daemon) handleDeleteArchiveCredentials(w http.ResponseWriter, r *http.Request) {
	d.archiveMu.Lock()
	defer d.archiveMu.Unlock()
	if !d.checkArchiveWrite(w, r) {
		return
	}
	if err := os.Remove(d.cfg.ArchiveAuth.Store); err != nil && !errors.Is(err, fs.ErrNotExist) {
		apiError(w, http.StatusInternalServerError, errors.New("cannot delete Internet Archive credentials"))
		return
	}
	if d.events != nil {
		d.events.add("info", "archive-credentials", "", "removed saved Internet Archive credentials")
	}
	status, err := d.archiveStatusLocked()
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, status)
}
