package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func (d *daemon) maxUploadBytes() int64 {
	if d.cfg.maxUploadBytes > 0 {
		return d.cfg.maxUploadBytes
	}
	mb := d.cfg.MaxUploadMB
	if mb <= 0 {
		mb = 512
	}
	return int64(mb) << 20
}

func sanitizeUploadFilename(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("filename is required")
	}
	if name == "." || name == ".." {
		return "", fmt.Errorf("invalid filename %q", name)
	}
	if strings.ContainsAny(name, "/\\") || strings.IndexByte(name, 0) >= 0 {
		return "", fmt.Errorf("filename must not contain path separators or NUL: %q", name)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("filename contains control characters: %q", name)
		}
	}
	if filepath.Base(name) != name {
		return "", fmt.Errorf("invalid filename %q", name)
	}
	return name, nil
}

func hasDotDotSegment(p string) bool {
	p = strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func (d *daemon) resolveUploadDir(dir string) (string, error) {
	if hasDotDotSegment(dir) {
		return "", errOutsideRoot
	}
	full, err := d.resolve(dir)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", d.relPath(full))
	}
	return full, nil
}

func isMaxBytesErr(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

func (d *daemon) handleUpload(w http.ResponseWriter, r *http.Request) {
	limit := d.maxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, limit)

	q := r.URL.Query()
	dir := q.Get("dir")
	unpackParam := q.Get("unpack")
	forceParam := q.Get("force")
	overwriteParam := q.Get("overwrite")
	backendParam := q.Get("backend")

	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))

	var (
		filename string
		tmpPath  string
		written  int64
	)
	cleanupTmp := func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
			tmpPath = ""
		}
	}
	defer cleanupTmp()

	writeStreamToTemp := func(dirHint string, src io.Reader) (string, int64, int, error) {
		tmpDir := d.root
		if dirHint != "" {
			if resolved, err := d.resolveUploadDir(dirHint); err == nil {
				tmpDir = resolved
			}
		}
		tmp, err := os.CreateTemp(tmpDir, ".resfork-upload-*.tmp")
		if err != nil {
			return "", 0, http.StatusInternalServerError, err
		}
		tp := tmp.Name()
		n, err := io.Copy(tmp, src)
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tp)
			if isMaxBytesErr(err) {
				return "", 0, http.StatusRequestEntityTooLarge, fmt.Errorf("upload exceeds maximum size of %d bytes", limit)
			}
			return "", 0, http.StatusBadRequest, err
		}
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tp)
			return "", 0, http.StatusInternalServerError, err
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tp)
			return "", 0, http.StatusInternalServerError, err
		}
		_ = os.Chmod(tp, 0644)
		return tp, n, http.StatusOK, nil
	}

	if mediaType == "multipart/form-data" {
		mr, err := r.MultipartReader()
		if err != nil {
			apiError(w, http.StatusBadRequest, fmt.Errorf("bad multipart request: %w", err))
			return
		}
		gotFile := false
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				if isMaxBytesErr(err) {
					apiError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("upload exceeds maximum size of %d bytes", limit))
					return
				}
				apiError(w, http.StatusBadRequest, fmt.Errorf("reading multipart: %w", err))
				return
			}
			field := part.FormName()
			switch field {
			case "dir", "unpack", "force", "overwrite", "backend", "filename":
				b, rerr := io.ReadAll(io.LimitReader(part, 4096))
				_ = part.Close()
				if rerr != nil {
					if isMaxBytesErr(rerr) {
						apiError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("upload exceeds maximum size of %d bytes", limit))
						return
					}
					apiError(w, http.StatusBadRequest, rerr)
					return
				}
				val := strings.TrimSpace(string(b))
				switch field {
				case "dir":
					dir = val
				case "unpack":
					unpackParam = val
				case "force":
					forceParam = val
				case "overwrite":
					overwriteParam = val
				case "backend":
					backendParam = val
				case "filename":
					filename = val
				}
			case "file":
				if gotFile {
					_ = part.Close()
					apiError(w, http.StatusBadRequest, errors.New("multiple file parts are not supported"))
					return
				}
				if filename == "" {
					filename = part.FileName()
				}
				var serr error
				filename, serr = sanitizeUploadFilename(filename)
				if serr != nil {
					_ = part.Close()
					apiError(w, http.StatusBadRequest, serr)
					return
				}
				tp, n, status, werr := writeStreamToTemp(dir, part)
				_ = part.Close()
				if werr != nil {
					apiError(w, status, werr)
					return
				}
				tmpPath, written, gotFile = tp, n, true
			default:
				_, _ = io.Copy(io.Discard, part)
				_ = part.Close()
			}
		}
		if !gotFile {
			apiError(w, http.StatusBadRequest, errors.New("missing multipart \"file\" field"))
			return
		}
	} else {
		// Raw binary upload (Content-Type: application/octet-stream or X-Filename header).
		rawName := r.Header.Get("X-Filename")
		if rawName == "" {
			rawName = q.Get("filename")
		}
		if mediaType != "" && mediaType != "application/octet-stream" && rawName == "" {
			apiError(w, http.StatusUnsupportedMediaType, fmt.Errorf("unsupported Content-Type %q (use multipart/form-data or application/octet-stream with X-Filename)", mediaType))
			return
		}
		var err error
		filename, err = sanitizeUploadFilename(rawName)
		if err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
		// Validate target directory before reading body in raw mode.
		destDir, err := d.resolveUploadDir(dir)
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
		tp, n, status, werr := writeStreamToTemp(d.relPath(destDir), r.Body)
		if werr != nil {
			apiError(w, status, werr)
			return
		}
		tmpPath, written = tp, n
	}

	destDir, err := d.resolveUploadDir(dir)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	destPath, err := d.resolve(filepath.Join(destDir, filename))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	if st, serr := os.Lstat(destPath); serr == nil {
		if st.IsDir() {
			apiError(w, http.StatusBadRequest, fmt.Errorf("%s is a directory", d.relPath(destPath)))
			return
		}
		if st.Mode()&os.ModeSymlink != 0 {
			apiError(w, http.StatusForbidden, errors.New("refusing to overwrite symlink"))
			return
		}
	} else if !errors.Is(serr, fs.ErrNotExist) {
		apiError(w, http.StatusInternalServerError, serr)
		return
	}

	replace, _ := parseBool(overwriteParam)
	if f, _ := parseBool(forceParam); f {
		replace = true
	}
	if err := moveOutputFile(tmpPath, destPath, replace); err != nil {
		if errors.Is(err, fork.ErrExists) {
			apiError(w, http.StatusConflict, fmt.Errorf("%s already exists; nothing was written (upload again with overwrite=true, or force=true, to replace it)", d.relPath(destPath)))
			return
		}
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	tmpPath = "" // moved cleanly

	rel := d.relPath(destPath)
	d.events.add("info", "upload", rel, fmt.Sprintf("uploaded %d bytes", written))

	resp := map[string]any{
		"ok":       true,
		"uploaded": rel,
		"name":     filename,
		"size":     written,
	}

	if doUnpack, _ := parseBool(unpackParam); doUnpack {
		force, _ := parseBool(forceParam)
		backend := backendParam
		if backend == "" {
			backend = d.cfg.Backend
		}
		d.opMu.Lock()
		ures, uerr := unpackOne(destPath, "", backend, sidecarStyleFor(backend), false, force, io.Discard, true)
		d.opMu.Unlock()
		if uerr != nil {
			writeAPIJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"ok":       false,
				"uploaded": rel,
				"name":     filename,
				"size":     written,
				"error":    "unpack failed: " + uerr.Error(),
			})
			return
		}
		ures.Path = d.relPath(destPath)
		ures.Output = d.relPath(ures.Output)
		d.events.add("info", "unpack", ures.Path, "-> "+ures.Output+" ["+ures.Backend+"]")
		resp["unpack"] = ures
	}

	writeAPIJSON(w, http.StatusOK, resp)
}

// moveOutputFile places a finished temporary file at destPath. Without
// overwrite an existing file is never replaced: the temporary file is hard
// linked into place, which fails if destPath already exists. With overwrite
// the destination is replaced by a rename, so a failed write leaves the
// original. The temporary file is removed on success.
func moveOutputFile(tmpPath, destPath string, overwrite bool) error {
	if filepath.Dir(tmpPath) == filepath.Dir(destPath) || sameDevice(tmpPath, filepath.Dir(destPath)) {
		if err := fork.CommitTemp(tmpPath, destPath, overwrite); err != nil {
			return err
		}
		_ = os.Remove(tmpPath)
		return nil
	}
	// Different filesystems: copy into a temp file beside the destination.
	src, err := os.Open(tmpPath)
	if err != nil {
		return err
	}
	defer src.Close()
	destTmp, err := os.CreateTemp(filepath.Dir(destPath), ".resfork-upload-*.tmp")
	if err != nil {
		return err
	}
	destTmpPath := destTmp.Name()
	defer os.Remove(destTmpPath)
	if _, err := io.Copy(destTmp, src); err != nil {
		destTmp.Close()
		return err
	}
	if err := destTmp.Sync(); err != nil {
		destTmp.Close()
		return err
	}
	if err := destTmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(destTmpPath, 0o644)
	if err := fork.CommitTemp(destTmpPath, destPath, overwrite); err != nil {
		return err
	}
	_ = os.Remove(tmpPath)
	return nil
}

func sameDevice(path, dir string) bool {
	var a, b syscall.Stat_t
	if err := syscall.Stat(path, &a); err != nil {
		return false
	}
	if err := syscall.Stat(dir, &b); err != nil {
		return false
	}
	return a.Dev == b.Dev
}
