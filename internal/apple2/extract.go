package apple2

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// ExtractOptions controls disk image extraction.
type ExtractOptions struct {
	DestDir      string
	OnlyFile     string // optional single entry path inside the image
	Backend      string // "auto", "xattr", "appledouble", "dotunderscore"
	SidecarStyle string // fallback sidecar style
	NAPS         bool   // append #TTAAAA NAPS tags to extracted file names
	Overwrite    bool
	DryRun       bool
}

// ExtractedFile describes one file extracted from a disk image.
type ExtractedFile struct {
	EntryPath    string   `json:"entry_path"`
	OutputPath   string   `json:"output_path"`
	FileType     string   `json:"file_type"`
	AuxType      string   `json:"aux_type"`
	DataSize     int      `json:"data_size"`
	ResourceSize int      `json:"resource_size,omitempty"`
	Backend      string   `json:"backend,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
}

// ExtractResult summarizes a disk image extraction.
type ExtractResult struct {
	VolumeName string          `json:"volume_name"`
	Filesystem string          `json:"filesystem"`
	DestDir    string          `json:"dest_dir"`
	Files      []ExtractedFile `json:"files"`
	DryRun     bool            `json:"dry_run,omitempty"`
}

// Extract writes files from d into opts.DestDir, preserving ProDOS file type,
// aux type, access, dates, and GS/OS resource forks via the ResFork metadata layer.
func (d *Disk) Extract(opts ExtractOptions) (*ExtractResult, error) {
	if d.Filesystem == FSHFS {
		return nil, fmt.Errorf("%w: this image contains an HFS volume; use resfork hfs extract", ErrUnsupported)
	}
	destDir := opts.DestDir
	if destDir == "" {
		destDir = "."
	}
	res := &ExtractResult{
		VolumeName: d.VolumeName,
		Filesystem: d.Filesystem,
		DestDir:    destDir,
		DryRun:     opts.DryRun,
	}

	only := strings.Trim(strings.ReplaceAll(opts.OnlyFile, "\\", "/"), "/")
	foundOnly := false

	for i := range d.Entries {
		e := &d.Entries[i]
		if only != "" && !strings.EqualFold(e.Path, only) {
			continue
		}
		if only != "" {
			foundOnly = true
		}

		rel, err := safeRelPath(e.Path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Path, err)
		}
		if e.IsDir {
			if !opts.DryRun {
				if err := os.MkdirAll(filepath.Join(destDir, rel), 0o755); err != nil {
					return nil, err
				}
			}
			continue
		}

		outRel := rel
		if opts.NAPS {
			dir, base := filepath.Split(rel)
			outRel = filepath.Join(dir, FormatNAPS(base, e.FileType, e.AuxType))
		}
		outPath := filepath.Join(destDir, outRel)

		data, rsrc, err := d.ReadForks(e)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", e.Path, err)
		}

		ef := ExtractedFile{
			EntryPath:    e.Path,
			OutputPath:   outPath,
			FileType:     e.FileTypeHex,
			AuxType:      e.AuxTypeHex,
			DataSize:     len(data),
			ResourceSize: len(rsrc),
			Warnings:     append([]string(nil), e.Warnings...),
		}

		if !opts.DryRun {
			if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
				return nil, err
			}
			if err := fork.WriteOutput(outPath, data, 0o644, opts.Overwrite); err != nil {
				return nil, err
			}
			be, err := WriteProDOSMetadata(outPath, e.FileType, e.AuxType, e.Access, rsrc, e.Created, e.Modified, opts.Backend, opts.SidecarStyle)
			if err != nil {
				return nil, fmt.Errorf("%s metadata: %w", outPath, err)
			}
			ef.Backend = be
			if !e.Modified.IsZero() {
				_ = os.Chtimes(outPath, e.Modified, e.Modified)
			}
		}
		res.Files = append(res.Files, ef)
	}

	if only != "" && !foundOnly {
		return nil, fmt.Errorf("entry %q not found in disk image", opts.OnlyFile)
	}
	return res, nil
}

// WriteProDOSMetadata stores ProDOS file type, aux type, access, pdos Finder
// info, optional GS/OS resource fork, and creation/modification dates on path.
func WriteProDOSMetadata(path string, fileType uint16, auxType uint32, access uint16, rsrc []byte, created, modified time.Time, wantBackend, sidecarStyle string) (string, error) {
	if access == 0 {
		access = fork.DefaultProDOSAccess
	}
	pinfo := fork.ProDOSInfo{
		Access:   access,
		FileType: fileType,
		AuxType:  auxType,
	}
	fi := fork.ApplyProDOSFinder(fork.FinderInfo{}, pinfo)
	m := fork.Meta{
		FinderInfo: fi,
		HasFinder:  true,
		ProDOS:     pinfo,
		HasProDOS:  true,
	}
	if len(rsrc) > 0 {
		m.ResourceFork = rsrc
		m.HasResource = true
	}
	if !created.IsZero() || !modified.IsZero() {
		m.Dates = fork.ProDOSDatesToAD(created, modified)
		m.HasDates = true
	}

	want := wantBackend
	if want == "appledouble" {
		want = sidecarStyle
		if want == "" {
			want = fork.StyleDotUnderscore
		}
	}
	if want == "" || want == "auto" {
		if fork.XattrSupported(path) {
			want = fork.BackendXattr
		} else if sidecarStyle != "" {
			want = sidecarStyle
		} else {
			want = fork.StyleDotUnderscore
		}
	}
	be, style, err := fork.ChooseBackend(path, want)
	if err != nil {
		return "", err
	}
	if err := fork.StoreMeta(path, be, style, m); err != nil {
		// Fall back to AppleDouble sidecar if resource fork exceeds xattr limit (e.g. ext4 4 KiB).
		if be == fork.BackendXattr && m.HasResource && isXattrLimitErr(err) {
			be, style = fork.BackendAppleDouble, fork.StyleDotUnderscore
			if serr := fork.StoreMeta(path, be, style, m); serr != nil {
				return "", serr
			}
			return "appledouble (dotunderscore; resource fork too large for xattr)", nil
		}
		return "", err
	}
	if be == fork.BackendAppleDouble && style != "" {
		return be + " (" + style + ")", nil
	}
	return be, nil
}

func isXattrLimitErr(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.E2BIG) || errors.Is(err, syscall.ENOTSUP)
}

func safeRelPath(p string) (string, error) {
	parts := strings.Split(strings.ReplaceAll(p, "\\", "/"), "/")
	var clean []string
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." || strings.ContainsAny(seg, "\x00") {
			return "", fmt.Errorf("unsafe path component %q", seg)
		}
		clean = append(clean, seg)
	}
	if len(clean) == 0 {
		return "", errors.New("empty path")
	}
	return filepath.Join(clean...), nil
}
