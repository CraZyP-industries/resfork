package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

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
	Sidecar          string `json:"sidecar,omitempty"`
	IsDir            bool   `json:"is_dir,omitempty"`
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
		j := inspectJSON{
			Path: l.Path, Name: l.Name, Backend: l.Backend, Format: l.Format,
			DataForkSize: l.DataSize, ResourceForkSize: l.RsrcSize,
			Type: code(l.Type), Creator: code(l.Creator),
			FinderFlags: fmt.Sprintf("0x%04x", l.Flags), HasFinderInfo: l.HasFinder, IsDir: l.IsDir,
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
	return walk(paths, *rec, func(p string) error {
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
		fmt.Fprintf(stdout, "%s %s: type %s creator %s flags 0x%04x [%s]\n", prefix, p,
			quoteCode(fi.Type()), quoteCode(fi.Creator()), fi.Flags(), where)
		return nil
	})
}

// ---------- fix-tc ----------

func cmdFixTC(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("fix-tc", stderr)
	dry := fs.Bool("dry-run", false, "show changes without writing")
	force := fs.Bool("force", false, "overwrite existing non-empty Type/Creator codes")
	onlyMissing := fs.Bool("only-missing", false, "only fill missing/blank/???? codes (default)")
	rules := fs.String("rules", "", "custom JSON rules file (checked before built-in rules)")
	backend := fs.String("backend", "auto", "where to store: auto, xattr, appledouble, dotunderscore")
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
	return walk(paths, *rec, func(p string) error {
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
		fmt.Fprintf(stdout, "%s %s: %s/%s -> %s/%s (%s by %s)\n", verb, p,
			code(curT), code(curC), code(newT), code(newC), m.Rule, m.By)
		return nil
	})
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
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("unpack needs at least one path")
	}
	if *style != fork.StyleDotUnderscore && *style != fork.StyleAppleDouble {
		return fmt.Errorf("bad --sidecar-style %q", *style)
	}
	var errs []error
	for _, p := range paths {
		if err := unpackOne(p, *outDir, *backend, *style, *dry, *force, stdout); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func unpackOne(p, outDir, backend, style string, dry, force bool, stdout io.Writer) error {
	f, name, err := decodeContainer(p)
	if err != nil {
		return err
	}
	dir := outDir
	if dir == "" {
		dir = filepath.Dir(p)
		if filepath.Base(dir) == ".AppleDouble" {
			dir = filepath.Dir(dir)
		}
	}
	dst := filepath.Join(dir, name)
	if _, err := os.Lstat(dst); err == nil && !force {
		return fmt.Errorf("%s: output %s already exists (use --force)", p, dst)
	}
	if dry {
		fmt.Fprintf(stdout, "would unpack %s -> %s (%s, data %d bytes, resource %d bytes, %s/%s)\n",
			p, dst, f.Version, len(f.DataFork), len(f.ResourceFork), code(f.Type), code(f.Creator))
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := fork.WriteFileAtomic(dst, f.DataFork, 0o644); err != nil {
		return err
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
		return err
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
	if err := fork.StoreMeta(dst, be, st, m); err != nil {
		return err
	}
	where := be
	if st != "" {
		where += " (" + st + ")"
	}
	fmt.Fprintf(stdout, "unpacked %s -> %s (%s, data %d bytes, resource %d bytes, %s/%s) [%s]\n",
		p, dst, f.Version, len(f.DataFork), len(f.ResourceFork), code(f.Type), code(f.Creator), where)
	return nil
}

// ---------- pack ----------

func cmdPack(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("pack", stderr)
	outDir := fs.String("out", "", "output directory (default: next to each input)")
	format := fs.String("format", "macbinary", "output format: macbinary, binhex, or applesingle")
	force := fs.Bool("force", false, "overwrite existing output files")
	dry := fs.Bool("dry-run", false, "show what would be written")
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
	return walk(paths, *rec, func(p string) error {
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
			fmt.Fprintf(stdout, "would pack %s -> %s (%d bytes)\n", p, dst, len(data))
			return nil
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := fork.WriteFileAtomic(dst, data, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "packed %s -> %s (%s, data %d bytes, resource %d bytes)\n",
			p, dst, *format, len(f.DataFork), len(f.ResourceFork))
		return nil
	})
}
