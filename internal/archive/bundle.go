package archive

import (
	"archive/zip"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// BundleResult summarizes a folder packed into one downloadable file.
type BundleResult struct {
	Source        string `json:"source"`
	Format        string `json:"format"`
	Files         int    `json:"files"`
	Folders       int    `json:"folders"`
	AppleDouble   int    `json:"appledouble_entries"`
	DataBytes     int64  `json:"data_bytes"`
	ResourceBytes int64  `json:"resource_bytes"`
}

// WriteMacZip writes the folder srcDir to w as a ZIP archive that keeps
// resource forks and Finder info the way macOS Archive Utility does: each
// file's data fork is stored under "<folder>/...", and its AppleDouble
// metadata (Finder info, resource fork, dates, comment) is stored as
// "__MACOSX/<folder>/.../._<name>". The folder itself is the top-level
// directory in the ZIP. Sidecar files ("._*", ".AppleDouble") and
// ".DS_Store" are treated as metadata, not as files. Symbolic links and
// special files are skipped.
func WriteMacZip(w io.Writer, srcDir string) (*BundleResult, error) {
	st, err := os.Stat(srcDir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", srcDir)
	}
	top := filepath.Base(filepath.Clean(srcDir))
	if top == "." || top == string(filepath.Separator) || top == "" {
		top = "share"
	}
	res := &BundleResult{Source: srcDir, Format: FormatZip}
	zw := zip.NewWriter(w)

	add := func(name string, dir bool, data []byte, mod time.Time) error {
		h := &zip.FileHeader{Method: zip.Deflate, Modified: mod}
		if dir {
			h.Name = name + "/"
			h.Method = zip.Store
			h.SetMode(fs.ModeDir | 0o755)
		} else {
			h.Name = name
			h.SetMode(0o644)
		}
		if !utf8.ValidString(name) {
			h.NonUTF8 = true
		}
		fw, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if dir {
			return nil
		}
		_, err = fw.Write(data)
		return err
	}
	macName := func(rel string) string {
		if rel == "" {
			return top
		}
		return top + "/" + rel
	}
	addMeta := func(rel string, m fork.Meta, mod time.Time) error {
		ad := appleDoubleFor(m)
		if ad == nil {
			return nil
		}
		full := macName(rel)
		dir, base := pathSplit(full)
		meta := "__MACOSX/._" + base
		if dir != "" {
			meta = "__MACOSX/" + dir + "/._" + base
		}
		res.AppleDouble++
		return add(meta, false, ad, mod)
	}

	if err := add(top, true, nil, st.ModTime()); err != nil {
		return nil, err
	}
	if m, err := loadMeta(srcDir); err == nil {
		if err := addMeta("", m, st.ModTime()); err != nil {
			return nil, err
		}
	}

	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, de := range entries {
			name := de.Name()
			if fork.IsSidecarName(name) || name == ".DS_Store" {
				continue
			}
			full := filepath.Join(dir, name)
			info, err := os.Lstat(full)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
				continue
			}
			childRel := name
			if rel != "" {
				childRel = rel + "/" + name
			}
			m, _ := loadMeta(full)
			if info.IsDir() {
				res.Folders++
				if err := add(macName(childRel), true, nil, info.ModTime()); err != nil {
					return err
				}
				if err := addMeta(childRel, m, info.ModTime()); err != nil {
					return err
				}
				if err := walk(full, childRel); err != nil {
					return err
				}
				continue
			}
			data, err := fork.ReadFileLimited(full, fork.MaxDataFork)
			if err != nil {
				return err
			}
			res.Files++
			res.DataBytes += int64(len(data))
			res.ResourceBytes += int64(len(m.ResourceFork))
			if err := add(macName(childRel), false, data, info.ModTime()); err != nil {
				return err
			}
			if err := addMeta(childRel, m, info.ModTime()); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(srcDir, ""); err != nil {
		zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return res, nil
}

func pathSplit(p string) (dir, base string) {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i], p[i+1:]
	}
	return "", p
}

func loadMeta(p string) (fork.Meta, error) {
	obj, err := fork.Load(p)
	if err != nil {
		return fork.Meta{}, err
	}
	return obj.Meta, nil
}

// appleDoubleFor builds the AppleDouble sidecar stored in a Mac ZIP, or nil
// when the item has no Mac metadata worth keeping.
func appleDoubleFor(m fork.Meta) []byte {
	if !m.HasFinder && !m.HasResource && !m.HasDates && m.Comment == "" {
		return nil
	}
	var fi fork.FinderInfo
	if m.HasFinder {
		fi = m.FinderInfo
	}
	ad := fork.NewSidecar(fi, m.ResourceFork)
	if m.HasDates {
		d := make([]byte, 16)
		binary.BigEndian.PutUint32(d[0:4], uint32(m.Dates.Create))
		binary.BigEndian.PutUint32(d[4:8], uint32(m.Dates.Modify))
		binary.BigEndian.PutUint32(d[8:12], uint32(m.Dates.Backup))
		binary.BigEndian.PutUint32(d[12:16], uint32(m.Dates.Access))
		ad.Set(fork.IDFileDates, d)
	}
	if m.Comment != "" {
		ad.Set(fork.IDComment, []byte(m.Comment))
	}
	return ad.Encode()
}
