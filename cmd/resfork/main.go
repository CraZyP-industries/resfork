// Command resfork manages Classic Mac OS resource forks and Type/Creator
// codes on Linux NAS shares (Netatalk 4 and Samba vfs_fruit).
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

var version = "dev"

const usageText = `resfork - Classic Mac OS file, resource fork, and Type/Creator manager

Usage:
  resfork <command> [options] <path...>

Commands:
  inspect   Show forks, Type/Creator, Finder flags, and storage backend
  set-tc    Set Type/Creator/Finder flags on live files
  set-flags Set Classic Mac Finder flags and label color on live files/folders
  set-comment Show or set the Classic Mac Finder Get Info comment on live files/folders
  fix-tc    Auto-detect and repair missing or broken Type/Creator codes
  fix-icons Audit and repair Classic Mac Finder icon flags, Icon\r, and Desktop DB
  unpack    Unpack .bin, .hqx, .as, ._*, .AppleDouble, .sit, .sitx, .sea, .cpt, .dd, .pit, .zip, .shk, .sdk, .bxy, .bny, or .bqy files
  bundle    Save a folder as one Mac ZIP (with __MACOSX forks) or Classic HFS disk image
  repack    Convert an archive (.sit, .sitx, .sea, .cpt, .dd, .pit, .zip) into an HFS image or Mac ZIP
  pack      Pack live forked files into MacBinary III .bin files
  migrate   Move legacy .AppleDouble/ or ._* metadata into xattrs (or sidecars)
  audit     Scan a share for orphaned sidecars, missing codes, and corrupt metadata
  prodos    Show, set, or repair Apple II ProDOS file type, aux type, access, and dates
  apple2    Browse/extract ProDOS & DOS 3.3 disks, convert .po/.do/.2mg, lookup types, preview text, NAPS
  lookup    Search the built-in Classic Mac OS Type/Creator catalog
  fetch     Download a Classic Mac archive/image from a URL (with optional unpack & auto-fix)
  archive   Search Internet Archive, list an item's files, or download one file
  hfs       List, extract, create, or BlueSCSI-prep Classic HFS disk images
  rsrc      Inspect Classic Mac OS resource forks and icons (rsrc ls)
  version   Print the version
  serve     Run the watch daemon and web UI (alias: watch)

Run "resfork <command> -h" for command options.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	var err error
	switch args[0] {
	case "inspect":
		err = cmdInspect(args[1:], stdout, stderr)
	case "set-tc":
		err = cmdSetTC(args[1:], stdout, stderr)
	case "set-flags":
		err = cmdSetFlags(args[1:], stdout, stderr)
	case "set-comment":
		err = cmdSetComment(args[1:], stdout, stderr)
	case "fix-tc":
		err = cmdFixTC(args[1:], stdout, stderr)
	case "fix-icons":
		err = cmdFixIcons(args[1:], stdout, stderr)
	case "unpack":
		err = cmdUnpack(args[1:], stdout, stderr)
	case "pack":
		err = cmdPack(args[1:], stdout, stderr)
	case "bundle":
		err = cmdBundle(args[1:], stdout, stderr)
	case "repack":
		err = cmdRepack(args[1:], stdout, stderr)
	case "migrate":
		err = cmdMigrate(args[1:], stdout, stderr)
	case "audit":
		err = cmdAudit(args[1:], stdout, stderr)
	case "prodos":
		err = cmdProDOS(args[1:], stdout, stderr)
	case "apple2":
		err = cmdApple2(args[1:], stdout, stderr)
	case "lookup":
		err = cmdLookup(args[1:], stdout, stderr)
	case "fetch":
		err = cmdFetch(args[1:], stdout, stderr)
	case "archive":
		err = cmdArchive(args[1:], stdout, stderr)
	case "hfs":
		err = cmdHFS(args[1:], stdout, stderr)
	case "rsrc":
		err = cmdRsrc(args[1:], stdout, stderr)
	case "serve", "watch":
		err = cmdServe(args[0], args[1:], stdout, stderr)
	case "version", "--version", "-v":
		for _, a := range args[1:] {
			if a == "--json" || a == "-json" {
				_ = writeJSON(stdout, map[string]string{"version": version})
				return 0
			}
		}
		fmt.Fprintf(stdout, "resfork %s\n", version)
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return 0
	default:
		fmt.Fprintf(stderr, "resfork: unknown command %q\n\n%s", args[0], usageText)
		return 2
	}
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "resfork %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// parseFlags parses flags that may appear before or after positional args.
func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) > 1 && a[0] == '-' {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if strings.Contains(name, "=") {
				continue
			}
			f := fs.Lookup(name)
			if f == nil {
				continue
			}
			if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	return pos, nil
}

// walk visits each path, recursing into directories when recursive is set.
// Sidecar files and .AppleDouble directories are not visited as targets.
func walk(paths []string, recursive bool, fn func(path string) error) error {
	var errs []error
	for _, p := range paths {
		st, err := os.Lstat(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !st.IsDir() {
			if err := fn(p); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if !recursive {
			if err := fn(p); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		err = filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				errs = append(errs, err)
				return nil
			}
			base := d.Name()
			if d.IsDir() {
				if (base == ".AppleDouble" || base == ".resfork-prodos-backup") && path != p {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			if strings.HasPrefix(base, "._") {
				return nil
			}
			if err := fn(path); err != nil {
				errs = append(errs, err)
			}
			return nil
		})
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func code(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c < 0x7f {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "\\x%02x", c)
		}
	}
	return b.String()
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// ---------- container detection ----------

type loaded struct {
	Path      string
	Name      string
	Backend   string
	Format    string
	DataSize  int64
	RsrcSize  int64
	Type      string
	Creator   string
	Flags     uint16
	HasFinder bool
	Comment   string
	IsDir     bool
	meta      fork.Meta
	obj       *fork.Object
	file      *codec.File
}

func containerKind(path string, head []byte) string {
	if codec.IsAppleSingle(head) {
		return "applesingle"
	}
	if codec.IsAppleDouble(head) {
		return "appledouble"
	}
	if codec.IsBinHex(head) {
		return "binhex"
	}
	base := filepath.Base(path)
	if strings.HasPrefix(base, "._") {
		return ""
	}
	if codec.IsMacBinary(head) {
		return "macbinary"
	}
	return ""
}

func readHead(path string, n int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	m, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	return buf[:m], nil
}

func fromCodecFile(path string, f *codec.File) *loaded {
	l := &loaded{
		Path: path, Name: f.Name, Backend: f.Format, Format: f.Version,
		DataSize: int64(len(f.DataFork)), RsrcSize: int64(len(f.ResourceFork)),
		Type: f.Type, Creator: f.Creator, Flags: f.Flags, HasFinder: f.HasFinder, Comment: f.Comment, file: f,
	}
	if l.Name == "" {
		l.Name = filepath.Base(path)
	}
	return l
}

// loadAny loads a path, decoding containers when the content identifies one.
func loadAny(path string) (*loaded, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode().IsRegular() {
		head, err := readHead(path, 8192)
		if err != nil {
			return nil, err
		}
		if kind := containerKind(path, head); kind != "" {
			b, err := fork.ReadFileLimited(path, fork.MaxDataFork)
			if err != nil {
				return nil, err
			}
			var f *codec.File
			switch kind {
			case "applesingle":
				f, err = codec.DecodeAppleSingle(b)
			case "appledouble":
				f, err = codec.DecodeAppleDouble(b)
			case "binhex":
				f, err = codec.DecodeBinHex(b)
			case "macbinary":
				f, err = codec.DecodeMacBinary(b)
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			return fromCodecFile(path, f), nil
		}
	}
	obj, err := fork.Load(path)
	if err != nil {
		return nil, err
	}
	l := &loaded{
		Path: path, Name: obj.Name, Backend: obj.Backend, DataSize: obj.DataSize,
		RsrcSize: int64(len(obj.Meta.ResourceFork)), IsDir: obj.IsDir,
		HasFinder: obj.Meta.HasFinder, Comment: obj.Meta.Comment, meta: obj.Meta, obj: obj,
	}
	if obj.Meta.HasFinder {
		l.Type = obj.Meta.FinderInfo.Type()
		l.Creator = obj.Meta.FinderInfo.Creator()
		l.Flags = obj.Meta.FinderInfo.Flags()
	}
	return l, nil
}
