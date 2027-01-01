package main

import (
	"bytes"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/hfs"
	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

//go:embed web
var webFS embed.FS

var errOutsideRoot = errors.New("path is outside the share root")

// resolve maps a client path (relative to the share root, or absolute inside
// it) to an absolute path, refusing anything that escapes the root, including
// through symlinks.
func (d *daemon) resolve(p string) (string, error) {
	p = strings.TrimSpace(p)
	var full string
	switch {
	case p == "" || p == "." || p == "/":
		full = d.root
	case filepath.IsAbs(p):
		full = filepath.Clean(p)
	default:
		full = filepath.Join(d.root, filepath.Clean("/"+p))
	}
	if !within(d.root, full) && !within(d.cfg.Root, full) {
		return "", errOutsideRoot
	}
	// Resolve symlinks on the deepest existing ancestor.
	probe := full
	var rest []string
	for {
		real, err := filepath.EvalSymlinks(probe)
		if err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				real = filepath.Join(real, rest[i])
			}
			if !within(d.root, real) {
				return "", errOutsideRoot
			}
			return real, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return "", err
		}
		rest = append(rest, filepath.Base(probe))
		probe = parent
	}
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

// relPath returns p relative to the share root, using "/" separators.
func (d *daemon) relPath(p string) string {
	rel, err := filepath.Rel(d.root, p)
	if err != nil {
		return p
	}
	if rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

func (d *daemon) routes() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(sub))))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		b, err := webFS.ReadFile("web/index.html")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("GET /healthz", d.handleHealth)
	mux.HandleFunc("GET /api/status", d.handleStatus)
	mux.HandleFunc("GET /api/activity", d.handleActivity)
	mux.HandleFunc("GET /api/browse", d.handleBrowse)
	mux.HandleFunc("GET /api/inspect", d.handleInspect)
	mux.HandleFunc("POST /api/set-tc", d.handleSetTC)
	mux.HandleFunc("POST /api/set-flags", d.handleSetFlags)
	mux.HandleFunc("POST /api/set-comment", d.handleSetComment)
	mux.HandleFunc("POST /api/fix-tc", d.handleFixTC)
	mux.HandleFunc("POST /api/fix-icons", d.handleFixIcons)
	mux.HandleFunc("POST /api/unpack", d.handleUnpack)
	mux.HandleFunc("GET /api/bundle", d.handleBundle)
	mux.HandleFunc("GET /api/repack", d.handleRepack)
	mux.HandleFunc("GET /api/pack", d.handlePack)
	mux.HandleFunc("POST /api/pack", d.handlePack)
	mux.HandleFunc("GET /api/audit", d.handleAudit)
	mux.HandleFunc("POST /api/audit", d.handleAudit)
	mux.HandleFunc("POST /api/migrate", d.handleMigrate)
	mux.HandleFunc("/api/lookup", d.handleLookup)
	mux.HandleFunc("GET /api/hfs/ls", d.handleHFSList)
	mux.HandleFunc("POST /api/hfs/extract", d.handleHFSExtract)
	mux.HandleFunc("POST /api/hfs/create", d.handleHFSCreate)
	mux.HandleFunc("POST /api/hfs/fix-icons", d.handleHFSFixIcons)
	mux.HandleFunc("POST /api/hfs/add", d.handleHFSAdd)
	mux.HandleFunc("POST /api/hfs/replace", d.handleHFSReplace)
	mux.HandleFunc("POST /api/hfs/rm", d.handleHFSRemove)
	mux.HandleFunc("POST /api/hfs/mkdir", d.handleHFSMkdir)
	mux.HandleFunc("GET /api/rsrc", d.handleRsrc)
	mux.HandleFunc("GET /api/apple2/ls", d.handleApple2List)
	mux.HandleFunc("POST /api/apple2/extract", d.handleApple2Extract)
	mux.HandleFunc("POST /api/apple2/convert", d.handleApple2Convert)
	mux.HandleFunc("GET /api/apple2/lookup", d.handleApple2Lookup)
	mux.HandleFunc("GET /api/apple2/preview", d.handleApple2Preview)
	mux.HandleFunc("GET /api/apple2/types", d.handleGetApple2Types)
	mux.HandleFunc("PUT /api/apple2/types", d.handlePutApple2Types)
	mux.HandleFunc("GET /api/prodos", d.handleGetProDOS)
	mux.HandleFunc("POST /api/prodos", d.handleSetProDOS)
	mux.HandleFunc("GET /api/rules", d.handleGetRules)
	mux.HandleFunc("PUT /api/rules", d.handlePutRules)
	mux.HandleFunc("POST /api/hfs/bluescsi", d.handleHFSBlueSCSI)
	mux.HandleFunc("POST /api/upload", d.handleUpload)
	mux.HandleFunc("POST /api/fetch", d.handleFetch)
	mux.HandleFunc("GET /api/archive-credentials", d.handleGetArchiveCredentials)
	mux.HandleFunc("PUT /api/archive-credentials", d.handlePutArchiveCredentials)
	mux.HandleFunc("DELETE /api/archive-credentials", d.handleDeleteArchiveCredentials)
	mux.HandleFunc("GET /api/archive/connectors", d.handleArchiveConnectors)
	mux.HandleFunc("GET /api/archive/{connector}/search", d.handleArchiveSearch)
	mux.HandleFunc("GET /api/archive/{connector}/item", d.handleArchiveItem)
	mux.HandleFunc("POST /api/archive/{connector}/download", d.handleArchiveDownload)
	mux.HandleFunc("GET /api/archive/apple2-docs/suggest", d.handleApple2DocsSuggest)
	return securityHeaders(d.authMiddleware(d.readOnlyMiddleware(mux)))
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; media-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'")
		h.ServeHTTP(w, r)
	})
}

func writeAPIJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func apiError(w http.ResponseWriter, status int, err error) {
	writeAPIJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, errOutsideRoot):
		return http.StatusForbidden
	case errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound
	case errors.Is(err, fork.ErrExists):
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

// request params: JSON body for POST, query string otherwise.
type params map[string]any

func readParams(r *http.Request) (params, error) {
	p := params{}
	if r.Method == http.MethodPost && r.Body != nil && strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		if err := dec.Decode(&p); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("bad JSON body: %w", err)
		}
	}
	for k, v := range r.URL.Query() {
		if _, ok := p[k]; !ok && len(v) > 0 {
			p[k] = v[0]
		}
	}
	return p, nil
}

func (p params) str(k string) string {
	switch v := p[k].(type) {
	case string:
		return v
	case float64:
		return fmt.Sprint(v)
	}
	return ""
}

func hasKey(p params, k string) bool { _, ok := p[k]; return ok }

func (p params) strList(k string) []string {
	switch v := p[k].(type) {
	case string:
		if s := strings.TrimSpace(v); s != "" {
			return []string{s}
		}
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	}
	return nil
}

func (p params) boolean(k string) bool {
	switch v := p[k].(type) {
	case bool:
		return v
	case string:
		b, _ := parseBool(v)
		return b
	}
	return false
}

func (d *daemon) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"version":   version,
		"backend":   d.cfg.Backend,
		"watch_dir": d.cfg.Watch,
	})
}

func (d *daemon) handleStatus(w http.ResponseWriter, r *http.Request) {
	scans, last := d.watcher.stats()
	resp := map[string]any{
		"status":        "ok",
		"version":       version,
		"backend":       d.cfg.Backend,
		"watch_dir":     d.cfg.Watch,
		"watch_enabled": d.cfg.Watch != "",
		"root":          d.cfg.Root,
		"listen":        d.cfg.Listen,
		"auto_fix_tc":   d.cfg.AutoFixTC,
		"rules":         d.cfg.Rules,
		"poll_interval": d.cfg.PollInterval.String(),
		"started":       d.started,
		"uptime":        time.Since(d.started).Round(time.Second).String(),
		"scans":         scans,
		"read_only":     d.cfg.ReadOnly,
		"auth_enabled":  d.cfg.AuthToken != "",
		"max_upload_mb": d.cfg.MaxUploadMB,
		"mdns":          d.cfg.MDNS,
		"mdns_name":     d.mdnsInstanceName(),
		"allow_private_fetch": d.cfg.AllowPrivateFetch,
	}
	if !last.IsZero() {
		resp["last_scan"] = last
	}
	writeAPIJSON(w, http.StatusOK, resp)
}

func (d *daemon) handleActivity(w http.ResponseWriter, r *http.Request) {
	writeAPIJSON(w, http.StatusOK, map[string]any{"events": d.events.list()})
}

type browseEntry struct {
	Name             string `json:"name"`
	Path             string `json:"path"`
	IsDir            bool   `json:"is_dir"`
	Size             int64  `json:"size"`
	DataForkSize     int64  `json:"data_fork_size"`
	ResourceForkSize int64  `json:"resource_fork_size"`
	Type             string `json:"type"`
	Creator          string `json:"creator"`
	HasFinderInfo    bool   `json:"has_finder_info"`
	Backend          string `json:"backend,omitempty"`
	Container        string `json:"container,omitempty"`
	Sidecar          bool   `json:"sidecar,omitempty"`
	IsDiskImage      bool   `json:"is_disk_image,omitempty"`
	ModTime          string `json:"mod_time"`
	Error            string `json:"error,omitempty"`
}

func (d *daemon) describe(full string, e browseEntry) browseEntry {
	if e.IsDir {
		if obj, err := fork.Load(full); err == nil {
			e.Backend = obj.Backend
			if obj.Meta.HasFinder {
				e.HasFinderInfo = true
			}
		}
		return e
	}
	if isSidecarPath(full) {
		e.Sidecar = true
	}
	l, err := loadAny(full)
	if err != nil {
		e.Error = err.Error()
		return e
	}
	e.DataForkSize = l.DataSize
	e.ResourceForkSize = l.RsrcSize
	e.Backend = l.Backend
	e.Container = l.Format
	if !e.Sidecar {
		e.IsDiskImage = hfs.IsDiskImage(full)
	}
	if l.HasFinder {
		e.HasFinderInfo = true
		e.Type = code(l.Type)
		e.Creator = code(l.Creator)
	}
	return e
}

func (d *daemon) handleBrowse(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	st, err := os.Stat(full)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	if !st.IsDir() {
		apiError(w, 400, fmt.Errorf("%s is not a directory", d.relPath(full)))
		return
	}
	des, err := os.ReadDir(full)
	if err != nil {
		apiError(w, 500, err)
		return
	}
	entries := []browseEntry{}
	for _, de := range des {
		fp := filepath.Join(full, de.Name())
		info, err := de.Info()
		if err != nil {
			continue
		}
		isDir := de.IsDir()
		if de.Type()&os.ModeSymlink != 0 {
			if tst, err := os.Stat(fp); err == nil {
				isDir = tst.IsDir()
			}
		}
		e := browseEntry{Name: de.Name(), Path: d.relPath(fp), IsDir: isDir, Size: info.Size(),
			ModTime: info.ModTime().Format(time.RFC3339)}
		if de.Type().IsRegular() || isDir {
			e = d.describe(fp, e)
		}
		entries = append(entries, e)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	parent := ""
	rel := d.relPath(full)
	if rel != "" {
		parent = filepath.ToSlash(filepath.Dir(rel))
		if parent == "." {
			parent = ""
		}
	}
	writeAPIJSON(w, 200, map[string]any{
		"path": rel, "parent": parent, "at_root": rel == "", "entries": entries,
	})
}

func (d *daemon) handleInspect(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	l, err := loadAny(full)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	dec := fork.DecodeFlags(l.Flags)
	j := inspectJSON{
		Path: d.relPath(full), Name: l.Name, Backend: l.Backend, Format: l.Format,
		DataForkSize: l.DataSize, ResourceForkSize: l.RsrcSize,
		Type: code(l.Type), Creator: code(l.Creator),
		FinderFlags: fmt.Sprintf("0x%04x", l.Flags), HasFinderInfo: l.HasFinder,
		Label: dec.Label, LabelName: dec.LabelName,
		HasBundle: dec.HasBundle, HasCustomIcon: dec.HasCustomIcon,
		Invisible: dec.Invisible, Stationery: dec.Stationery, Inited: dec.Inited,
		Comment: l.Comment,
		IsDir: l.IsDir,
	}
	if l.obj != nil && l.obj.SidecarPath != "" {
		j.Sidecar = d.relPath(l.obj.SidecarPath)
	}
	if !l.IsDir && !isSidecarPath(full) {
		j.IsDiskImage = hfs.IsDiskImage(full)
	}
	resp := map[string]any{"ok": true, "file": j, "sidecar_style": ""}
	if l.obj != nil {
		resp["sidecar_style"] = l.obj.SidecarStyle
	}
	// Suggest a Type/Creator fix when codes are missing.
	if !l.IsDir && l.obj != nil {
		missing := !l.HasFinder || fork.IsBlank(l.Type) || fork.IsBlank(l.Creator)
		if missing {
			if err := fork.LoadData(l.obj); err == nil {
				if m, ok := d.detector().Detect(filepath.Base(full), l.obj.DataFork); ok {
					resp["suggested"] = map[string]string{"type": code(m.Type), "creator": code(m.Creator), "rule": m.Rule, "by": m.By}
				}
			}
		}
	}
	writeAPIJSON(w, 200, resp)
}

func (d *daemon) handleSetTC(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	typ, creator, flags := p.str("type"), p.str("creator"), p.str("flags")
	if typ == "" && creator == "" && flags == "" {
		apiError(w, 400, errors.New("need type, creator, and/or flags"))
		return
	}
	if typ != "" && len(typ) != 4 {
		apiError(w, 400, fmt.Errorf("type must be exactly 4 characters, got %q", typ))
		return
	}
	if creator != "" && len(creator) != 4 {
		apiError(w, 400, fmt.Errorf("creator must be exactly 4 characters, got %q", creator))
		return
	}
	var fv uint16
	if flags != "" {
		if fv, err = parseFlags16(flags); err != nil {
			apiError(w, 400, err)
			return
		}
	}
	d.opMu.Lock()
	defer d.opMu.Unlock()
	obj, err := fork.Load(full)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	fi := obj.Meta.FinderInfo
	if typ != "" {
		_ = fi.SetType(typ)
	}
	if creator != "" {
		_ = fi.SetCreator(creator)
	}
	if flags != "" {
		fi.SetFlags(fv)
	}
	be, style, err := fork.ChooseBackend(full, d.backendParam(p))
	if err == nil && !p.boolean("dry_run") {
		err = fork.StoreMeta(full, be, style, fork.Meta{FinderInfo: fi, HasFinder: true})
	}
	if err != nil {
		apiError(w, 500, err)
		return
	}
	rel := d.relPath(full)
	action := "set-tc"
	if p.boolean("dry_run") {
		action = "would set-tc"
	} else {
		d.events.add("info", "set-tc", rel, fmt.Sprintf("type %s creator %s flags 0x%04x [%s]", quoteCode(fi.Type()), quoteCode(fi.Creator()), fi.Flags(), be))
	}
	writeAPIJSON(w, 200, map[string]any{"ok": true, "action": action, "path": rel,
		"type": code(fi.Type()), "creator": code(fi.Creator()), "finder_flags": fmt.Sprintf("0x%04x", fi.Flags()),
		"backend": be, "dry_run": p.boolean("dry_run")})
}

func (d *daemon) handleSetComment(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	if _, ok := p["comment"]; !ok {
		apiError(w, 400, errors.New("missing comment parameter"))
		return
	}
	comment := p.str("comment")
	if len(comment) > fork.MaxCommentLen {
		apiError(w, 400, fmt.Errorf("comment is %d bytes (Classic Mac limit is %d bytes)", len(comment), fork.MaxCommentLen))
		return
	}
	d.opMu.Lock()
	defer d.opMu.Unlock()
	if _, err := os.Stat(full); err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	be, style, err := fork.ChooseBackend(full, d.backendParam(p))
	if err == nil && !p.boolean("dry_run") {
		err = fork.StoreMeta(full, be, style, fork.Meta{Comment: comment, HasComment: true})
	}
	if err != nil {
		apiError(w, 500, err)
		return
	}
	rel := d.relPath(full)
	action := "set-comment"
	if comment == "" {
		action = "clear-comment"
	}
	if p.boolean("dry_run") {
		action = "would " + action
	} else if d.events != nil {
		d.events.add("info", "set-comment", rel, fmt.Sprintf("%s [%s]", action, be))
	}
	writeAPIJSON(w, 200, map[string]any{
		"ok": true, "action": action, "path": rel,
		"comment": comment, "backend": be, "dry_run": p.boolean("dry_run"),
	})
}

func (d *daemon) backendParam(p params) string {
	if b := p.str("backend"); b != "" {
		return b
	}
	return d.cfg.Backend
}

func (d *daemon) detector() *typecreator.Detector {
	d.detMu.RLock()
	det := d.det
	d.detMu.RUnlock()
	if det != nil {
		return det
	}
	return typecreator.New()
}

func (d *daemon) reloadRules(rules []typecreator.Rule) {
	det := typecreator.New()
	if len(rules) > 0 {
		det.AddCustom(rules)
	}
	d.detMu.Lock()
	d.det = det
	d.detMu.Unlock()
	if d.watcher != nil {
		d.watcher.setDetector(det)
	}
}

func (d *daemon) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.cfg.AuthToken == "" || !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		authorized := false
		auth := r.Header.Get("Authorization")
		if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			tok := strings.TrimSpace(auth[7:])
			if subtle.ConstantTimeCompare([]byte(tok), []byte(d.cfg.AuthToken)) == 1 {
				authorized = true
			}
		} else if _, pass, ok := r.BasicAuth(); ok {
			if subtle.ConstantTimeCompare([]byte(pass), []byte(d.cfg.AuthToken)) == 1 {
				authorized = true
			}
		}
		if !authorized {
			w.Header().Set("WWW-Authenticate", `Bearer realm="ResFork"`)
			apiError(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (d *daemon) readOnlyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !d.cfg.ReadOnly || !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		case http.MethodPost:
			if r.URL.Path == "/api/audit" || r.URL.Path == "/api/lookup" {
				next.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == "/api/pack" && peekBoolParam(r, "download") {
				next.ServeHTTP(w, r)
				return
			}
			switch r.URL.Path {
			case "/api/set-tc", "/api/set-flags", "/api/fix-tc", "/api/fix-icons", "/api/unpack", "/api/migrate", "/api/hfs/extract":
				if peekBoolParam(r, "dry_run") {
					next.ServeHTTP(w, r)
					return
				}
			}
		}
		apiError(w, http.StatusForbidden, errors.New("server is in read-only mode"))
	})
}

func peekBoolParam(r *http.Request, key string) bool {
	if v := r.URL.Query().Get(key); v != "" {
		b, _ := parseBool(v)
		if b {
			return true
		}
	}
	if r.Body == nil || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || len(body) == 0 {
		return false
	}
	var p params
	if err := json.Unmarshal(body, &p); err != nil {
		return false
	}
	return p.boolean(key)
}

type fixItem struct {
	Path       string `json:"path"`
	Action     string `json:"action"`
	OldType    string `json:"old_type"`
	OldCreator string `json:"old_creator"`
	NewType    string `json:"new_type,omitempty"`
	NewCreator string `json:"new_creator,omitempty"`
	Rule       string `json:"rule,omitempty"`
	By         string `json:"by,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func (d *daemon) handleFixTC(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	dry, force, rec := p.boolean("dry_run"), p.boolean("force"), p.boolean("recursive")
	backend := d.backendParam(p)
	det := d.detector()
	d.opMu.Lock()
	defer d.opMu.Unlock()
	items := []fixItem{}
	var errs []string
	err = walk([]string{full}, rec || (isDir(full) && !hasKey(p, "recursive")), func(fp string) error {
		if isDir(fp) || isSidecarPath(fp) {
			return nil
		}
		obj, err := fork.Load(fp)
		if err != nil {
			errs = append(errs, fp+": "+err.Error())
			return nil
		}
		if fork.IsAppleIIFile(fp) {
			items = append(items, fixItem{Path: d.relPath(fp), Action: "skipped", Reason: "Apple II file",
				OldType: code(obj.Meta.FinderInfo.Type()), OldCreator: code(obj.Meta.FinderInfo.Creator())})
			return nil
		}
		fi := obj.Meta.FinderInfo
		curT, curC := fi.Type(), fi.Creator()
		missing := !obj.Meta.HasFinder || fork.IsBlank(curT) || fork.IsBlank(curC)
		if !missing && !force {
			return nil
		}
		if err := fork.LoadData(obj); err != nil {
			errs = append(errs, fp+": "+err.Error())
			return nil
		}
		m, ok := det.Detect(filepath.Base(fp), obj.DataFork)
		it := fixItem{Path: d.relPath(fp), OldType: code(curT), OldCreator: code(curC)}
		if !ok {
			it.Action, it.Reason = "skipped", "no matching rule"
			items = append(items, it)
			return nil
		}
		newT, newC := m.Type, m.Creator
		if !force && obj.Meta.HasFinder {
			if !fork.IsBlank(curT) {
				newT = curT
			}
			if !fork.IsBlank(curC) {
				newC = curC
			}
		}
		if obj.Meta.HasFinder && newT == curT && newC == curC {
			return nil
		}
		_ = fi.SetType(newT)
		_ = fi.SetCreator(newC)
		it.NewType, it.NewCreator, it.Rule, it.By = code(newT), code(newC), m.Rule, m.By
		if dry {
			it.Action = "would_fix"
		} else {
			be, style, err := fork.ChooseBackend(fp, backend)
			if err == nil {
				err = fork.StoreMeta(fp, be, style, fork.Meta{FinderInfo: fi, HasFinder: true})
			}
			if err != nil {
				it.Action, it.Reason = "error", err.Error()
				errs = append(errs, fp+": "+err.Error())
			} else {
				it.Action = "fixed"
			}
		}
		items = append(items, it)
		return nil
	})
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	changed := 0
	for _, it := range items {
		if it.Action == "fixed" || it.Action == "would_fix" {
			changed++
		}
	}
	if !dry {
		d.events.add("info", "fix-tc", d.relPath(full), fmt.Sprintf("%d file(s) fixed", changed))
	}
	writeAPIJSON(w, 200, map[string]any{"ok": len(errs) == 0, "dry_run": dry, "changed": changed, "results": items, "errors": errs})
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (d *daemon) handleUnpack(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	outDir := ""
	if o := p.str("out"); o != "" {
		outDir, err = d.resolve(o)
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	}
	backend := d.backendParam(p)
	d.opMu.Lock()
	defer d.opMu.Unlock()
	res, err := unpackOne(full, outDir, backend, sidecarStyleFor(backend), p.boolean("dry_run"), p.boolean("force"), io.Discard, true)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	res.Path = d.relPath(full)
	res.Output = d.relPath(res.Output)
	if !res.DryRun {
		d.events.add("info", "unpack", res.Path, "-> "+res.Output+" ["+res.Backend+"]")
	}
	writeAPIJSON(w, 200, map[string]any{"ok": true, "result": res})
}

func (d *daemon) handlePack(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	if isDir(full) {
		apiError(w, 400, errors.New("pack needs a file, not a directory"))
		return
	}
	format := p.str("format")
	if format == "" {
		format = "macbinary"
	}
	obj, err := fork.Load(full)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	if err := fork.LoadData(obj); err != nil {
		apiError(w, 500, err)
		return
	}
	f := &codec.File{Name: filepath.Base(full), DataFork: obj.DataFork, ResourceFork: obj.Meta.ResourceFork, HasFinder: obj.Meta.HasFinder}
	f.FinderInfo = obj.Meta.FinderInfo.Raw
	if obj.Meta.HasDates {
		f.Created = uint32(obj.Meta.Dates.Create)
		f.Modified = uint32(obj.Meta.Dates.Modify)
	}
	var data []byte
	ext := ".bin"
	switch format {
	case "macbinary":
		data = codec.EncodeMacBinary(f)
	case "binhex":
		data, ext = codec.EncodeBinHex(f), ".hqx"
	case "applesingle":
		data, ext = codec.EncodeAppleSingle(f), ".as"
	default:
		apiError(w, 400, fmt.Errorf("unknown format %q", format))
		return
	}
	name := filepath.Base(full) + ext
	if p.boolean("download") || r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+urlEscape(name))
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		_, _ = w.Write(data)
		return
	}
	dst := filepath.Join(filepath.Dir(full), name)
	if _, err := os.Lstat(dst); err == nil && !p.boolean("force") {
		apiError(w, 409, fmt.Errorf("%s already exists (use force)", name))
		return
	}
	if !p.boolean("dry_run") {
		d.opMu.Lock()
		err = fork.WriteOutput(dst, data, 0o644, p.boolean("force"))
		d.opMu.Unlock()
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
		d.events.add("info", "pack", d.relPath(full), "-> "+name)
	}
	action := "packed"
	if p.boolean("dry_run") {
		action = "would_pack"
	}
	writeAPIJSON(w, 200, map[string]any{"ok": true, "action": action, "path": d.relPath(full), "output": d.relPath(dst),
		"format": format, "output_size": len(data), "data_fork_size": len(f.DataFork), "resource_fork_size": len(f.ResourceFork)})
}

func urlEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (d *daemon) handleAudit(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	rec := true
	if _, ok := p["recursive"]; ok {
		rec = p.boolean("recursive")
	}
	rep, err := auditDir(full, rec)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	rep.Root = d.relPath(full)
	for i := range rep.Issues {
		rep.Issues[i].Path = d.relPath(rep.Issues[i].Path)
	}
	writeAPIJSON(w, 200, rep)
}

func (d *daemon) handleMigrate(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	args := []string{"--json"}
	if p.boolean("dry_run") {
		args = append(args, "--dry-run")
	}
	if p.boolean("cleanup") {
		args = append(args, "--cleanup")
	}
	rec := true
	if _, ok := p["recursive"]; ok {
		rec = p.boolean("recursive")
	}
	if rec {
		args = append(args, "-r")
	}
	if v := p.str("from"); v != "" {
		args = append(args, "--from", v)
	}
	if v := p.str("to"); v != "" {
		args = append(args, "--to", v)
	} else {
		to := d.cfg.Backend
		args = append(args, "--to", to)
	}
	args = append(args, full)
	var out, errb strings.Builder
	d.opMu.Lock()
	merr := cmdMigrate(args, &out, &errb)
	d.opMu.Unlock()
	var results []migrateResult
	if jerr := json.Unmarshal([]byte(out.String()), &results); jerr != nil {
		if merr == nil {
			merr = jerr
		}
	}
	if merr != nil && len(results) == 0 {
		apiError(w, statusFor(merr), merr)
		return
	}
	for i := range results {
		results[i].Sidecar = d.relPath(results[i].Sidecar)
		results[i].Target = d.relPath(results[i].Target)
	}
	if results == nil {
		results = []migrateResult{}
	}
	if !p.boolean("dry_run") {
		n := 0
		for _, x := range results {
			if x.Action == "migrated" {
				n++
			}
		}
		d.events.add("info", "migrate", d.relPath(full), fmt.Sprintf("%d sidecar(s) migrated", n))
	}
	resp := map[string]any{"ok": merr == nil, "dry_run": p.boolean("dry_run"), "results": results}
	if merr != nil {
		resp["error"] = merr.Error()
	}
	writeAPIJSON(w, 200, resp)
}
