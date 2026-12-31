package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/archive"
	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/hfs"
)

// bundleInfo describes one folder packed into a single file.
type bundleInfo struct {
	Source        string `json:"source"`
	Format        string `json:"format"`
	Files         int    `json:"files"`
	Folders       int    `json:"folders"`
	DataBytes     int64  `json:"data_bytes"`
	ResourceBytes int64  `json:"resource_bytes"`
	VolumeName    string `json:"volume_name,omitempty"`
}

// bundleFolder packs folder into one file that keeps resource forks and
// Finder info. format is "zip" (Mac ZIP with __MACOSX AppleDouble entries)
// or "hfs" (Classic HFS disk image, raw or Disk Copy 4.2).
func bundleFolder(folder, format, imageFormat, volName, size string) ([]byte, bundleInfo, error) {
	st, err := os.Stat(folder)
	if err != nil {
		return nil, bundleInfo{}, err
	}
	if !st.IsDir() {
		return nil, bundleInfo{}, fmt.Errorf("%s is not a folder", folder)
	}
	switch format {
	case "zip":
		var buf bytes.Buffer
		r, err := archive.WriteMacZip(&buf, folder)
		if err != nil {
			return nil, bundleInfo{}, err
		}
		return buf.Bytes(), bundleInfo{Source: folder, Format: "zip", Files: r.Files, Folders: r.Folders,
			DataBytes: r.DataBytes, ResourceBytes: r.ResourceBytes}, nil
	case "hfs":
		tmp, err := os.MkdirTemp("", "resfork-bundle-*")
		if err != nil {
			return nil, bundleInfo{}, err
		}
		defer os.RemoveAll(tmp)
		ext := ".dsk"
		if imageFormat == hfs.FormatDC42 {
			ext = ".dc42"
		}
		out := filepath.Join(tmp, "image"+ext)
		r, err := hfs.Create(folder, out, hfs.CreateOptions{VolumeName: volName, Size: size, Format: imageFormat})
		if err != nil {
			return nil, bundleInfo{}, err
		}
		data, err := os.ReadFile(out)
		if err != nil {
			return nil, bundleInfo{}, err
		}
		f := "hfs"
		if imageFormat == hfs.FormatDC42 {
			f = "dc42"
		}
		return data, bundleInfo{Source: folder, Format: f, Files: r.Files, Folders: r.Folders,
			DataBytes: r.DataBytes, ResourceBytes: r.ResourceBytes, VolumeName: r.VolumeName}, nil
	}
	return nil, bundleInfo{}, fmt.Errorf("unknown format %q (want zip or hfs)", format)
}

func bundleExt(format, imageFormat string) string {
	if format == "hfs" {
		if imageFormat == hfs.FormatDC42 {
			return ".dc42"
		}
		return ".dsk"
	}
	return ".zip"
}

func folderBaseName(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	b := filepath.Base(abs)
	if b == "." || b == string(filepath.Separator) || b == "" {
		return "share"
	}
	return b
}

func writeNewFile(path string, data []byte, force bool) error {
	if !force {
		if err := fork.CheckNewOutput(path); err != nil {
			return fmt.Errorf("%s already exists (use --force)", path)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fork.WriteOutput(path, data, 0o644, force)
}

func cmdBundle(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("bundle", stderr)
	format := fs.String("format", "zip", "output format: zip (Mac ZIP with __MACOSX AppleDouble entries) or hfs (Classic HFS disk image)")
	imageFormat := fs.String("image-format", "raw", "HFS image container: raw (.dsk) or dc42 (Disk Copy 4.2)")
	out := fs.String("out", "", "output file (default: <folder>.zip or <folder>.dsk next to the folder; - for stdout)")
	name := fs.String("name", "", "HFS volume name (default: folder name)")
	size := fs.String("size", "auto", "HFS image size: auto, 800K, 1440K, 20M, ...")
	force := fs.Bool("force", false, "overwrite an existing output file")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) != 1 {
		return errors.New("bundle needs exactly one folder")
	}
	f := strings.ToLower(*format)
	if f != "zip" && f != "hfs" {
		return fmt.Errorf("unknown --format %q (want zip or hfs)", *format)
	}
	img := strings.ToLower(*imageFormat)
	if img != hfs.FormatRaw && img != hfs.FormatDC42 {
		return fmt.Errorf("unknown --image-format %q (want raw or dc42)", *imageFormat)
	}
	folder := filepath.Clean(paths[0])
	data, info, err := bundleFolder(folder, f, img, *name, *size)
	if err != nil {
		return err
	}
	dst := *out
	if dst == "" {
		dst = strings.TrimRight(folder, string(filepath.Separator)) + bundleExt(f, img)
		if folder == "." {
			dst = folderBaseName(folder) + bundleExt(f, img)
		}
	}
	if dst == "-" {
		_, err := stdout.Write(data)
		return err
	}
	if err := writeNewFile(dst, data, *force); err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, map[string]any{"ok": true, "output": dst, "size": len(data), "bundle": info})
	}
	fmt.Fprintf(stdout, "bundled %s -> %s (%s, %d bytes, %d file(s), %d folder(s), resource forks %d bytes)\n",
		folder, dst, info.Format, len(data), info.Files, info.Folders, info.ResourceBytes)
	return nil
}

// repackResult describes an archive converted to a format older Macs open.
type repackResult struct {
	Archive  string     `json:"archive"`
	Input    string     `json:"input_format"`
	Output   string     `json:"output"`
	Format   string     `json:"format"`
	Size     int        `json:"size"`
	Unpacked int        `json:"unpacked_files"`
	Bundle   bundleInfo `json:"bundle"`
}

func cmdRepack(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("repack", stderr)
	format := fs.String("format", "hfs", "output format: hfs (Classic HFS disk image) or zip (Mac ZIP with __MACOSX AppleDouble entries)")
	imageFormat := fs.String("image-format", "raw", "HFS image container: raw (.dsk) or dc42 (Disk Copy 4.2)")
	out := fs.String("out", "", "output file (default: archive name with .dsk or .zip; - for stdout)")
	name := fs.String("name", "", "HFS volume name (default: archive name)")
	size := fs.String("size", "auto", "HFS image size: auto, 800K, 1440K, 20M, ...")
	unarPath := fs.String("unar", "", "path to the unar tool (default: unar in PATH)")
	force := fs.Bool("force", false, "overwrite an existing output file")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) != 1 {
		return errors.New("repack needs exactly one archive")
	}
	f := strings.ToLower(*format)
	if f != "zip" && f != "hfs" {
		return fmt.Errorf("unknown --format %q (want hfs or zip)", *format)
	}
	img := strings.ToLower(*imageFormat)
	if img != hfs.FormatRaw && img != hfs.FormatDC42 {
		return fmt.Errorf("unknown --image-format %q (want raw or dc42)", *imageFormat)
	}
	src := paths[0]
	inFormat, ok := archive.Detect(src)
	if !ok {
		return fmt.Errorf("%s: not a StuffIt, Compact Pro, DiskDoubler, PackIt, or ZIP archive", src)
	}
	data, res, err := repackArchive(src, inFormat, f, img, *name, *size, *unarPath)
	if err != nil {
		return err
	}
	dst := *out
	if dst == "" {
		dst = stripArchiveExt(src) + bundleExt(f, img)
	}
	if dst == "-" {
		_, err := stdout.Write(data)
		return err
	}
	if err := writeNewFile(dst, data, *force); err != nil {
		return err
	}
	res.Output = dst
	res.Size = len(data)
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "repacked %s (%s) -> %s (%s, %d bytes, %d file(s), %d folder(s))\n",
		src, inFormat, dst, res.Format, len(data), res.Bundle.Files, res.Bundle.Folders)
	return nil
}

func stripArchiveExt(p string) string {
	ext := filepath.Ext(p)
	switch strings.ToLower(ext) {
	case ".sit", ".sitx", ".sea", ".cpt", ".dd", ".pit", ".zip":
		return strings.TrimSuffix(p, ext)
	}
	return p
}

// repackArchive unpacks src into a temporary folder (keeping forks in
// AppleDouble sidecars) and packs that folder as a Mac ZIP or HFS image.
func repackArchive(src, inFormat, format, imageFormat, volName, size, unar string) ([]byte, repackResult, error) {
	res := repackResult{Archive: src, Input: inFormat}
	tmp, err := os.MkdirTemp("", "resfork-repack-*")
	if err != nil {
		return nil, res, err
	}
	defer os.RemoveAll(tmp)
	stage := filepath.Join(tmp, "stage")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return nil, res, err
	}
	ur, err := archive.Unpack(src, archive.Options{
		OutDir: stage, Backend: "appledouble", SidecarStyle: fork.StyleDotUnderscore, Unar: unar,
	})
	if err != nil {
		return nil, res, err
	}
	res.Unpacked = ur.Files

	// If the archive holds a single top-level folder, pack that folder so
	// the image or ZIP is not wrapped in an extra directory.
	root := stage
	vol := volName
	if entries, err := os.ReadDir(stage); err == nil {
		var visible []os.DirEntry
		for _, e := range entries {
			if !fork.IsSidecarName(e.Name()) {
				visible = append(visible, e)
			}
		}
		if len(visible) == 1 && visible[0].IsDir() {
			root = filepath.Join(stage, visible[0].Name())
			if vol == "" {
				vol = visible[0].Name()
			}
		}
	}
	if vol == "" {
		vol = filepath.Base(stripArchiveExt(src))
	}

	var data []byte
	var info bundleInfo
	if format == "zip" && root == stage {
		// Keep the extracted items at the top of the ZIP, named after the archive.
		named := filepath.Join(tmp, safeVolumeDir(vol))
		if err := os.Rename(stage, named); err != nil {
			return nil, res, err
		}
		root = named
	}
	if format == "hfs" {
		data, info, err = bundleFolder(root, "hfs", imageFormat, vol, size)
	} else {
		data, info, err = bundleFolder(root, "zip", imageFormat, vol, size)
	}
	if err != nil {
		return nil, res, err
	}
	res.Bundle = info
	res.Format = info.Format
	return data, res, nil
}

func safeVolumeDir(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == 0 || r == '\\' {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "archive"
	}
	return name
}

// sendDownload streams data as a file download.
func sendDownload(w http.ResponseWriter, name string, data []byte) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+urlEscape(name))
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

// handleBundle serves GET /api/bundle?path=<folder>&format=zip|hfs[&image_format=raw|dc42][&name=][&size=].
// It downloads a folder as one file that keeps resource forks and Finder info.
// Nothing on the server is changed, so it also works in read-only mode.
func (d *daemon) handleBundle(w http.ResponseWriter, r *http.Request) {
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
	format := strings.ToLower(strings.TrimSpace(p.str("format")))
	if format == "" {
		format = "zip"
	}
	img := strings.ToLower(strings.TrimSpace(p.str("image_format")))
	if img == "" {
		img = hfs.FormatRaw
	}
	if img != hfs.FormatRaw && img != hfs.FormatDC42 {
		apiError(w, 400, fmt.Errorf("unknown image_format %q (want raw or dc42)", img))
		return
	}
	if !isDir(full) {
		apiError(w, 400, errors.New("bundle needs a folder"))
		return
	}
	d.opMu.Lock()
	data, _, err := bundleFolder(full, format, img, strings.TrimSpace(p.str("name")), strings.TrimSpace(p.str("size")))
	d.opMu.Unlock()
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	sendDownload(w, folderBaseName(full)+bundleExt(format, img), data)
}

// handleRepack serves GET /api/repack?path=<archive>&format=hfs|zip[&image_format=raw|dc42][&name=][&size=].
// It unpacks an archive and downloads its contents as an HFS image or Mac ZIP.
func (d *daemon) handleRepack(w http.ResponseWriter, r *http.Request) {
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
	format := strings.ToLower(strings.TrimSpace(p.str("format")))
	if format == "" {
		format = "hfs"
	}
	if format != "hfs" && format != "zip" {
		apiError(w, 400, fmt.Errorf("unknown format %q (want hfs or zip)", format))
		return
	}
	img := strings.ToLower(strings.TrimSpace(p.str("image_format")))
	if img == "" {
		img = hfs.FormatRaw
	}
	if img != hfs.FormatRaw && img != hfs.FormatDC42 {
		apiError(w, 400, fmt.Errorf("unknown image_format %q (want raw or dc42)", img))
		return
	}
	inFormat, ok := archive.Detect(full)
	if !ok {
		apiError(w, 400, fmt.Errorf("%s: not a StuffIt, Compact Pro, DiskDoubler, PackIt, or ZIP archive", d.relPath(full)))
		return
	}
	d.opMu.Lock()
	data, _, err := repackArchive(full, inFormat, format, img, strings.TrimSpace(p.str("name")), strings.TrimSpace(p.str("size")), archiveUnarDefault)
	d.opMu.Unlock()
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	sendDownload(w, filepath.Base(stripArchiveExt(full))+bundleExt(format, img), data)
}
