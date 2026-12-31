package archive

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// extractZip extracts a ZIP archive into root in pure Go. Mac ZIP files made
// by macOS Archive Utility (and similar tools) keep resource forks and Finder
// info in AppleDouble entries named "__MACOSX/<dir>/._<name>". Those are
// written next to their data file as "._<name>" so the shared importer pairs
// them like the sidecars unar writes with "-forks hidden".
func extractZip(archive, root string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("cannot read ZIP archive: %w", err)
	}
	defer zr.Close()

	var total int64
	for _, f := range zr.File {
		name := f.Name
		isDir := strings.HasSuffix(name, "/") || f.FileInfo().IsDir()
		name = strings.TrimSuffix(name, "/")
		if name == "" || name == "." {
			continue
		}
		if f.Flags&0x1 != 0 {
			return fmt.Errorf("ZIP entry %q is encrypted; encrypted ZIPs are not supported", name)
		}
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to import symlink %q from archive", name)
		}
		if !isDir && !mode.IsRegular() {
			return fmt.Errorf("refusing to import special file %q from archive", name)
		}

		target, skip, err := macZipTarget(name)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		dst, err := safeJoin(root, target)
		if err != nil {
			return err
		}
		if isDir {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			_ = os.Chtimes(dst, f.Modified, f.Modified)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("ZIP entry %q: %w", name, err)
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			rc.Close()
			if os.IsExist(err) {
				return fmt.Errorf("ZIP archive contains %q more than once", name)
			}
			return err
		}
		remaining := maxExtractBytes - total
		n, cerr := io.Copy(out, io.LimitReader(rc, remaining+1))
		rc.Close()
		if err := out.Close(); err != nil && cerr == nil {
			cerr = err
		}
		if cerr != nil {
			return fmt.Errorf("ZIP entry %q: %w", name, cerr)
		}
		total += n
		if total > maxExtractBytes {
			return errors.New("archive contents exceed size limit")
		}
		if !f.Modified.IsZero() {
			_ = os.Chtimes(dst, f.Modified, f.Modified)
		}
	}
	return nil
}

// macZipTarget maps a ZIP entry path to its place in the extraction tree.
// Entries under __MACOSX are AppleDouble metadata: "__MACOSX/a/._b" becomes
// "a/._b". Other files inside __MACOSX (such as ".DS_Store") are skipped.
func macZipTarget(name string) (target string, skip bool, err error) {
	clean := path.Clean(name)
	if clean == "__MACOSX" {
		return "", true, nil
	}
	if !strings.HasPrefix(clean, "__MACOSX/") {
		return name, false, nil
	}
	rest := strings.TrimPrefix(clean, "__MACOSX/")
	base := path.Base(rest)
	if !strings.HasPrefix(base, "._") || len(base) <= 2 {
		return "", true, nil
	}
	return rest, false, nil
}
