package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/apple2"
	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/hfs"
)

func (d *daemon) apple2TypesFilePath() string {
	if d.cfg.Rules != "" {
		return filepath.Join(filepath.Dir(d.cfg.Rules), "apple2-types.json")
	}
	return filepath.Join(d.root, ".resfork-apple2-types.json")
}

func (d *daemon) apple2Catalog() *apple2.Catalog {
	ov, _ := apple2.LoadUserOverrides(d.apple2TypesFilePath())
	return apple2.NewCatalog(ov)
}

func (d *daemon) handleApple2List(w http.ResponseWriter, r *http.Request) {
	full, err := d.resolve(r.URL.Query().Get("path"))
	if err != nil {
		apiError(w, 400, err)
		return
	}
	disk, err := apple2.Open(full)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	if disk.Filesystem == apple2.FSHFS {
		raw := disk.RawBytes()
		v, herr := hfs.OpenReader(bytes.NewReader(raw), int64(len(raw)))
		if herr != nil {
			apiError(w, 400, fmt.Errorf("HFS volume inside %s: %w", d.relPath(full), herr))
			return
		}
		writeAPIJSON(w, http.StatusOK, map[string]any{
			"path": d.relPath(full), "container": disk.Container, "filesystem": "hfs",
			"volume_name": v.Info().VolumeName, "entries": v.List(),
		})
		return
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"path": d.relPath(full), "container": disk.Container, "sector_order": disk.SectorOrder,
		"filesystem": disk.Filesystem, "volume_name": disk.VolumeName,
		"total_blocks": disk.TotalBlocks, "dos_volume": disk.DOSVolume,
		"comment": disk.Comment, "entries": disk.Entries,
	})
}

func (d *daemon) handleApple2Extract(w http.ResponseWriter, r *http.Request) {
	if d.cfg.ReadOnly {
		apiError(w, 403, errors.New("server is in read-only mode"))
		return
	}
	var req struct {
		Path      string `json:"path"`
		Dest      string `json:"dest"`
		File      string `json:"file"`
		NAPS      bool   `json:"naps"`
		Overwrite bool   `json:"overwrite"`
		DryRun    bool   `json:"dry_run"`
		Backend   string `json:"backend"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(req.Path)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	dest := req.Dest
	if dest == "" {
		base := filepath.Base(full)
		dest = filepath.Join(filepath.Dir(d.relPath(full)), strings.TrimSuffix(base, filepath.Ext(base)))
	}
	destFull, err := d.resolve(dest)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	disk, err := apple2.Open(full)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	be := req.Backend
	if be == "" {
		be = d.cfg.Backend
	}
	res, err := disk.Extract(apple2.ExtractOptions{
		DestDir:      destFull,
		OnlyFile:     req.File,
		Backend:      be,
		SidecarStyle: "",
		NAPS:         req.NAPS,
		Overwrite:    req.Overwrite,
		DryRun:       req.DryRun,
	})
	if err != nil {
		apiError(w, 400, err)
		return
	}
	res.DestDir = d.relPath(destFull)
	for i := range res.Files {
		res.Files[i].OutputPath = d.relPath(res.Files[i].OutputPath)
	}
	writeAPIJSON(w, http.StatusOK, res)
}

func (d *daemon) handleApple2Convert(w http.ResponseWriter, r *http.Request) {
	if d.cfg.ReadOnly {
		apiError(w, 403, errors.New("server is in read-only mode"))
		return
	}
	var req struct {
		Path      string `json:"path"`
		Format    string `json:"format"`
		Dest      string `json:"dest"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(req.Path)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	if req.Format == "" {
		apiError(w, 400, fmt.Errorf("format is required (po, do, dsk, or 2mg)"))
		return
	}
	dest := req.Dest
	if dest == "" {
		ext := "." + strings.TrimPrefix(strings.ToLower(req.Format), ".")
		rel := d.relPath(full)
		dest = strings.TrimSuffix(rel, filepath.Ext(rel)) + ext
	}
	destFull, err := d.resolve(dest)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	disk, outOrder, err := apple2.ConvertFile(full, destFull, req.Format, req.Overwrite)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"source": d.relPath(full), "output": d.relPath(destFull),
		"filesystem": disk.Filesystem, "from_order": disk.SectorOrder,
		"to_order": outOrder, "format": strings.ToLower(req.Format),
	})
}

func (d *daemon) handleApple2Lookup(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	plat := r.URL.Query().Get("platform")
	cat := d.apple2Catalog()
	matches := cat.Search(q, plat)
	if matches == nil {
		matches = []apple2.FileTypeEntry{}
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"query": q, "platform": plat, "results": matches})
}

func (d *daemon) handleApple2Preview(w http.ResponseWriter, r *http.Request) {
	full, err := d.resolve(r.URL.Query().Get("path"))
	if err != nil {
		apiError(w, 400, err)
		return
	}
	entry := r.URL.Query().Get("entry")
	maxBytes := 65536
	if ms := r.URL.Query().Get("max"); ms != "" {
		if v, err := strconv.Atoi(ms); err == nil && v > 0 && v <= 1<<20 {
			maxBytes = v
		}
	}
	var raw []byte
	if entry != "" {
		disk, err := apple2.Open(full)
		if err != nil {
			apiError(w, 400, err)
			return
		}
		e := disk.FindEntry(entry)
		if e == nil {
			apiError(w, 404, fmt.Errorf("entry %q not found", entry))
			return
		}
		raw, _, err = disk.ReadForks(e)
		if err != nil {
			apiError(w, 400, err)
			return
		}
	} else {
		raw, err = fork.ReadFileLimited(full, 16<<20)
		if err != nil {
			apiError(w, 400, err)
			return
		}
	}
	text, truncated := apple2.PreviewText(raw, maxBytes)
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"path": d.relPath(full), "entry": entry, "size": len(raw),
		"truncated": truncated, "text": text,
	})
}

func (d *daemon) handleGetApple2Types(w http.ResponseWriter, r *http.Request) {
	ov, err := apple2.LoadUserOverrides(d.apple2TypesFilePath())
	if err != nil {
		apiError(w, 500, err)
		return
	}
	if ov == nil {
		ov = []apple2.UserTypeOverride{}
	}
	writeAPIJSON(w, http.StatusOK, apple2.UserTypeFile{Overrides: ov})
}

func (d *daemon) handlePutApple2Types(w http.ResponseWriter, r *http.Request) {
	if d.cfg.ReadOnly {
		apiError(w, 403, errors.New("server is in read-only mode"))
		return
	}
	var f apple2.UserTypeFile
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&f); err != nil {
		apiError(w, 400, err)
		return
	}
	if err := apple2.SaveUserOverrides(d.apple2TypesFilePath(), f.Overrides); err != nil {
		apiError(w, 500, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, f)
}

func (d *daemon) handleGetProDOS(w http.ResponseWriter, r *http.Request) {
	full, err := d.resolve(r.URL.Query().Get("path"))
	if err != nil {
		apiError(w, 400, err)
		return
	}
	v, _, err := viewProDOS(full)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	v.Path = d.relPath(full)
	writeAPIJSON(w, http.StatusOK, v)
}

func (d *daemon) handleSetProDOS(w http.ResponseWriter, r *http.Request) {
	if d.cfg.ReadOnly {
		apiError(w, 403, errors.New("server is in read-only mode"))
		return
	}
	var req struct {
		Path     string `json:"path"`
		FileType string `json:"file_type"`
		AuxType  string `json:"aux_type"`
		Access   string `json:"access"`
		Created  string `json:"created"`
		Modified string `json:"modified"`
		Force    bool   `json:"force"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		apiError(w, 400, err)
		return
	}
	full, err := d.resolve(req.Path)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	tv, err := parseProDOSNum(req.FileType)
	if err != nil || tv > 0xFFFF {
		apiError(w, 400, fmt.Errorf("bad file_type %q", req.FileType))
		return
	}
	var av uint64
	if req.AuxType != "" {
		av, err = parseProDOSNum(req.AuxType)
		if err != nil {
			apiError(w, 400, fmt.Errorf("bad aux_type %q", req.AuxType))
			return
		}
	}
	access := uint16(fork.DefaultProDOSAccess)
	if req.Access != "" {
		xv, err := parseProDOSNum(req.Access)
		if err != nil || xv > 0xFFFF {
			apiError(w, 400, fmt.Errorf("bad access %q", req.Access))
			return
		}
		access = uint16(xv)
	}
	var cr, md time.Time
	if req.Created != "" {
		cr, err = parseFlexibleDate(req.Created)
		if err != nil {
			apiError(w, 400, err)
			return
		}
	}
	if req.Modified != "" {
		md, err = parseFlexibleDate(req.Modified)
		if err != nil {
			apiError(w, 400, err)
			return
		}
	}
	if _, err := apple2.WriteProDOSMetadata(full, uint16(tv), uint32(av), access, nil, cr, md, d.cfg.Backend, ""); err != nil {
		apiError(w, 400, err)
		return
	}
	v, _, err := viewProDOS(full)
	if err != nil {
		apiError(w, 500, err)
		return
	}
	v.Path = d.relPath(full)
	writeAPIJSON(w, http.StatusOK, v)
}
