package main

import (
	"encoding/base64"
	"errors"
	"strconv"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/hfs"
)

// hfsAPIEntry is one folder or file inside an HFS image, as returned by
// GET /api/hfs/ls. Sizes are exposed as data_size / rsrc_size, with the
// CLI's data_fork_size / resource_fork_size names kept as aliases.
type hfsAPIEntry struct {
	Path             string `json:"path"`
	Name             string `json:"name"`
	IsDir            bool   `json:"is_dir"`
	Type             string `json:"type,omitempty"`
	Creator          string `json:"creator,omitempty"`
	FinderFlags      string `json:"finder_flags,omitempty"`
	DataSize         int64  `json:"data_size"`
	RsrcSize         int64  `json:"rsrc_size"`
	DataForkSize     int64  `json:"data_fork_size"`
	ResourceForkSize int64  `json:"resource_fork_size"`
	Created          string `json:"created,omitempty"`
	Modified         string `json:"modified,omitempty"`
}

// hfsRelErr rewrites an hfs error that starts with the absolute image path
// so API clients see the path relative to the share root.
func (d *daemon) hfsRelErr(full string, err error) error {
	msg := err.Error()
	if strings.HasPrefix(msg, full+": ") {
		return errors.New(d.relPath(full) + msg[len(full):])
	}
	return err
}

// hfsOpenError maps an hfs.Open failure to an HTTP status. A missing file is
// 404; anything that is not a readable Classic HFS image is 400.
func hfsOpenError(err error) int {
	if errors.Is(err, fs.ErrNotExist) {
		return http.StatusNotFound
	}
	if errors.Is(err, fs.ErrPermission) {
		return http.StatusForbidden
	}
	return http.StatusBadRequest
}

// resolveHFSImage resolves a client path to a regular file inside the share
// root. It writes the error response itself and returns ok=false on failure.
func (d *daemon) resolveHFSImage(w http.ResponseWriter, p string) (string, bool) {
	if strings.TrimSpace(p) == "" {
		apiError(w, http.StatusBadRequest, errors.New("missing image path"))
		return "", false
	}
	full, err := d.resolve(p)
	if err != nil {
		apiError(w, statusFor(err), err)
		return "", false
	}
	st, err := os.Stat(full)
	if err != nil {
		apiError(w, statusFor(err), err)
		return "", false
	}
	if st.IsDir() {
		apiError(w, http.StatusBadRequest, fmt.Errorf("%s is a directory, not an HFS disk image", d.relPath(full)))
		return "", false
	}
	if !st.Mode().IsRegular() {
		apiError(w, http.StatusBadRequest, fmt.Errorf("%s is not a regular file", d.relPath(full)))
		return "", false
	}
	return full, true
}

// handleHFSList serves GET /api/hfs/ls?path=<relpath>.
func (d *daemon) handleHFSList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed; use GET"))
		return
	}
	full, ok := d.resolveHFSImage(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	v, err := hfs.Open(full)
	if err != nil {
		apiError(w, hfsOpenError(err), d.hfsRelErr(full, err))
		return
	}
	defer v.Close()
	info := v.Info()
	rel := d.relPath(full)
	entries := []hfsAPIEntry{}
	for _, e := range v.List() {
		j := hfsAPIEntry{
			Path: e.Path, Name: e.Name, IsDir: e.IsDir,
			DataSize: e.DataSize, RsrcSize: e.RsrcSize,
			DataForkSize: e.DataSize, ResourceForkSize: e.RsrcSize,
			Created: timeStr(e.Created), Modified: timeStr(e.Modified),
		}
		if !e.IsDir {
			j.Type, j.Creator = code(e.Type), code(e.Creator)
			j.FinderFlags = fmt.Sprintf("0x%04x", e.Flags)
		}
		entries = append(entries, j)
	}
	writeAPIJSON(w, http.StatusOK, struct {
		OK      bool          `json:"ok"`
		Path    string        `json:"path"`
		Volume  hfsVolumeJSON `json:"volume"`
		Entries []hfsAPIEntry `json:"entries"`
	}{
		OK:   true,
		Path: rel,
		Volume: hfsVolumeJSON{
			Image: rel, Container: info.Container, Filesystem: info.Filesystem, VolumeName: info.VolumeName,
			Created: timeStr(info.Created), Modified: timeStr(info.Modified),
			AllocationBlockSize: info.AllocationBlockSize, AllocationBlocks: info.AllocationBlocks,
			FreeBlocks: info.FreeBlocks, FileCount: info.FileCount, FolderCount: info.FolderCount,
			PartitionOffset: info.PartitionOffset,
		},
		Entries: entries,
	})
}

// defaultHFSOut returns the default extraction folder for an image:
// "<image>-extracted" beside the image.
func defaultHFSOut(image string) string {
	base := filepath.Base(image)
	return filepath.Join(filepath.Dir(image), strings.TrimSuffix(base, filepath.Ext(base))+"-extracted")
}

type hfsExtractFile struct {
	Path        string `json:"path"`
	Output      string `json:"output"`
	IsDir       bool   `json:"is_dir"`
	DataSize    int64  `json:"data_size"`
	RsrcSize    int64  `json:"rsrc_size"`
	Type        string `json:"type,omitempty"`
	Creator     string `json:"creator,omitempty"`
	FinderFlags string `json:"finder_flags,omitempty"`
	Action      string `json:"action"`
}

// handleHFSExtract serves POST /api/hfs/extract.
// Body: {"path": "<relpath>", "out": "<optional relpath>", "backend": "<optional>", "dry_run": true|false}
func (d *daemon) handleHFSExtract(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed; use POST"))
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	full, ok := d.resolveHFSImage(w, p.str("path"))
	if !ok {
		return
	}

	backend := strings.TrimSpace(p.str("backend"))
	switch backend {
	case "":
		backend = d.cfg.Backend
		if backend == "" {
			backend = "auto"
		}
	case "auto", "xattr", "appledouble", "dotunderscore":
	default:
		apiError(w, http.StatusBadRequest, fmt.Errorf("unknown backend %q (want xattr, appledouble, dotunderscore, or auto)", backend))
		return
	}
	dry := p.boolean("dry_run")

	var outFull string
	if outReq := strings.TrimSpace(p.str("out")); outReq != "" {
		outFull, err = d.resolve(outReq)
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	} else {
		// Default beside the image; re-resolve so a symlink at the default
		// location cannot point outside the root.
		outFull, err = d.resolve(d.relPath(defaultHFSOut(full)))
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	}
	if !within(d.root, outFull) {
		apiError(w, http.StatusForbidden, errOutsideRoot)
		return
	}
	if outFull == d.root {
		apiError(w, http.StatusBadRequest, errors.New("output folder must be a subfolder of the share root, not the root itself"))
		return
	}
	if outFull == full {
		apiError(w, http.StatusBadRequest, errors.New("output folder is the image itself"))
		return
	}
	if st, err := os.Stat(outFull); err == nil && !st.IsDir() {
		apiError(w, http.StatusBadRequest, fmt.Errorf("output %s exists and is not a directory", d.relPath(outFull)))
		return
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		apiError(w, statusFor(err), err)
		return
	}

	v, err := hfs.Open(full)
	if err != nil {
		apiError(w, hfsOpenError(err), d.hfsRelErr(full, err))
		return
	}
	defer v.Close()

	overwrite := p.boolean("overwrite") || p.boolean("force")
	selected := p.strList("entries")
	if single := strings.TrimSpace(p.str("entry")); single != "" {
		selected = append(selected, single)
	}
	d.opMu.Lock()
	results, xerr := v.Extract(outFull, backend, hfs.ExtractOptions{DryRun: dry, Overwrite: overwrite, Paths: selected})
	d.opMu.Unlock()

	files := []hfsExtractFile{}
	nFiles, nDirs := 0, 0
	for _, x := range results {
		if x.IsDir {
			nDirs++
		} else {
			nFiles++
		}
		files = append(files, hfsExtractFile{
			Path: x.Path, Output: d.relPath(x.Output), IsDir: x.IsDir,
			DataSize: x.DataForkSize, RsrcSize: x.ResourceForkSize,
			Type: x.Type, Creator: x.Creator, FinderFlags: x.FinderFlags, Action: x.Action,
		})
	}
	rel := d.relPath(full)
	outRel := d.relPath(outFull)
	if xerr != nil {
		status := http.StatusBadRequest
		if errors.Is(xerr, fork.ErrExists) {
			status = http.StatusConflict
		}
		writeAPIJSON(w, status, map[string]any{
			"ok": false, "error": xerr.Error(), "path": rel, "out": outRel, "output": outRel,
			"backend": backend, "dry_run": dry, "files": nFiles, "dirs": nDirs, "entries": files,
		})
		return
	}
	if !dry && d.events != nil {
		d.events.add("info", "hfs-extract", rel, fmt.Sprintf("%d file(s), %d folder(s) extracted to %s [%s]", nFiles, nDirs, outRel, backend))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok": true, "path": rel, "out": outRel, "output": outRel,
		"backend": backend, "dry_run": dry, "volume": v.Info().VolumeName,
		"files": nFiles, "dirs": nDirs, "file_count": nFiles, "dir_count": nDirs,
		"entries": files,
	})
}

// handleHFSCreate serves POST /api/hfs/create.
// Body: {"src": "<relpath>", "out": "<optional relpath>", "name": "<optional>", "size": "auto|1440K|20M|...", "format": "raw|dc42", "backend": "auto|..."}
func (d *daemon) handleHFSCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed; use POST"))
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	srcReq := strings.TrimSpace(p.str("src"))
	if srcReq == "" {
		srcReq = strings.TrimSpace(p.str("path"))
	}
	if srcReq == "" {
		apiError(w, http.StatusBadRequest, errors.New("missing source folder path"))
		return
	}
	srcFull, err := d.resolve(srcReq)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	st, err := os.Stat(srcFull)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	if !st.IsDir() {
		apiError(w, http.StatusBadRequest, fmt.Errorf("%s is not a directory", d.relPath(srcFull)))
		return
	}

	bootable := p.boolean("bootable")
	driverReq := strings.TrimSpace(p.str("driver"))
	driverB64 := strings.TrimSpace(p.str("driver_base64"))
	if driverReq != "" && driverB64 != "" {
		apiError(w, http.StatusBadRequest, errors.New("specify either driver path or driver_base64, not both"))
		return
	}
	var driverFull string
	if driverReq != "" {
		driverFull, err = d.resolve(driverReq)
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	} else if driverB64 != "" {
		const maxDriverUpload = 256 << 10 // 256 KiB
		rawDriver, derr := base64.StdEncoding.DecodeString(driverB64)
		if derr != nil {
			apiError(w, http.StatusBadRequest, fmt.Errorf("invalid driver_base64: %w", derr))
			return
		}
		if len(rawDriver) == 0 {
			apiError(w, http.StatusBadRequest, errors.New("uploaded driver binary is empty"))
			return
		}
		if len(rawDriver) > maxDriverUpload {
			apiError(w, http.StatusBadRequest, fmt.Errorf("uploaded driver binary is too large (%d bytes, max %d)", len(rawDriver), maxDriverUpload))
			return
		}
		tf, terr := os.CreateTemp("", "resfork-driver-*.bin")
		if terr != nil {
			apiError(w, http.StatusInternalServerError, terr)
			return
		}
		tmpDriverPath := tf.Name()
		defer os.Remove(tmpDriverPath)
		if _, werr := tf.Write(rawDriver); werr != nil {
			tf.Close()
			apiError(w, http.StatusInternalServerError, werr)
			return
		}
		if cerr := tf.Close(); cerr != nil {
			apiError(w, http.StatusInternalServerError, cerr)
			return
		}
		driverFull = tmpDriverPath
	}
	format := strings.ToLower(strings.TrimSpace(p.str("format")))
	if format == "" {
		if bootable || driverFull != "" {
			format = hfs.FormatAPM
		} else {
			format = hfs.FormatRaw
		}
	}
	if format != hfs.FormatRaw && format != hfs.FormatDC42 && format != hfs.FormatAPM {
		apiError(w, http.StatusBadRequest, fmt.Errorf("unknown format %q (want raw, dc42, or apm)", format))
		return
	}

	backend := strings.TrimSpace(p.str("backend"))
	switch backend {
	case "":
		backend = "auto"
	case "auto", "xattr", "appledouble", "dotunderscore", "plain":
	default:
		apiError(w, http.StatusBadRequest, fmt.Errorf("unknown backend %q (want auto, xattr, appledouble, dotunderscore, or plain)", backend))
		return
	}

	ext := ".dsk"
	switch format {
	case hfs.FormatDC42:
		ext = ".dc42"
	case hfs.FormatAPM:
		ext = ".hda"
	}
	outReq := strings.TrimSpace(p.str("out"))
	var outFull string
	if outReq != "" {
		outFull, err = d.resolve(outReq)
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	} else {
		if srcFull == d.root {
			apiError(w, http.StatusBadRequest, errors.New("output image path is required when packing the share root"))
			return
		}
		defOut := filepath.Clean(srcFull) + ext
		outFull, err = d.resolve(d.relPath(defOut))
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	}
	if !within(d.root, outFull) {
		apiError(w, http.StatusForbidden, errOutsideRoot)
		return
	}
	if outFull == d.root {
		apiError(w, http.StatusBadRequest, errors.New("output image path cannot be the share root"))
		return
	}
	if outFull == srcFull || within(srcFull, outFull) {
		apiError(w, http.StatusBadRequest, errors.New("output image cannot be inside the source folder"))
		return
	}
	if ost, err := os.Stat(outFull); err == nil && ost.IsDir() {
		apiError(w, http.StatusBadRequest, fmt.Errorf("output %s exists and is a directory", d.relPath(outFull)))
		return
	}

	d.opMu.Lock()
	res, cerr := hfs.Create(srcFull, outFull, hfs.CreateOptions{
		VolumeName: strings.TrimSpace(p.str("name")),
		Filesystem: strings.TrimSpace(p.str("filesystem")),
		Size:       strings.TrimSpace(p.str("size")),
		Format:     format,
		Bootable:   bootable,
		DriverPath: driverFull,
		DriverType: strings.TrimSpace(p.str("driver_type")),
		Bless:      strings.TrimSpace(p.str("bless")),
		Backend:    backend,
		Overwrite:  p.boolean("overwrite") || p.boolean("force"),
	})
	d.opMu.Unlock()
	if cerr != nil {
		apiError(w, statusFor(cerr), cerr)
		return
	}

	srcRel := d.relPath(srcFull)
	outRel := d.relPath(outFull)
	if d.events != nil {
		d.events.add("info", "hfs-create", outRel, fmt.Sprintf("packed %s (%d file(s), %d folder(s), %d bytes, %s)",
			srcRel, res.Files, res.Folders, res.ImageSize, res.Format))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":                    true,
		"src":                   srcRel,
		"out":                   outRel,
		"output":                outRel,
		"volume_name":           res.VolumeName,
		"filesystem":            res.Filesystem,
		"format":                res.Format,
		"partitioned":           res.Partitioned,
		"bootable":              res.Bootable,
		"driver":                res.Driver,
		"driver_partition_type": res.DriverPartitionType,
		"driver_bytes":          res.DriverBytes,
		"blessed_folder":        res.BlessedFolder,
		"blessed_cnid":          res.BlessedCNID,
		"blessed_tbxi_cnid":     res.BlessedTBXICNID,
		"image_size":            res.ImageSize,
		"allocation_block_size": res.AllocationBlockSize,
		"allocation_blocks":     res.AllocationBlocks,
		"free_blocks":           res.FreeBlocks,
		"files":                 res.Files,
		"folders":               res.Folders,
		"data_bytes":            res.DataBytes,
		"resource_bytes":        res.ResourceBytes,
	})
}

// handleHFSBlueSCSI serves POST /api/hfs/bluescsi.
// Body: {"src": "<relpath>", "out_dir": "<optional relpath>", "id": 1, "kind": "hd|cd", "label": "<optional>", "name": "<optional>", "size": "auto|20M|40M|...", "strip_desktop": false, "backend": "auto|..."}
func (d *daemon) handleHFSBlueSCSI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed; use POST"))
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	srcReq := strings.TrimSpace(p.str("src"))
	if srcReq == "" {
		srcReq = strings.TrimSpace(p.str("path"))
	}
	if srcReq == "" {
		apiError(w, http.StatusBadRequest, errors.New("missing source folder or image path"))
		return
	}
	if hasDotDotSegment(srcReq) {
		apiError(w, http.StatusForbidden, errOutsideRoot)
		return
	}
	srcFull, err := d.resolve(srcReq)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	st, err := os.Stat(srcFull)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	if !st.IsDir() && !st.Mode().IsRegular() {
		apiError(w, http.StatusBadRequest, fmt.Errorf("%s is neither a directory nor a regular file", d.relPath(srcFull)))
		return
	}

	kind := strings.ToLower(strings.TrimSpace(p.str("kind")))
	if kind == "" {
		kind = hfs.BlueSCSIKindHD
	}
	if kind != hfs.BlueSCSIKindHD && kind != hfs.BlueSCSIKindCD {
		apiError(w, http.StatusBadRequest, fmt.Errorf("unknown kind %q (want hd or cd)", kind))
		return
	}

	var scsiID int
	idSet := false
	if hasKey(p, "id") && strings.TrimSpace(p.str("id")) != "" {
		idStr := strings.TrimSpace(p.str("id"))
		n, perr := strconv.Atoi(idStr)
		if perr != nil {
			apiError(w, http.StatusBadRequest, fmt.Errorf("invalid SCSI ID %q (must be integer 0..6)", idStr))
			return
		}
		if err := hfs.ValidateBlueSCSIID(n); err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
		scsiID = n
		idSet = true
	} else if kind == hfs.BlueSCSIKindCD {
		scsiID = 3
		idSet = true
	} else {
		scsiID = 1
		idSet = true
	}

	backend := strings.TrimSpace(p.str("backend"))
	switch backend {
	case "":
		backend = "auto"
	case "auto", "xattr", "appledouble", "dotunderscore", "plain":
	default:
		apiError(w, http.StatusBadRequest, fmt.Errorf("unknown backend %q (want auto, xattr, appledouble, dotunderscore, or plain)", backend))
		return
	}

	outDirReq := strings.TrimSpace(p.str("out_dir"))
	var outDirFull string
	if outDirReq != "" {
		if hasDotDotSegment(outDirReq) {
			apiError(w, http.StatusForbidden, errOutsideRoot)
			return
		}
		outDirFull, err = d.resolve(outDirReq)
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	} else {
		parent := filepath.Dir(filepath.Clean(srcFull))
		if !within(d.root, parent) {
			parent = d.root
		}
		outDirFull, err = d.resolve(d.relPath(parent))
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	}
	if !within(d.root, outDirFull) {
		apiError(w, http.StatusForbidden, errOutsideRoot)
		return
	}
	if ost, serr := os.Stat(outDirFull); serr == nil && !ost.IsDir() {
		apiError(w, http.StatusBadRequest, fmt.Errorf("out_dir %s exists and is not a directory", d.relPath(outDirFull)))
		return
	} else if serr != nil && !errors.Is(serr, fs.ErrNotExist) {
		apiError(w, statusFor(serr), serr)
		return
	}
	if st.IsDir() && (outDirFull == srcFull || within(srcFull, outDirFull)) {
		apiError(w, http.StatusBadRequest, errors.New("output directory cannot be inside the source folder"))
		return
	}

	label := strings.TrimSpace(p.str("label"))
	volName := strings.TrimSpace(p.str("name"))
	sizeSpec := strings.TrimSpace(p.str("size"))
	stripDesktop := p.boolean("strip_desktop")
	fsKind := strings.TrimSpace(p.str("filesystem"))
	bootable := p.boolean("bootable")
	bless := strings.TrimSpace(p.str("bless"))
	var driverFull string
	if driverReq := strings.TrimSpace(p.str("driver")); driverReq != "" {
		driverFull, err = d.resolve(driverReq)
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	}

	d.opMu.Lock()
	res, berr := hfs.PrepareBlueSCSI(srcFull, hfs.BlueSCSIOptions{
		OutDir:       outDirFull,
		Kind:         kind,
		SCSIID:       scsiID,
		SCSIIDSet:    idSet,
		Label:        label,
		VolumeName:   volName,
		Filesystem:   fsKind,
		Size:         sizeSpec,
		Bootable:     bootable,
		DriverPath:   driverFull,
		DriverType:   strings.TrimSpace(p.str("driver_type")),
		Bless:        bless,
		StripDesktop: stripDesktop,
		Backend:      backend,
		Overwrite:    p.boolean("overwrite") || p.boolean("force"),
	})
	d.opMu.Unlock()
	if berr != nil {
		status := http.StatusBadRequest
		if errors.Is(berr, fork.ErrExists) {
			status = http.StatusConflict
		}
		apiError(w, status, d.hfsRelErr(srcFull, berr))
		return
	}
	if !within(d.root, res.Output) {
		_ = os.Remove(res.Output)
		apiError(w, http.StatusForbidden, errOutsideRoot)
		return
	}

	srcRel := d.relPath(srcFull)
	outRel := d.relPath(res.Output)
	if d.events != nil {
		d.events.add("info", "hfs-bluescsi", outRel, fmt.Sprintf("prepared %s from %s (%s, ID %d, %d bytes)",
			res.Filename, srcRel, res.Kind, res.SCSIID, res.ImageSize))
	}

	resp := map[string]any{
		"ok":               true,
		"src":              srcRel,
		"out":              outRel,
		"output":           outRel,
		"filename":         res.Filename,
		"kind":             res.Kind,
		"scsi_id":          res.SCSIID,
		"sector_size":      res.SectorSize,
		"label":            res.Label,
		"source_type":      res.SourceType,
		"source_container": res.SourceContainer,
		"image_size":       res.ImageSize,
	}
	if res.Kind == hfs.BlueSCSIKindHD {
		resp["volume_name"] = res.VolumeName
		resp["filesystem"] = res.Filesystem
		resp["partitioned"] = res.Partitioned
		resp["bootable"] = res.Bootable
		if res.Driver != "" {
			resp["driver"] = res.Driver
		}
		if res.BlessedFolder != "" {
			resp["blessed_folder"] = res.BlessedFolder
			resp["blessed_cnid"] = res.BlessedCNID
		}
		resp["allocation_block_size"] = res.AllocationBlockSize
		resp["allocation_blocks"] = res.AllocationBlocks
		resp["free_blocks"] = res.FreeBlocks
		resp["files"] = res.Files
		resp["folders"] = res.Folders
		resp["data_bytes"] = res.DataBytes
		resp["resource_bytes"] = res.ResourceBytes
		resp["strip_desktop"] = res.StripDesktop
	}
	writeAPIJSON(w, http.StatusOK, resp)
}

func hfsEditStatus(err error) int {
	if errors.Is(err, fork.ErrExists) {
		return http.StatusConflict
	}
	if errors.Is(err, fs.ErrNotExist) {
		return http.StatusNotFound
	}
	if errors.Is(err, fs.ErrPermission) {
		return http.StatusForbidden
	}
	return http.StatusBadRequest
}

// handleHFSAdd serves POST /api/hfs/add.
// Body: {"path": "<image>", "src": "<share-file>", "dst": "<optional hfs-path>", "backend": "...", "overwrite": false, "parents": false}
func (d *daemon) handleHFSAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed; use POST"))
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	imgFull, ok := d.resolveHFSImage(w, p.str("path"))
	if !ok {
		return
	}
	srcReq := strings.TrimSpace(p.str("src"))
	if srcReq == "" {
		apiError(w, http.StatusBadRequest, errors.New("missing src file path"))
		return
	}
	srcFull, err := d.resolve(srcReq)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	dst := strings.TrimSpace(p.str("dst"))
	backend := strings.TrimSpace(p.str("backend"))
	if backend == "" {
		backend = d.cfg.Backend
		if backend == "" {
			backend = "auto"
		}
	}
	d.opMu.Lock()
	res, err := hfs.AddFile(imgFull, srcFull, dst, hfs.EditOptions{
		Backend:   backend,
		Overwrite: p.boolean("overwrite") || p.boolean("force"),
		Parents:   p.boolean("parents"),
	})
	d.opMu.Unlock()
	if err != nil {
		apiError(w, hfsEditStatus(err), d.hfsRelErr(imgFull, err))
		return
	}
	rel := d.relPath(imgFull)
	res.Image = rel
	if d.events != nil {
		d.events.add("info", "hfs-edit", rel, fmt.Sprintf("%s %s (%d data, %d rsrc)", res.Action, res.Path, res.DataForkSize, res.ResourceForkSize))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok": true, "image": rel, "action": res.Action, "entry": res.Path,
		"volume_name": res.VolumeName, "container": res.Container,
		"files": res.Files, "folders": res.Folders, "free_blocks": res.FreeBlocks,
		"data_fork_size": res.DataForkSize, "resource_fork_size": res.ResourceForkSize,
		"type": code(res.Type), "creator": code(res.Creator),
	})
}

// handleHFSReplace serves POST /api/hfs/replace.
// Body: {"path": "<image>", "src": "<share-file>", "dst": "<hfs-path>", "backend": "..."}
func (d *daemon) handleHFSReplace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed; use POST"))
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	imgFull, ok := d.resolveHFSImage(w, p.str("path"))
	if !ok {
		return
	}
	srcReq := strings.TrimSpace(p.str("src"))
	if srcReq == "" {
		apiError(w, http.StatusBadRequest, errors.New("missing src file path"))
		return
	}
	srcFull, err := d.resolve(srcReq)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	dst := strings.TrimSpace(p.str("dst"))
	if dst == "" {
		dst = strings.TrimSpace(p.str("entry"))
	}
	backend := strings.TrimSpace(p.str("backend"))
	if backend == "" {
		backend = d.cfg.Backend
		if backend == "" {
			backend = "auto"
		}
	}
	d.opMu.Lock()
	res, err := hfs.ReplaceFile(imgFull, srcFull, dst, hfs.EditOptions{Backend: backend})
	d.opMu.Unlock()
	if err != nil {
		apiError(w, hfsEditStatus(err), d.hfsRelErr(imgFull, err))
		return
	}
	rel := d.relPath(imgFull)
	res.Image = rel
	if d.events != nil {
		d.events.add("info", "hfs-edit", rel, fmt.Sprintf("replaced %s (%d data, %d rsrc)", res.Path, res.DataForkSize, res.ResourceForkSize))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok": true, "image": rel, "action": res.Action, "entry": res.Path,
		"volume_name": res.VolumeName, "container": res.Container,
		"files": res.Files, "folders": res.Folders, "free_blocks": res.FreeBlocks,
		"data_fork_size": res.DataForkSize, "resource_fork_size": res.ResourceForkSize,
		"type": code(res.Type), "creator": code(res.Creator),
	})
}

// handleHFSRemove serves POST /api/hfs/rm.
// Body: {"path": "<image>", "entry": "<hfs-path>", "recursive": false}
func (d *daemon) handleHFSRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed; use POST"))
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	imgFull, ok := d.resolveHFSImage(w, p.str("path"))
	if !ok {
		return
	}
	entry := strings.TrimSpace(p.str("entry"))
	if entry == "" {
		apiError(w, http.StatusBadRequest, errors.New("missing entry path"))
		return
	}
	d.opMu.Lock()
	res, err := hfs.Remove(imgFull, entry, hfs.EditOptions{
		Recursive: p.boolean("recursive"),
	})
	d.opMu.Unlock()
	if err != nil {
		apiError(w, hfsEditStatus(err), d.hfsRelErr(imgFull, err))
		return
	}
	rel := d.relPath(imgFull)
	if d.events != nil {
		d.events.add("info", "hfs-edit", rel, fmt.Sprintf("removed %s (%d item(s))", res.Path, res.Removed))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok": true, "image": rel, "action": res.Action, "entry": res.Path,
		"removed": res.Removed, "volume_name": res.VolumeName, "container": res.Container,
		"files": res.Files, "folders": res.Folders, "free_blocks": res.FreeBlocks,
	})
}

// handleHFSMkdir serves POST /api/hfs/mkdir.
// Body: {"path": "<image>", "entry": "<hfs-path>", "parents": false}
func (d *daemon) handleHFSMkdir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed; use POST"))
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	imgFull, ok := d.resolveHFSImage(w, p.str("path"))
	if !ok {
		return
	}
	entry := strings.TrimSpace(p.str("entry"))
	if entry == "" {
		apiError(w, http.StatusBadRequest, errors.New("missing entry path"))
		return
	}
	d.opMu.Lock()
	res, err := hfs.Mkdir(imgFull, entry, hfs.EditOptions{
		Parents: p.boolean("parents"),
	})
	d.opMu.Unlock()
	if err != nil {
		apiError(w, hfsEditStatus(err), d.hfsRelErr(imgFull, err))
		return
	}
	rel := d.relPath(imgFull)
	if d.events != nil {
		d.events.add("info", "hfs-edit", rel, fmt.Sprintf("mkdir %s", res.Path))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok": true, "image": rel, "action": res.Action, "entry": res.Path,
		"volume_name": res.VolumeName, "container": res.Container,
		"files": res.Files, "folders": res.Folders, "free_blocks": res.FreeBlocks,
	})
}
