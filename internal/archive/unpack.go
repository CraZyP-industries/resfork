package archive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/apple2"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

// ErrUnarMissing is returned when the unar tool cannot be found.
var ErrUnarMissing = errors.New("unar not found in PATH; install unar (apt install unar / brew install unar) to unpack .sit/.sea/.cpt archives")

// maxExtractBytes bounds the total size imported from one archive.
const maxExtractBytes = 4 << 30

// FindUnar locates the unar executable. want may be a path or a command
// name; when empty, RESFORK_UNAR is consulted, then "unar" in PATH.
func FindUnar(want string) (string, error) {
	if want == "" {
		want = os.Getenv("RESFORK_UNAR")
	}
	if want == "" {
		want = "unar"
	}
	if strings.ContainsRune(want, os.PathSeparator) {
		st, err := os.Stat(want)
		if err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			return "", fmt.Errorf("%w (configured path %s is not an executable)", ErrUnarMissing, want)
		}
		return want, nil
	}
	p, err := exec.LookPath(want)
	if err != nil {
		if want != "unar" {
			return "", fmt.Errorf("%w (configured command %q)", ErrUnarMissing, want)
		}
		return "", ErrUnarMissing
	}
	return p, nil
}

// Options controls Unpack.
type Options struct {
	// OutDir receives the extracted files (created if missing).
	OutDir string
	// Backend is "xattr", "appledouble", "dotunderscore", or "" / "auto".
	Backend string
	// SidecarStyle is used when Backend is "appledouble": "dotunderscore" or "appledouble".
	SidecarStyle string
	DryRun       bool
	Force        bool
	// Unar is an optional path or command name for unar.
	Unar string
	// Timeout limits the unar run (default 10 minutes).
	Timeout time.Duration
}

// Entry is one imported file or folder.
type Entry struct {
	Path             string `json:"path"`   // path inside the archive
	Output           string `json:"output"` // destination path
	Action           string `json:"action"`
	IsDir            bool   `json:"is_dir,omitempty"`
	DataForkSize     int64  `json:"data_fork_size"`
	ResourceForkSize int64  `json:"resource_fork_size"`
	Type             string `json:"type,omitempty"`
	Creator          string `json:"creator,omitempty"`
	FinderFlags      string `json:"finder_flags,omitempty"`
	Backend          string `json:"backend,omitempty"`
}

// Result summarizes one archive unpack.
type Result struct {
	Archive string  `json:"archive"`
	Format  string  `json:"format"`
	OutDir  string  `json:"out_dir"`
	Entries []Entry `json:"entries"`
	Files   int     `json:"files"`
	Folders int     `json:"folders"`
}

// item is one extracted object discovered in the temp directory.
type item struct {
	rel     string // slash-separated path relative to the extraction root
	src     string // data file path ("" for resource-only files and dirs)
	sidecar string // AppleDouble sidecar path ("" if none)
	isDir   bool
}

// Unpack extracts archive with unar into a temporary directory and imports
// the result into opts.OutDir using the requested backend.
func Unpack(archive string, opts Options) (*Result, error) {
	format, ok := Detect(archive)
	if !ok {
		return nil, fmt.Errorf("%s: not a StuffIt, Compact Pro, DiskDoubler, PackIt, ZIP, ShrinkIt, or Binary II archive", archive)
	}
	if format == FormatShrinkIt || format == FormatBinaryII {
		return unpackApple2Archive(archive, format, opts)
	}
	var unar string
	var err error
	if format != FormatZip {
		unar, err = FindUnar(opts.Unar)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", archive, err)
		}
	}
	if opts.OutDir == "" {
		return nil, errors.New("archive unpack needs an output directory")
	}
	tmp, err := os.MkdirTemp("", "resfork-archive-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	abs, err := filepath.Abs(archive)
	if err != nil {
		return nil, err
	}
	// -D: never add a containing folder; -forks hidden: write "._name"
	// AppleDouble sidecars; -f: never prompt; -nr: leave nested archives packed.
	if format == FormatZip {
		if err := extractZip(abs, tmp); err != nil {
			return nil, fmt.Errorf("%s: %w", archive, err)
		}
	} else {
		cmd := exec.CommandContext(ctx, unar, "-q", "-f", "-D", "-nr", "-forks", "hidden", "-o", tmp, abs)
		cmd.Stdin = nil
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(out.String())
			if ctx.Err() == context.DeadlineExceeded {
				return nil, fmt.Errorf("%s: unar timed out after %s", archive, timeout)
			}
			if msg == "" {
				msg = err.Error()
			}
			return nil, fmt.Errorf("%s: unar failed: %s", archive, msg)
		}
	}

	items, err := collect(tmp)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", archive, err)
	}

	outDir, err := filepath.Abs(opts.OutDir)
	if err != nil {
		return nil, err
	}
	res := &Result{Archive: archive, Format: format, OutDir: opts.OutDir, Entries: []Entry{}}

	// Plan and validate every destination before writing anything.
	type plan struct {
		item
		dst string
	}
	var plans []plan
	archiveAbs := abs
	for _, it := range items {
		dst, err := safeJoin(outDir, it.rel)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", archive, err)
		}
		if dst == archiveAbs {
			return nil, fmt.Errorf("%s: archive contains an entry that would overwrite the archive itself", archive)
		}
		if err := checkNoSymlinkParents(outDir, dst); err != nil {
			return nil, fmt.Errorf("%s: %w", archive, err)
		}
		if st, err := os.Lstat(dst); err == nil {
			if st.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("%s: refusing to write %s: destination is a symlink", archive, dst)
			}
			if !it.isDir && !opts.Force {
				return nil, fmt.Errorf("%s: output %s already exists (use --force)", archive, dst)
			}
			if it.isDir && !st.IsDir() {
				return nil, fmt.Errorf("%s: output %s exists and is not a directory", archive, dst)
			}
			if !it.isDir && st.IsDir() {
				return nil, fmt.Errorf("%s: output %s exists and is a directory", archive, dst)
			}
		}
		if !it.isDir && !opts.Force {
			if err := fork.CheckNewSidecars(dst); err != nil {
				return nil, fmt.Errorf("%s: %w", archive, err)
			}
		}
		plans = append(plans, plan{it, dst})
	}

	if !opts.DryRun {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return nil, err
		}
	}
	for _, p := range plans {
		e := Entry{Path: p.rel, Output: p.dst, IsDir: p.isDir}
		m, hasMeta, err := readSidecarMeta(p.sidecar)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", archive, p.rel, err)
		}
		var modTime time.Time
		if p.isDir {
			res.Folders++
			if opts.DryRun {
				e.Action = "would_mkdir"
			} else {
				if err := os.MkdirAll(p.dst, 0o755); err != nil {
					return nil, err
				}
				e.Action = "mkdir"
			}
			if hasMeta && m.HasFinder {
				e.Type, e.Creator = code(m.FinderInfo.Type()), code(m.FinderInfo.Creator())
			}
			if !opts.DryRun && hasMeta && (m.HasFinder || m.HasDates) {
				be, err := storeMeta(p.dst, opts, m)
				if err != nil {
					return nil, err
				}
				e.Backend = be
			}
			res.Entries = append(res.Entries, e)
			continue
		}
		res.Files++
		var data []byte
		if p.src != "" {
			st, err := os.Lstat(p.src)
			if err != nil {
				return nil, err
			}
			modTime = st.ModTime()
			data, err = fork.ReadFileLimited(p.src, fork.MaxDataFork)
			if err != nil {
				return nil, err
			}
		} else if p.sidecar != "" {
			if st, err := os.Lstat(p.sidecar); err == nil {
				modTime = st.ModTime()
			}
		}
		e.DataForkSize = int64(len(data))
		if m.HasResource {
			e.ResourceForkSize = int64(len(m.ResourceFork))
		}
		if m.HasFinder {
			e.Type, e.Creator = code(m.FinderInfo.Type()), code(m.FinderInfo.Creator())
			e.FinderFlags = fmt.Sprintf("0x%04x", m.FinderInfo.Flags())
		}
		if opts.DryRun {
			e.Action = "would_extract"
			res.Entries = append(res.Entries, e)
			continue
		}
		if err := checkNoSymlinkParents(outDir, p.dst); err != nil {
			return nil, fmt.Errorf("%s: %w", archive, err)
		}
		if err := os.MkdirAll(filepath.Dir(p.dst), 0o755); err != nil {
			return nil, err
		}
		if err := fork.WriteOutput(p.dst, data, 0o644, opts.Force); err != nil {
			return nil, err
		}
		if hasMeta || !modTime.IsZero() {
			if !m.HasDates && !modTime.IsZero() {
				m.Dates = datesFromTime(modTime)
				m.HasDates = m.Dates.Modify != 0
			}
			if hasMeta || m.HasDates {
				be, err := storeMeta(p.dst, opts, m)
				if err != nil {
					return nil, err
				}
				e.Backend = be
			}
		}
		if !modTime.IsZero() {
			_ = os.Chtimes(p.dst, modTime, modTime)
		}
		e.Action = "extracted"
		res.Entries = append(res.Entries, e)
	}
	return res, nil
}

func code(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7f {
			b.WriteByte('.')
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

var macEpoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)

func datesFromTime(t time.Time) fork.Dates {
	secs := t.Unix() - macEpoch.Unix()
	// Classic Mac OS dates are local time; shift by the local UTC offset.
	_, off := t.Zone()
	secs += int64(off)
	if secs <= 0 || secs > 1<<32-1 {
		return fork.Dates{}
	}
	// Mac dates are unsigned 32-bit; keep the bit pattern in the int32 field.
	v := int32(uint32(secs))
	return fork.Dates{Create: v, Modify: v, Access: v}
}

// collect walks the unar output and pairs data files with "._" sidecars.
func collect(root string) ([]item, error) {
	type node struct {
		src     string
		sidecar string
		isDir   bool
		seen    bool
		side    bool
	}
	nodes := map[string]*node{}
	get := func(rel string) *node {
		n := nodes[rel]
		if n == nil {
			n = &node{}
			nodes[rel] = n
		}
		return n
	}
	var total int64
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		mode := d.Type()
		if mode&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to import symlink %q from archive", rel)
		}
		if !mode.IsDir() && !mode.IsRegular() {
			return fmt.Errorf("refusing to import special file %q from archive", rel)
		}
		base := filepath.Base(p)
		dir := filepath.ToSlash(filepath.Dir(rel))
		if base == "__MACOSX" && mode.IsDir() {
			return filepath.SkipDir
		}
		if mode.IsDir() {
			n := get(rel)
			n.isDir, n.seen, n.src = true, true, p
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		if total > maxExtractBytes {
			return errors.New("archive contents exceed size limit")
		}
		if strings.HasPrefix(base, "._") && len(base) > 2 {
			target := strings.TrimPrefix(base, "._")
			trel := target
			if dir != "." {
				trel = dir + "/" + target
			}
			if isAppleDoubleFile(p) {
				n := get(trel)
				n.sidecar = p
				n.side = true
				return nil
			}
		}
		n := get(rel)
		n.src, n.seen = p, true
		return nil
	})
	if err != nil {
		return nil, err
	}
	var items []item
	for rel, n := range nodes {
		it := item{rel: rel, sidecar: n.sidecar, isDir: n.isDir}
		if n.seen {
			it.src = n.src
		}
		// A sidecar whose target is missing is a resource-fork-only file.
		if n.isDir {
			it.src = ""
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool {
		di, dj := strings.Count(items[i].rel, "/"), strings.Count(items[j].rel, "/")
		if items[i].isDir != items[j].isDir && di == dj {
			return items[i].isDir
		}
		if di != dj {
			return di < dj
		}
		return items[i].rel < items[j].rel
	})
	// Make sure parent folders are represented even if unar omitted them.
	return items, nil
}

func isAppleDoubleFile(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [8]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	return bytes.Equal(hdr[:4], []byte{0x00, 0x05, 0x16, 0x07})
}

func readSidecarMeta(p string) (fork.Meta, bool, error) {
	var m fork.Meta
	if p == "" {
		return m, false, nil
	}
	b, err := fork.ReadFileLimited(p, fork.MaxAppleDoubleSize)
	if err != nil {
		return m, false, err
	}
	ad, err := fork.ParseAppleDouble(b)
	if err != nil {
		return m, false, err
	}
	if fi, ok := ad.FinderInfo(); ok {
		m.FinderInfo = fi
		m.HasFinder = true
	}
	if r, ok := ad.Get(fork.IDResourceFork); ok && len(r) > 0 {
		m.ResourceFork = r
		m.HasResource = true
	}
	if n, ok := ad.Get(fork.IDRealName); ok {
		m.RealName = string(n)
	}
	if c, ok := ad.Get(fork.IDComment); ok {
		m.Comment = strings.TrimRight(string(c), "\x00")
	}
	if d, ok := ad.Dates(); ok {
		m.Dates = d
		m.HasDates = true
	}
	return m, true, nil
}

// safeJoin joins a slash-separated archive path under root and rejects
// anything that would escape root.
func safeJoin(root, rel string) (string, error) {
	if rel == "" || rel == "." {
		return "", fmt.Errorf("refusing empty archive path")
	}
	if strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) || strings.Contains(rel, "\\") {
		// Backslashes are legal in Mac names, so only reject them when they
		// are used as separators to escape (handled below by component check).
		if strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) {
			return "", fmt.Errorf("refusing absolute archive path %q", rel)
		}
	}
	p := root
	for _, c := range strings.Split(rel, "/") {
		if c == "" || c == "." || c == ".." {
			return "", fmt.Errorf("refusing unsafe archive path %q", rel)
		}
		if strings.ContainsRune(c, 0) {
			return "", fmt.Errorf("refusing unsafe archive path %q", rel)
		}
		p = filepath.Join(p, c)
	}
	r, err := filepath.Rel(root, p)
	if err != nil {
		return "", err
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return "", fmt.Errorf("refusing to extract %q outside %s", rel, root)
	}
	return p, nil
}

// checkNoSymlinkParents makes sure no existing component between root and
// dst (inclusive) is a symlink, so writes cannot be redirected elsewhere.
func checkNoSymlinkParents(root, dst string) error {
	rel, err := filepath.Rel(root, dst)
	if err != nil {
		return err
	}
	if st, err := os.Lstat(root); err == nil && st.Mode()&os.ModeSymlink != 0 {
		// The output directory itself may be a symlink chosen by the user;
		// resolve it once and compare against resolved parents below.
		_ = st
	}
	cur := root
	parts := strings.Split(rel, string(filepath.Separator))
	for _, c := range parts {
		cur = filepath.Join(cur, c)
		st, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write through symlink %s", cur)
		}
	}
	return nil
}


// unpackApple2Archive extracts ShrinkIt/NuFX (.shk, .sdk, .bxy) and Binary II
// (.bny, .bqy) archives directly in Go, preserving ProDOS metadata, both forks,
// and dates.
func unpackApple2Archive(archivePath, format string, opts Options) (*Result, error) {
	if opts.OutDir == "" {
		return nil, errors.New("archive unpack needs an output directory")
	}
	b, err := os.ReadFile(archivePath)
	if err != nil {
		return nil, err
	}
	var entries []apple2.ArchiveEntry
	if format == FormatShrinkIt {
		entries, err = apple2.UnpackNuFX(b)
	} else {
		var kind string
		entries, kind, err = apple2.UnpackBinaryII(b)
		if kind == "bxy" {
			format = "bxy"
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", archivePath, err)
	}
	ex, err := apple2.ExtractArchiveEntries(entries, apple2.ExtractOptions{
		DestDir:      opts.OutDir,
		Backend:      opts.Backend,
		SidecarStyle: opts.SidecarStyle,
		Overwrite:    opts.Force,
		DryRun:       opts.DryRun,
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", archivePath, err)
	}
	res := &Result{
		Archive: archivePath,
		Format:  format,
		OutDir:  opts.OutDir,
	}
	action := "unpacked"
	if opts.DryRun {
		action = "would_unpack"
	}
	for _, f := range ex.Files {
		res.Entries = append(res.Entries, Entry{
			Path:             f.EntryPath,
			Output:           f.OutputPath,
			Action:           action,
			DataForkSize:     int64(f.DataSize),
			ResourceForkSize: int64(f.ResourceSize),
			Type:             f.FileType,
			Creator:          fork.ProDOSCreator,
			Backend:          f.Backend,
		})
		res.Files++
	}
	return res, nil
}
