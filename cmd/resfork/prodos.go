package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/apple2"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

const prodosUsage = `Usage:
  resfork prodos show [options] <path...>
  resfork prodos set --type <t> [--aux <a>] [--access <x>] [options] <path...>
  resfork prodos repair [options] <directory...>

show    Show the ProDOS record and the pdos Finder info of each file
set     Set the ProDOS file type, aux type, and access, and write matching pdos Finder info
repair  Check and fix ProDOS mismatches (dry run unless --apply)
`

func cmdProDOS(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, prodosUsage)
		return errors.New("prodos needs a subcommand: show, set, or repair")
	}
	switch args[0] {
	case "show":
		return cmdProDOSShow(args[1:], stdout, stderr)
	case "set":
		return cmdProDOSSet(args[1:], stdout, stderr)
	case "repair":
		return cmdProDOSRepair(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		fmt.Fprint(stdout, prodosUsage)
		return nil
	}
	return fmt.Errorf("unknown prodos subcommand %q", args[0])
}

// parseProDOSNum accepts $1A, 0x1A, or decimal.
func parseProDOSNum(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "$") {
		return strconv.ParseUint(s[1:], 16, 32)
	}
	return strconv.ParseUint(s, 0, 32)
}

type prodosView struct {
	Path          string   `json:"path"`
	Backend       string   `json:"backend"`
	HasRecord     bool     `json:"has_prodos_record"`
	RecordInvalid bool     `json:"prodos_record_invalid,omitempty"`
	RecordSource  string   `json:"prodos_record_source,omitempty"`
	FileType      string   `json:"prodos_file_type,omitempty"`
	AuxType       string   `json:"prodos_aux_type,omitempty"`
	Access        string   `json:"prodos_access,omitempty"`
	TypeCode      string   `json:"prodos_type_code,omitempty"`
	TypeName      string   `json:"prodos_type_name,omitempty"`
	Created       string   `json:"created,omitempty"`
	Modified      string   `json:"modified,omitempty"`
	FinderType    string   `json:"finder_type,omitempty"`
	FinderCreator string   `json:"finder_creator,omitempty"`
	FinderIsPdos  bool     `json:"finder_is_pdos"`
	AppleII       bool     `json:"apple_ii"`
	Warnings      []string `json:"warnings,omitempty"`
}

func viewProDOS(path string) (prodosView, *fork.Object, error) {
	obj, err := fork.Load(path)
	if err != nil {
		return prodosView{}, nil, err
	}
	v := prodosView{Path: path, Backend: obj.Backend}
	if obj.SidecarStyle != "" {
		v.Backend += " (" + obj.SidecarStyle + ")"
	}
	m := obj.Meta
	if m.HasFinder {
		v.FinderType = code(m.FinderInfo.Type())
		v.FinderCreator = code(m.FinderInfo.Creator())
		v.FinderIsPdos = fork.IsProDOSFinder(m.FinderInfo)
	}
	v.HasRecord = m.HasProDOS
	v.RecordInvalid = m.ProDOSInvalid
	v.RecordSource = m.ProDOSSource
	if m.HasProDOS {
		v.FileType = fmt.Sprintf("$%02X", m.ProDOS.FileType)
		v.AuxType = fmt.Sprintf("$%04X", m.ProDOS.AuxType)
		v.Access = fmt.Sprintf("$%04X", m.ProDOS.Access)
		if !m.ProDOS.FinderVisible() {
			v.Warnings = append(v.Warnings, "Finder info cannot show this type or aux type in full; Apple II clients see a shortened value")
		}
	}
	if m.HasProDOS {
		if ent, ok := apple2.DefaultCatalog().LookupProDOS(m.ProDOS.FileType, m.ProDOS.AuxType); ok {
			v.TypeCode = ent.Code
			v.TypeName = ent.Name
		}
	}
	if m.HasDates {
		cr, md := fork.ADDatesToTimes(m.Dates)
		if !cr.IsZero() {
			v.Created = cr.Format(time.RFC3339)
		}
		if !md.IsZero() {
			v.Modified = md.Format(time.RFC3339)
		}
	}
	v.AppleII = v.FinderIsPdos || m.HasProDOS || m.ProDOSInvalid
	if v.AppleII {
		v.Warnings = append(v.Warnings, fork.ValidateProDOSName(filepath.Base(path))...)
	}
	return v, obj, nil
}

func cmdProDOSShow(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("prodos show", stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("prodos show needs at least one path")
	}
	var out []prodosView
	werr := walk(paths, *rec, func(p string) error {
		v, _, err := viewProDOS(p)
		if err != nil {
			return err
		}
		if *asJSON {
			out = append(out, v)
			return nil
		}
		fmt.Fprintf(stdout, "%s\n", p)
		fmt.Fprintf(stdout, "  backend:        %s\n", v.Backend)
		if v.HasRecord {
			fmt.Fprintf(stdout, "  prodos record:  type %s aux %s access %s (%s)\n", v.FileType, v.AuxType, v.Access, v.RecordSource)
		} else if v.RecordInvalid {
			fmt.Fprintf(stdout, "  prodos record:  invalid length (%s)\n", v.RecordSource)
		} else {
			fmt.Fprintf(stdout, "  prodos record:  (none)\n")
		}
		if v.FinderType != "" || v.FinderCreator != "" {
			fmt.Fprintf(stdout, "  finder:         type %s creator %s\n", quoteCode(v.FinderType), quoteCode(v.FinderCreator))
		} else {
			fmt.Fprintf(stdout, "  finder:         (no Finder info)\n")
		}
		for _, w := range v.Warnings {
			fmt.Fprintf(stdout, "  warning:        %s\n", w)
		}
		return nil
	})
	if *asJSON {
		if out == nil {
			out = []prodosView{}
		}
		if err := writeJSON(stdout, out); err != nil {
			return err
		}
	}
	return werr
}

func cmdProDOSSet(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("prodos set", stderr)
	typ := fs.String("type", "", "ProDOS file type, e.g. $06 or 0x06")
	aux := fs.String("aux", "", "ProDOS aux type, e.g. $2000 (default 0, or the saved value)")
	access := fs.String("access", "", "ProDOS access word, e.g. $00C3 (default $00C3, or the saved value)")
	createdStr := fs.String("created", "", "ProDOS creation date (YYYY-MM-DD, YYYY-MM-DD HH:MM, or RFC3339)")
	modifiedStr := fs.String("modified", "", "ProDOS modification date (YYYY-MM-DD, YYYY-MM-DD HH:MM, or RFC3339)")
	backend := fs.String("backend", "auto", "where to store: auto, xattr, appledouble, dotunderscore")
	force := fs.Bool("force", false, "replace existing Mac Finder info that is not a pdos mapping")
	dry := fs.Bool("dry-run", false, "show changes without writing")
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("prodos set needs at least one path")
	}
	if *typ == "" {
		return errors.New("prodos set needs --type")
	}
	tv, err := parseProDOSNum(*typ)
	if err != nil || tv > 0xFFFF {
		return fmt.Errorf("bad --type %q", *typ)
	}
	var results []map[string]any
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
		info := fork.ProDOSInfo{Access: fork.DefaultProDOSAccess, FileType: uint16(tv)}
		if obj.Meta.HasProDOS {
			info.AuxType = obj.Meta.ProDOS.AuxType
			info.Access = obj.Meta.ProDOS.Access
		}
		if *aux != "" {
			av, err := parseProDOSNum(*aux)
			if err != nil {
				return fmt.Errorf("bad --aux %q", *aux)
			}
			info.AuxType = uint32(av)
		}
		if *access != "" {
			xv, err := parseProDOSNum(*access)
			if err != nil || xv > 0xFFFF {
				return fmt.Errorf("bad --access %q", *access)
			}
			info.Access = uint16(xv)
		}
		fi := obj.Meta.FinderInfo
		macFinder := obj.Meta.HasFinder && !fork.IsProDOSFinder(fi) &&
			!(fork.IsBlank(fi.Type()) && fork.IsBlank(fi.Creator()))
		if macFinder && !*force {
			return fmt.Errorf("%s: has Mac Finder info %s/%s; use --force to replace it with a pdos mapping",
				p, quoteCode(fi.Type()), quoteCode(fi.Creator()))
		}
		newFI := fork.ApplyProDOSFinder(fi, info)
		be, style, err := fork.ChooseBackend(p, *backend)
		if err != nil {
			return err
		}
		where := be
		if style != "" {
			where += " (" + style + ")"
		}
		warn := ""
		if !info.FinderVisible() {
			warn = "Finder info cannot show this type or aux type in full"
		}
		if be == fork.BackendAppleDouble && style == fork.StyleDotUnderscore {
			warn = strings.TrimSpace(warn + "; Netatalk xattr mode does not read ProDOS info from a ._ file")
			warn = strings.TrimPrefix(warn, "; ")
		}
		if !*dry {
			if macFinder && *force {
				if err := backupProDOSMeta(p, ""); err != nil {
					return err
				}
			}
			m := fork.Meta{FinderInfo: newFI, HasFinder: true, ProDOS: info, HasProDOS: true}
			if *createdStr != "" || *modifiedStr != "" {
				cr, cerr := parseFlexibleDate(*createdStr)
				if cerr != nil {
					return cerr
				}
				md, merr := parseFlexibleDate(*modifiedStr)
				if merr != nil {
					return merr
				}
				m.Dates = fork.ProDOSDatesToAD(cr, md)
				m.HasDates = true
			}
			if err := fork.StoreMeta(p, be, style, m); err != nil {
				return err
			}
		}
		verb := "set"
		if *dry {
			verb = "would set"
		}
		if *asJSON {
			results = append(results, map[string]any{
				"path": p, "action": verb, "prodos": info.String(),
				"finder_type": code(newFI.Type()), "finder_creator": code(newFI.Creator()),
				"backend": where, "warning": warn, "dry_run": *dry,
			})
			return nil
		}
		fmt.Fprintf(stdout, "%s %s: %s, finder %s/%s [%s]\n", verb, p, info.String(),
			quoteCode(newFI.Type()), quoteCode(newFI.Creator()), where)
		if warn != "" {
			fmt.Fprintf(stdout, "  warning: %s\n", warn)
		}
		return nil
	})
	if *asJSON {
		if results == nil {
			results = []map[string]any{}
		}
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	}
	return werr
}

// backupProDOSMeta saves the metadata of path before a repair changes it.
func backupProDOSMeta(path, backupDir string) error {
	dir := backupDir
	if dir == "" {
		dir = filepath.Join(filepath.Dir(path), ".resfork-prodos-backup")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	stamp := time.Now().Format("20060102-150405")
	base := filepath.Base(path)
	saved := false
	if b, ok, err := fork.RawMetadataXattr(path); err == nil && ok {
		if err := os.WriteFile(filepath.Join(dir, base+"."+stamp+".Metadata"), b, 0o644); err != nil {
			return err
		}
		saved = true
	}
	if names, err := fork.ListXattrs(path); err == nil {
		for _, n := range names {
			if n == fork.XattrProDOS {
				if b, ok, err := fork.ReadProDOSXattr(path); err == nil && ok {
					if err := os.WriteFile(filepath.Join(dir, base+"."+stamp+".ProDOSInfo"), b, 0o644); err != nil {
						return err
					}
					saved = true
				}
			}
		}
	}
	if sp, _, ok := fork.FindSidecar(path); ok {
		b, err := os.ReadFile(sp)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, base+"."+stamp+".sidecar"), b, 0o644); err != nil {
			return err
		}
		saved = true
	}
	_ = saved
	return nil
}
