package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/archive"
	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

// ---------- inspect ----------

type inspectJSON struct {
	Path             string `json:"path"`
	Name             string `json:"name"`
	Backend          string `json:"backend"`
	Format           string `json:"format,omitempty"`
	DataForkSize     int64  `json:"data_fork_size"`
	ResourceForkSize int64  `json:"resource_fork_size"`
	Type             string `json:"type"`
	Creator          string `json:"creator"`
	FinderFlags      string `json:"finder_flags"`
	HasFinderInfo    bool   `json:"has_finder_info"`
	Label            int    `json:"label"`
	LabelName        string `json:"label_name"`
	HasBundle        bool   `json:"has_bundle"`
	HasCustomIcon    bool   `json:"has_custom_icon"`
	Invisible        bool   `json:"invisible"`
	Stationery       bool   `json:"stationery"`
	Inited           bool   `json:"inited"`
	Comment          string `json:"comment,omitempty"`
	Sidecar          string `json:"sidecar,omitempty"`
	IsDir            bool   `json:"is_dir,omitempty"`
	IsDiskImage      bool   `json:"is_disk_image,omitempty"`
}

func cmdInspect(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("inspect", stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	fs.BoolVar(rec, "recursive", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("inspect needs at least one path")
	}
	var out []inspectJSON
	werr := walk(paths, *rec, func(p string) error {
		l, err := loadAny(p)
		if err != nil {
			return err
		}
		dec := fork.DecodeFlags(l.Flags)
		j := inspectJSON{
			Path: l.Path, Name: l.Name, Backend: l.Backend, Format: l.Format,
			DataForkSize: l.DataSize, ResourceForkSize: l.RsrcSize,
			Type: code(l.Type), Creator: code(l.Creator),
			FinderFlags: fmt.Sprintf("0x%04x", l.Flags), HasFinderInfo: l.HasFinder,
			Label: dec.Label, LabelName: dec.LabelName,
			HasBundle: dec.HasBundle, HasCustomIcon: dec.HasCustomIcon,
			Invisible: dec.Invisible, Stationery: dec.Stationery, Inited: dec.Inited,
			Comment: l.Comment,
			IsDir: l.IsDir,
		}
		if l.obj != nil {
			j.Sidecar = l.obj.SidecarPath
		}
		if *asJSON {
			out = append(out, j)
			return nil
		}
		fmt.Fprintf(stdout, "%s\n", p)
		fmt.Fprintf(stdout, "  backend:        %s\n", l.Backend)
		if l.Format != "" {
			fmt.Fprintf(stdout, "  format:         %s\n", l.Format)
		}
		if j.Sidecar != "" {
			fmt.Fprintf(stdout, "  sidecar:        %s\n", j.Sidecar)
		}
		fmt.Fprintf(stdout, "  data fork:      %d bytes\n", l.DataSize)
		fmt.Fprintf(stdout, "  resource fork:  %d bytes\n", l.RsrcSize)
		if l.HasFinder {
			fmt.Fprintf(stdout, "  type:           %s\n", quoteCode(l.Type))
			fmt.Fprintf(stdout, "  creator:        %s\n", quoteCode(l.Creator))
			fmt.Fprintf(stdout, "  finder flags:   0x%04x\n", l.Flags)
		} else {
			fmt.Fprintf(stdout, "  type/creator:   (no Finder info)\n")
		}
		if l.Comment != "" {
			fmt.Fprintf(stdout, "  comment:        %s\n", l.Comment)
		}
		return nil
	})
	if *asJSON {
		if out == nil {
			out = []inspectJSON{}
		}
		if err := writeJSON(stdout, out); err != nil {
			return err
		}
	}
	return werr
}

func quoteCode(s string) string {
	if s == "" {
		return "(none)"
	}
	return "'" + code(s) + "'"
}

// ---------- set-comment ----------

type setCommentResult struct {
	Path    string `json:"path"`
	Comment string `json:"comment"`
	Backend string `json:"backend"`
	Action  string `json:"action"`
}

func cmdSetComment(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("set-comment", stderr)
	comment := fs.String("comment", "", "Finder Get Info comment (max 200 bytes)")
	clearFlag := fs.Bool("clear", false, "clear the Finder comment")
	backend := fs.String("backend", "auto", "where to store: auto, xattr, appledouble, dotunderscore")
	dry := fs.Bool("dry-run", false, "show changes without writing")
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("set-comment needs at least one path")
	}
	commentSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "comment" {
			commentSet = true
		}
	})
	if !commentSet && !*clearFlag {
		return errors.New("set-comment needs --comment <text> or --clear")
	}
	val := *comment
	if *clearFlag {
		val = ""
	}
	if len(val) > fork.MaxCommentLen {
		return fmt.Errorf("comment is %d bytes (Classic Mac limit is %d bytes)", len(val), fork.MaxCommentLen)
	}
	var results []setCommentResult
	werr := walk(paths, *rec, func(p string) error {
		be, style, err := fork.ChooseBackend(p, *backend)
		if err != nil {
			return err
		}
		action := "set-comment"
		if val == "" {
			action = "clear-comment"
		}
		if *dry {
			action = "would " + action
		} else {
			if err := fork.StoreMeta(p, be, style, fork.Meta{Comment: val, HasComment: true}); err != nil {
				return err
			}
		}
		r := setCommentResult{Path: p, Comment: val, Backend: be, Action: action}
		if *asJSON {
			results = append(results, r)
		} else if val == "" {
			fmt.Fprintf(stdout, "%s: %s [%s]\n", p, action, be)
		} else {
			fmt.Fprintf(stdout, "%s: %s %q [%s]\n", p, action, val, be)
		}
		return nil
	})
	if *asJSON {
		if results == nil {
			results = []setCommentResult{}
		}
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	}
	return werr
}

// ---------- set-tc ----------

func parseFlags16(s string) (uint16, error) {
	v, err := strconv.ParseUint(strings.TrimSpace(s), 0, 16)
	if err != nil {
		return 0, fmt.Errorf("bad flags %q: %w", s, err)
	}
	return uint16(v), nil
}

func cmdSetTC(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("set-tc", stderr)
	typ := fs.String("type", "", "4-character Finder type")
	creator := fs.String("creator", "", "4-character Finder creator")
	flags := fs.String("flags", "", "Finder flags, e.g. 0x2000")
	backend := fs.String("backend", "auto", "where to store: auto, xattr, appledouble, dotunderscore")
	dry := fs.Bool("dry-run", false, "show changes without writing")
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("set-tc needs at least one path")
	}
	if *typ == "" && *creator == "" && *flags == "" {
		return errors.New("set-tc needs --type, --creator, and/or --flags")
	}
	if *typ != "" && len(*typ) != 4 {
		return fmt.Errorf("--type must be exactly 4 characters, got %q", *typ)
	}
	if *creator != "" && len(*creator) != 4 {
		return fmt.Errorf("--creator must be exactly 4 characters, got %q", *creator)
	}
	var fv uint16
	if *flags != "" {
		if fv, err = parseFlags16(*flags); err != nil {
			return err
		}
	}
	var results []setTCResult
	werr := walk(paths, *rec, func(p string) error {
		obj, err := fork.Load(p)
		if err != nil {
			return err
		}
		fi := obj.Meta.FinderInfo
		if *typ != "" {
			_ = fi.SetType(*typ)
		}
		if *creator != "" {
			_ = fi.SetCreator(*creator)
		}
		if *flags != "" {
			fi.SetFlags(fv)
		}
		be, style, err := fork.ChooseBackend(p, *backend)
		if err != nil {
			return err
		}
		where := be
		if style != "" {
			where += " (" + style + ")"
		}
		prefix := ""
		if *dry {
			prefix = "would set"
		} else {
			prefix = "set"
		}
		if !*dry {
			if err := fork.StoreMeta(p, be, style, fork.Meta{FinderInfo: fi, HasFinder: true}); err != nil {
				return err
			}
		}
		if *asJSON {
			results = append(results, setTCResult{Path: p, Type: code(fi.Type()), Creator: code(fi.Creator()),
				FinderFlags: fmt.Sprintf("0x%04x", fi.Flags()), Backend: be, SidecarStyle: style, DryRun: *dry})
			return nil
		}
		fmt.Fprintf(stdout, "%s %s: type %s creator %s flags 0x%04x [%s]\n", prefix, p,
			quoteCode(fi.Type()), quoteCode(fi.Creator()), fi.Flags(), where)
		return nil
	})
	if *asJSON {
		if results == nil {
			results = []setTCResult{}
		}
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	}
	return werr
}

type setTCResult struct {
	Path         string `json:"path"`
	Type         string `json:"type"`
	Creator      string `json:"creator"`
	FinderFlags  string `json:"finder_flags"`
	Backend      string `json:"backend"`
	SidecarStyle string `json:"sidecar_style,omitempty"`
	DryRun       bool   `json:"dry_run"`
}

// ---------- fix-tc ----------

func cmdFixTC(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("fix-tc", stderr)
	dry := fs.Bool("dry-run", false, "show changes without writing")
	force := fs.Bool("force", false, "overwrite existing non-empty Type/Creator codes")
	onlyMissing := fs.Bool("only-missing", false, "only fill missing/blank/???? codes (default)")
	rules := fs.String("rules", "", "custom JSON rules file (checked before built-in rules)")
	backend := fs.String("backend", "auto", "where to store: auto, xattr, appledouble, dotunderscore")
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	fs.BoolVar(rec, "recursive", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("fix-tc needs at least one path")
	}
	if *force && *onlyMissing {
		return errors.New("--force and --only-missing cannot be used together")
	}
	det := typecreator.New()
	if *rules != "" {
		cr, err := typecreator.LoadRules(*rules)
		if err != nil {
			return err
		}
		det.AddCustom(cr)
	}
	var results []fixTCResult
	werr := walk(paths, *rec, func(p string) error {
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			return nil
		}
		obj, err := fork.Load(p)
		if err != nil {
			return err
		}
		if fork.IsAppleIIFile(p) {
			if *asJSON {
				results = append(results, fixTCResult{Path: p, Action: "skipped", OldType: code(obj.Meta.FinderInfo.Type()), OldCreator: code(obj.Meta.FinderInfo.Creator()), Reason: "Apple II file"})
				return nil
			}
			fmt.Fprintf(stdout, "skip %s: Apple II file\n", p)
			return nil
		}
		fi := obj.Meta.FinderInfo
		curT, curC := fi.Type(), fi.Creator()
		missing := !obj.Meta.HasFinder || fork.IsBlank(curT) || fork.IsBlank(curC)
		if !missing && !*force {
			return nil
		}
		if err := fork.LoadData(obj); err != nil {
			return err
		}
		m, ok := det.Detect(filepath.Base(p), obj.DataFork)
		if !ok {
			if *asJSON {
				results = append(results, fixTCResult{Path: p, Action: "skipped", OldType: code(curT), OldCreator: code(curC), Reason: "no matching rule"})
				return nil
			}
			fmt.Fprintf(stdout, "skip %s: no matching rule\n", p)
			return nil
		}
		newT, newC := m.Type, m.Creator
		if !*force && obj.Meta.HasFinder {
			// Keep whichever half is already set.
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
		verb := "fix"
		if *dry {
			verb = "would fix"
		} else {
			be, style, err := fork.ChooseBackend(p, *backend)
			if err != nil {
				return err
			}
			if err := fork.StoreMeta(p, be, style, fork.Meta{FinderInfo: fi, HasFinder: true}); err != nil {
				return err
			}
		}
		if *asJSON {
			action := "fixed"
			if *dry {
				action = "would_fix"
			}
			results = append(results, fixTCResult{Path: p, Action: action, OldType: code(curT), OldCreator: code(curC),
				NewType: code(newT), NewCreator: code(newC), Rule: m.Rule, By: m.By, DryRun: *dry})
			return nil
		}
		fmt.Fprintf(stdout, "%s %s: %s/%s -> %s/%s (%s by %s)\n", verb, p,
			code(curT), code(curC), code(newT), code(newC), m.Rule, m.By)
		return nil
	})
	if *asJSON {
		if results == nil {
			results = []fixTCResult{}
		}
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	}
	return werr
}

type fixTCResult struct {
	Path       string `json:"path"`
	Action     string `json:"action"`
	OldType    string `json:"old_type"`
	OldCreator string `json:"old_creator"`
	NewType    string `json:"new_type,omitempty"`
	NewCreator string `json:"new_creator,omitempty"`
	Rule       string `json:"rule,omitempty"`
	By         string `json:"by,omitempty"`
	Reason     string `json:"reason,omitempty"`
	DryRun     bool   `json:"dry_run"`
}

// ---------- unpack ----------

func safeName(name string) string {
	name = strings.ReplaceAll(name, ":", "/") // Mac path separator
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "untitled"
	}
	return name
}

func stripContainerExt(base string) string {
	lower := strings.ToLower(base)
	for _, ext := range []string{".bin", ".hqx", ".as", ".appledouble"} {
		if strings.HasSuffix(lower, ext) && len(base) > len(ext) {
			return base[:len(base)-len(ext)]
		}
	}
	return base
}

// decodeContainer reads a container file and returns its decoded content and
// the suggested output name.
func decodeContainer(path string) (*codec.File, string, error) {
	base := filepath.Base(path)
	if strings.HasPrefix(base, "._") && len(base) > 2 {
		b, err := fork.ReadFileLimited(path, fork.MaxAppleDoubleSize)
		if err != nil {
			return nil, "", err
		}
		f, err := codec.DecodeAppleDouble(b)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", path, err)
		}
		return f, base[2:], nil
	}
	b, err := fork.ReadFileLimited(path, fork.MaxDataFork)
	if err != nil {
		return nil, "", err
	}
	var f *codec.File
	switch {
	case codec.IsAppleSingle(b):
		f, err = codec.DecodeAppleSingle(b)
	case codec.IsAppleDouble(b):
		f, err = codec.DecodeAppleDouble(b)
	case codec.IsBinHex(b):
		f, err = codec.DecodeBinHex(b)
	default:
		f, err = codec.DecodeMacBinary(b)
	}
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", path, err)
	}
	name := f.Name
	if f.Format == "appledouble" && filepath.Base(filepath.Dir(path)) == ".AppleDouble" {
		name = base
	}
	if name == "" {
		name = stripContainerExt(base)
	}
	return f, safeName(name), nil
}

func cmdUnpack(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("unpack", stderr)
	outDir := fs.String("out", "", "output directory (default: next to each input)")
	backend := fs.String("backend", "auto", "storage for forks: auto, xattr, appledouble, dotunderscore")
	style := fs.String("sidecar-style", fork.StyleDotUnderscore, "sidecar style for appledouble backend: dotunderscore or appledouble")
	dry := fs.Bool("dry-run", false, "show what would be written")
	force := fs.Bool("force", false, "overwrite existing output files")
	asJSON := fs.Bool("json", false, "output JSON")
	unarPath := fs.String("unar", "", "path to the unar tool used for .sit/.sitx/.sea/.cpt/.dd/.pit archives (default: unar in PATH)")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("unpack needs at least one path")
	}
	archiveUnar = *unarPath
	if *style != fork.StyleDotUnderscore && *style != fork.StyleAppleDouble {
		return fmt.Errorf("bad --sidecar-style %q", *style)
	}
	var errs []error
	var results []unpackResult
	for _, p := range paths {
		res, err := unpackOne(p, *outDir, *backend, *style, *dry, *force, stdout, *asJSON)
		if err != nil {
			errs = append(errs, err)
			res = unpackResult{Path: p, Action: "error", Error: err.Error(), DryRun: *dry}
		}
		results = append(results, res)
	}
	if *asJSON {
		if results == nil {
			results = []unpackResult{}
		}
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	}
	return errors.Join(errs...)
}

type unpackResult struct {
	Path             string `json:"path"`
	Output           string `json:"output,omitempty"`
	Action           string `json:"action"`
	Format           string `json:"format,omitempty"`
	DataForkSize     int    `json:"data_fork_size"`
	ResourceForkSize int    `json:"resource_fork_size"`
	Type             string `json:"type,omitempty"`
	Creator          string `json:"creator,omitempty"`
	Backend          string `json:"backend,omitempty"`
	DryRun           bool   `json:"dry_run"`
	Error            string `json:"error,omitempty"`
	// Archive unpacks (.sit, .sitx, .sea, .cpt) list every extracted entry.
	Files   int             `json:"files,omitempty"`
	Folders int             `json:"folders,omitempty"`
	Entries []archive.Entry `json:"entries,omitempty"`
}

// archiveUnar is the unar path from "unpack --unar" (empty: PATH / RESFORK_UNAR).
var archiveUnar string

// archiveUnarDefault is the unar path from the serve config ("unar: ...").
var archiveUnarDefault string

// unpackArchive extracts a StuffIt or Compact Pro archive into outDir.
func unpackArchive(p, format, outDir, backend, style string, dry, force bool, stdout io.Writer, quiet bool) (unpackResult, error) {
	res := unpackResult{Path: p, DryRun: dry, Format: format}
	dir := outDir
	if dir == "" {
		dir = filepath.Dir(p)
	}
	res.Output = dir
	unar := archiveUnar
	if unar == "" {
		unar = archiveUnarDefault
	}
	r, err := archive.Unpack(p, archive.Options{
		OutDir: dir, Backend: backend, SidecarStyle: style,
		DryRun: dry, Force: force, Unar: unar,
	})
	if err != nil {
		return res, err
	}
	res.Format = r.Format
	res.Files = r.Files
	res.Folders = r.Folders
	res.Entries = r.Entries
	if dry {
		res.Action = "would_unpack"
	} else {
		res.Action = "unpacked"
	}
	if quiet {
		return res, nil
	}
	verb := "unpacked"
	if dry {
		verb = "would unpack"
	}
	fmt.Fprintf(stdout, "%s %s (%s) -> %s: %d file(s), %d folder(s)\n", verb, p, format, dir, r.Files, r.Folders)
	for _, e := range r.Entries {
		if e.IsDir {
			fmt.Fprintf(stdout, "  %-13s %s/\n", e.Action, e.Path)
			continue
		}
		tc := ""
		if e.Type != "" || e.Creator != "" {
			tc = fmt.Sprintf(", %s/%s", e.Type, e.Creator)
		}
		fmt.Fprintf(stdout, "  %-13s %s (data %d bytes, resource %d bytes%s)\n", e.Action, e.Path, e.DataForkSize, e.ResourceForkSize, tc)
	}
	return res, nil
}

func unpackOne(p, outDir, backend, style string, dry, force bool, stdout io.Writer, quiet bool) (unpackResult, error) {
	res := unpackResult{Path: p, DryRun: dry}
	if format, ok := archive.Detect(p); ok {
		return unpackArchive(p, format, outDir, backend, style, dry, force, stdout, quiet)
	}
	f, name, err := decodeContainer(p)
	if err != nil {
		return res, err
	}
	dir := outDir
	if dir == "" {
		dir = filepath.Dir(p)
		if filepath.Base(dir) == ".AppleDouble" {
			dir = filepath.Dir(dir)
		}
	}
	dst := filepath.Join(dir, name)
	res.Output = dst
	res.Format = f.Version
	res.DataForkSize = len(f.DataFork)
	res.ResourceForkSize = len(f.ResourceFork)
	res.Type, res.Creator = code(f.Type), code(f.Creator)
	if _, err := os.Lstat(dst); err == nil && !force {
		return res, fmt.Errorf("%s: output %s already exists (use --force)", p, dst)
	}
	if !force {
		if err := fork.CheckNewSidecars(dst); err != nil {
			return res, fmt.Errorf("%s: %w", p, err)
		}
	}
	if dry {
		res.Action = "would_unpack"
		if quiet {
			return res, nil
		}
		fmt.Fprintf(stdout, "would unpack %s -> %s (%s, data %d bytes, resource %d bytes, %s/%s)\n",
			p, dst, f.Version, len(f.DataFork), len(f.ResourceFork), code(f.Type), code(f.Creator))
		return res, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, err
	}
	if err := fork.WriteOutput(dst, f.DataFork, 0o644, force); err != nil {
		return res, err
	}
	want := backend
	if want == "" || want == "auto" {
		if fork.XattrSupported(dst) {
			want = fork.BackendXattr
		} else {
			want = style
		}
	}
	be, st, err := fork.ChooseBackend(dst, want)
	if err != nil {
		return res, err
	}
	var m fork.Meta
	if f.HasFinder {
		m.FinderInfo.Raw = f.FinderInfo
		m.HasFinder = true
	}
	if len(f.ResourceFork) > 0 {
		m.ResourceFork = f.ResourceFork
		m.HasResource = true
	}
	if f.HasProDOS {
		if p, derr := fork.DecodeProDOSInfo(f.ProDOS); derr == nil {
			m.ProDOS = p
			m.HasProDOS = true
			// Apple II clients read the type from Finder info. If the container
			// has no pdos Finder info, add the matching mapping.
			if !m.HasFinder || (!fork.IsProDOSFinder(m.FinderInfo) && fork.IsBlank(m.FinderInfo.Type()) && fork.IsBlank(m.FinderInfo.Creator())) {
				m.FinderInfo = fork.ApplyProDOSFinder(m.FinderInfo, p)
				m.HasFinder = true
			}
		} else {
			m.ProDOSRaw = f.ProDOS
			m.ProDOSInvalid = true
		}
	}
	if err := fork.StoreMeta(dst, be, st, m); err != nil {
		return res, err
	}
	where := be
	if st != "" {
		where += " (" + st + ")"
	}
	res.Action = "unpacked"
	res.Backend = where
	if quiet {
		return res, nil
	}
	fmt.Fprintf(stdout, "unpacked %s -> %s (%s, data %d bytes, resource %d bytes, %s/%s) [%s]\n",
		p, dst, f.Version, len(f.DataFork), len(f.ResourceFork), code(f.Type), code(f.Creator), where)
	return res, nil
}

// ---------- pack ----------

func cmdPack(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("pack", stderr)
	outDir := fs.String("out", "", "output directory (default: next to each input)")
	format := fs.String("format", "macbinary", "output format: macbinary, binhex, or applesingle")
	force := fs.Bool("force", false, "overwrite existing output files")
	dry := fs.Bool("dry-run", false, "show what would be written")
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("pack needs at least one path")
	}
	ext := ""
	switch *format {
	case "macbinary":
		ext = ".bin"
	case "binhex":
		ext = ".hqx"
	case "applesingle":
		ext = ".as"
	default:
		return fmt.Errorf("unknown --format %q (want macbinary, binhex, or applesingle)", *format)
	}
	var results []packResult
	werr := walk(paths, *rec, func(p string) error {
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			return fmt.Errorf("%s: is a directory (use -r)", p)
		}
		obj, err := fork.Load(p)
		if err != nil {
			return err
		}
		if err := fork.LoadData(obj); err != nil {
			return err
		}
		f := &codec.File{
			Name:         filepath.Base(p),
			DataFork:     obj.DataFork,
			ResourceFork: obj.Meta.ResourceFork,
			HasFinder:    obj.Meta.HasFinder,
		}
		f.FinderInfo = obj.Meta.FinderInfo.Raw
		if *format == "applesingle" {
			if obj.Meta.HasProDOS {
				f.ProDOS = obj.Meta.ProDOS.Encode()
				f.HasProDOS = true
			} else if obj.Meta.ProDOSInvalid {
				f.ProDOS = obj.Meta.ProDOSRaw
				f.HasProDOS = true
			}
		}
		if obj.Meta.HasDates {
			f.Created = uint32(obj.Meta.Dates.Create)
			f.Modified = uint32(obj.Meta.Dates.Modify)
		}
		var data []byte
		switch *format {
		case "macbinary":
			data = codec.EncodeMacBinary(f)
		case "binhex":
			data = codec.EncodeBinHex(f)
		case "applesingle":
			data = codec.EncodeAppleSingle(f)
		}
		dir := *outDir
		if dir == "" {
			dir = filepath.Dir(p)
		}
		dst := filepath.Join(dir, filepath.Base(p)+ext)
		if _, err := os.Lstat(dst); err == nil && !*force {
			return fmt.Errorf("%s: output %s already exists (use --force)", p, dst)
		}
		if *dry {
			if *asJSON {
				results = append(results, packResult{Path: p, Output: dst, Action: "would_pack", Format: *format,
					OutputSize: len(data), DataForkSize: len(f.DataFork), ResourceForkSize: len(f.ResourceFork), DryRun: true})
				return nil
			}
			fmt.Fprintf(stdout, "would pack %s -> %s (%d bytes)\n", p, dst, len(data))
			return nil
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := fork.WriteOutput(dst, data, 0o644, *force); err != nil {
			return err
		}
		if *asJSON {
			results = append(results, packResult{Path: p, Output: dst, Action: "packed", Format: *format,
				OutputSize: len(data), DataForkSize: len(f.DataFork), ResourceForkSize: len(f.ResourceFork)})
			return nil
		}
		fmt.Fprintf(stdout, "packed %s -> %s (%s, data %d bytes, resource %d bytes)\n",
			p, dst, *format, len(f.DataFork), len(f.ResourceFork))
		return nil
	})
	if *asJSON {
		if results == nil {
			results = []packResult{}
		}
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	}
	return werr
}

type packResult struct {
	Path             string `json:"path"`
	Output           string `json:"output"`
	Action           string `json:"action"`
	Format           string `json:"format"`
	OutputSize       int    `json:"output_size"`
	DataForkSize     int    `json:"data_fork_size"`
	ResourceForkSize int    `json:"resource_fork_size"`
	DryRun           bool   `json:"dry_run"`
}
