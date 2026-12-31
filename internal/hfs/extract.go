package hfs

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// FolderIconName is the Classic Mac custom folder icon filename ("Icon" + CR).
const FolderIconName = "Icon\r"

// SambaFruitIconName is the Unicode Private Use Area mapping Samba vfs_fruit
// uses when fruit:encoding = private maps 0x0D to U+F00D.
const SambaFruitIconName = "Icon\uf00d"

// ExtractOptions controls Extract.
type ExtractOptions struct {
	// DryRun lists what would be written without creating anything.
	DryRun bool
	// Overwrite allows extracted files to replace files that already exist in
	// the output directory. By default extraction refuses before writing
	// anything when any output file already exists.
	Overwrite bool
	// SidecarStyle is "dotunderscore" or "appledouble" when Backend is a sidecar backend.
	// Empty means the ".AppleDouble/name" style for backend "appledouble".
	SidecarStyle string
	// Paths restricts extraction to specific HFS paths (files or folders)
	// within the volume. Empty extracts the whole volume.
	Paths []string
}

// ExtractResult describes one extracted folder or file.
type ExtractResult struct {
	Path             string `json:"path"`
	Output           string `json:"output"`
	IsDir            bool   `json:"is_dir,omitempty"`
	DataForkSize     int64  `json:"data_fork_size"`
	ResourceForkSize int64  `json:"resource_fork_size"`
	Type             string `json:"type,omitempty"`
	Creator          string `json:"creator,omitempty"`
	FinderFlags      string `json:"finder_flags,omitempty"`
	Action           string `json:"action"`
}

// SanitizeComponent makes one HFS name safe as a single path element.
// HFS names may contain '/' (the classic path separator was ':'), so '/'
// and NUL become '_', and "." and ".." are renamed so they cannot escape
// the output directory.
func SanitizeComponent(name string) string {
	// Classic Mac folders store their custom icon in a file literally named
	// "Icon\r" (0x0D). Preserve it so Netatalk, Samba vfs_fruit, and macOS
	// keep the custom folder icon intact.
	if name == FolderIconName {
		return FolderIconName
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '/' || r == 0 || r == '\\':
			b.WriteByte('_')
		case r < 0x20 || r == 0x7f:
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	s := b.String()
	switch s {
	case "":
		return "_"
	case ".":
		return "_"
	case "..":
		return "__"
	}
	return s
}

// safeJoin joins sanitized components under root and verifies the result
// stays inside root.
func safeJoin(root string, comps []string) (string, error) {
	p := root
	for _, c := range comps {
		p = filepath.Join(p, SanitizeComponent(c))
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("refusing to extract %q outside %s", p, root)
	}
	return p, nil
}

// Extract writes every folder and file of the volume into outDir.
// Files are written with their data fork, resource fork, and Finder info
// (Type, Creator, Finder flags) through the ResFork backend: "xattr",
// "appledouble", "dotunderscore", or "" / "auto".
func (v *Volume) Extract(outDir, backend string, opts ExtractOptions) ([]ExtractResult, error) {
	if outDir == "" {
		return nil, fmt.Errorf("extract needs an output directory")
	}
	switch backend {
	case "", "auto", fork.BackendXattr, fork.StyleAppleDouble, fork.StyleDotUnderscore:
	default:
		return nil, fmt.Errorf("unknown backend %q (want xattr, appledouble, dotunderscore, or auto)", backend)
	}
	root, err := filepath.Abs(outDir)
	if err != nil {
		return nil, err
	}
	if !opts.DryRun {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return nil, err
		}
	}

	// Assign unique sanitized paths. Parent folders are resolved first by
	// processing entries in path order is not enough when sanitization
	// renames a folder, so map each CNID to its output path.
	outPath := map[uint32]string{}
	used := map[string]bool{}
	entries, topTargets, err := selectExtractEntries(v, opts.Paths)
	if err != nil {
		return nil, err
	}

	// Parents before children, so each folder's output path is known
	// before its contents are placed.
	ordered := append([]Entry(nil), entries...)
	sortByCompDepth(ordered)

	if !opts.DryRun && !opts.Overwrite {
		if err := checkExtractOutputs(v, root, backend, opts); err != nil {
			return nil, err
		}
	}

	var results []ExtractResult
	for _, e := range ordered {
		comps := e.comps
		if len(comps) == 0 {
			comps = []string{e.Name}
		}
		parentOut := root
		if !topTargets[e.CNID] && len(comps) > 1 {
			if p, ok := outPath[e.ParentCNID]; ok {
				parentOut = p
			} else {
				parentOut, err = safeJoin(root, comps[:len(comps)-1])
				if err != nil {
					return results, err
				}
			}
		}
		name := SanitizeComponent(e.Name)
		dst := filepath.Join(parentOut, name)
		for n := 2; used[dst]; n++ {
			dst = filepath.Join(parentOut, fmt.Sprintf("%s~%d", name, n))
		}
		if _, err := safeJoin(root, nil); err != nil {
			return results, err
		}
		rel, rerr := filepath.Rel(root, dst)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return results, fmt.Errorf("refusing to extract %q outside %s", e.Path, root)
		}
		used[dst] = true
		if e.IsDir {
			outPath[e.CNID] = dst
		}

		res := ExtractResult{Path: e.Path, Output: dst, IsDir: e.IsDir}
		if e.IsDir {
			res.Action = "mkdir"
			if opts.DryRun {
				res.Action = "would_mkdir"
			} else {
				if err := os.MkdirAll(dst, 0o755); err != nil {
					return results, err
				}
				if e.FinderInfo != ([32]byte{}) {
					want := backend
					if want == "" || want == "auto" {
						if fork.XattrSupported(dst) {
							want = fork.BackendXattr
						} else {
							want = fork.StyleDotUnderscore
						}
					}
					if be, style, cerr := fork.ChooseBackend(dst, want); cerr == nil {
						m := fork.Meta{HasFinder: true}
						m.FinderInfo.Raw = e.FinderInfo
						_ = fork.StoreMeta(dst, be, style, m)
					}
				}
			}
			results = append(results, res)
			continue
		}

		data, err := v.ReadFork(e, false)
		if err != nil {
			return results, err
		}
		rsrc, err := v.ReadFork(e, true)
		if err != nil {
			return results, err
		}
		res.DataForkSize = int64(len(data))
		res.ResourceForkSize = int64(len(rsrc))
		res.Type = e.Type
		res.Creator = e.Creator
		res.FinderFlags = fmt.Sprintf("0x%04x", e.Flags)
		if opts.DryRun {
			res.Action = "would_extract"
			results = append(results, res)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return results, err
		}
		if !opts.Overwrite {
			if err := fork.CheckNewOutput(dst); err != nil {
				return results, err
			}
		}
		if err := fork.WriteOutput(dst, data, 0o644, opts.Overwrite); err != nil {
			return results, err
		}
		want := backend
		if want == "" || want == "auto" {
			if fork.XattrSupported(dst) {
				want = fork.BackendXattr
			} else {
				want = fork.StyleDotUnderscore
			}
		}
		be, style, err := fork.ChooseBackend(dst, want)
		if err != nil {
			return results, err
		}
		m := fork.Meta{
			HasFinder: true,
			Dates: fork.Dates{
				Create: macSeconds(e.Created),
				Modify: macSeconds(e.Modified),
				Backup: macSeconds(e.Backup),
			},
			HasDates: true,
		}
		m.FinderInfo.Raw = e.FinderInfo
		if len(rsrc) > 0 {
			m.ResourceFork = rsrc
			m.HasResource = true
		}
		if err := fork.StoreMeta(dst, be, style, m); err != nil {
			return results, err
		}
		if err := storeDates(dst, be, m.Dates); err != nil {
			return results, err
		}
		if !e.Modified.IsZero() {
			_ = os.Chtimes(dst, e.Modified, e.Modified)
		}
		res.Action = "extracted"
		results = append(results, res)
	}
	return results, nil
}

func sortByCompDepth(es []Entry) {
	// Stable insertion by depth, keeping path order within a depth.
	for i := 1; i < len(es); i++ {
		for j := i; j > 0 && len(es[j].comps) < len(es[j-1].comps); j-- {
			es[j], es[j-1] = es[j-1], es[j]
		}
	}
}

func macSeconds(t time.Time) int32 {
	if t.IsZero() {
		return 0
	}
	return int32(t.Sub(hfsEpoch) / time.Second)
}

// storeDates records the HFS dates in the metadata written by StoreMeta.
// StoreMeta itself only writes Finder info and the resource fork.
func storeDates(path, backend string, d fork.Dates) error {
	if backend == fork.BackendXattr {
		blob, ok, err := fork.RawMetadataXattr(path)
		if err != nil || !ok {
			return err
		}
		ad, err := fork.ParseMetadataEA(blob)
		if err != nil {
			return err
		}
		dates, _ := ad.Get(fork.IDFileDates)
		nd := make([]byte, 16)
		copy(nd, dates)
		binary.BigEndian.PutUint32(nd[0:4], uint32(d.Create))
		binary.BigEndian.PutUint32(nd[4:8], uint32(d.Modify))
		if d.Backup != 0 {
			binary.BigEndian.PutUint32(nd[8:12], uint32(d.Backup))
		}
		ad.Set(fork.IDFileDates, nd)
		enc := ad.Encode()
		// Netatalk metadata blobs have a fixed layout; patch dates in place
		// when the blob is the standard 402-byte layout so private fields stay put.
		if len(blob) == fork.NetatalkEASize {
			out := append([]byte(nil), blob...)
			copy(out[354:370], nd)
			enc = out
		}
		return writeXattrDates(path, enc)
	}
	sp, _, ok := fork.FindSidecar(path)
	if !ok {
		return nil
	}
	ad, err := fork.ReadSidecar(sp)
	if err != nil {
		return err
	}
	nd := make([]byte, 16)
	binary.BigEndian.PutUint32(nd[0:4], uint32(d.Create))
	binary.BigEndian.PutUint32(nd[4:8], uint32(d.Modify))
	binary.BigEndian.PutUint32(nd[8:12], uint32(d.Backup))
	ad.Set(fork.IDFileDates, nd)
	return fork.WriteFileAtomic(sp, ad.Encode(), 0o644)
}

// checkExtractOutputs plans the extraction with a dry run and reports the
// first output file that already exists, so a refusal leaves the output
// directory unchanged.
// selectExtractEntries filters volume entries to the requested HFS paths
// (and all descendants of any requested folders). When paths is empty, all
// volume entries are returned. topTargets marks entries that should be placed
// directly under outDir rather than nested under their original parent folders.
func selectExtractEntries(v *Volume, paths []string) ([]Entry, map[uint32]bool, error) {
	all := v.List()
	if len(paths) == 0 {
		return all, nil, nil
	}
	byCNID := make(map[uint32]Entry, len(all))
	for _, e := range all {
		byCNID[e.CNID] = e
	}
	selected := map[uint32]bool{}
	selectedDirs := map[uint32]bool{}
	targets := map[uint32]bool{}
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		e, ok := v.FindEntry(p)
		if !ok {
			return nil, nil, fmt.Errorf("path %q not found in HFS volume", p)
		}
		targets[e.CNID] = true
		selected[e.CNID] = true
		if e.IsDir {
			selectedDirs[e.CNID] = true
		}
	}
	if len(selected) == 0 {
		return all, nil, nil
	}
	// Include all descendants of any selected directory.
	for _, e := range all {
		if selected[e.CNID] {
			continue
		}
		p := e.ParentCNID
		for depth := 0; p != 0 && p != rootCNID && depth < 128; depth++ {
			if selectedDirs[p] {
				selected[e.CNID] = true
				break
			}
			parent, ok := byCNID[p]
			if !ok {
				break
			}
			p = parent.ParentCNID
		}
	}
	// A target whose ancestor is also selected should remain nested under its
	// ancestor rather than being promoted to outDir root.
	topTargets := map[uint32]bool{}
	for cnid := range targets {
		e := byCNID[cnid]
		hasSelectedAncestor := false
		p := e.ParentCNID
		for depth := 0; p != 0 && p != rootCNID && depth < 128; depth++ {
			if selectedDirs[p] {
				hasSelectedAncestor = true
				break
			}
			parent, ok := byCNID[p]
			if !ok {
				break
			}
			p = parent.ParentCNID
		}
		if !hasSelectedAncestor {
			topTargets[cnid] = true
		}
	}
	var out []Entry
	for _, e := range all {
		if selected[e.CNID] {
			out = append(out, e)
		}
	}
	return out, topTargets, nil
}

func checkExtractOutputs(v *Volume, root, backend string, opts ExtractOptions) error {
	planned, err := v.Extract(root, backend, ExtractOptions{DryRun: true, SidecarStyle: opts.SidecarStyle, Paths: opts.Paths})
	if err != nil {
		return err
	}
	for _, r := range planned {
		if r.IsDir {
			if st, err := os.Lstat(r.Output); err == nil && !st.IsDir() {
				return fmt.Errorf("%s exists and is not a directory", r.Output)
			}
			continue
		}
		if err := fork.CheckNewOutput(r.Output); err != nil {
			return err
		}
		for _, sp := range fork.SidecarCandidates(r.Output) {
			if err := fork.CheckNewOutput(sp.Path); err != nil {
				return fmt.Errorf("sidecar %w", err)
			}
		}
	}
	return nil
}
