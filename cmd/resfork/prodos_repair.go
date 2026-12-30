package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

type prodosRepairItem struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Detail  string `json:"detail,omitempty"`
	Action  string `json:"action"`
	Applied bool   `json:"applied"`
	DryRun  bool   `json:"dry_run"`
}

// checkProDOS returns the mismatch kind for one file, or "" if nothing to report.
func checkProDOS(path string, obj *fork.Object) (kind, detail string) {
	m := obj.Meta
	pdos := m.HasFinder && fork.IsProDOSFinder(m.FinderInfo)
	if m.ProDOSInvalid {
		return "prodos_invalid_record", fmt.Sprintf("ProDOS record in %s is %d bytes, want 8", m.ProDOSSource, len(m.ProDOSRaw))
	}
	switch {
	case m.HasProDOS && !m.HasFinder:
		return "prodos_record_only", "ProDOS record " + m.ProDOS.String() + " but no Finder info"
	case m.HasProDOS && !pdos && (fork.IsBlank(m.FinderInfo.Type()) || fork.IsBlank(m.FinderInfo.Creator())):
		return "prodos_record_only", "ProDOS record " + m.ProDOS.String() + " but Finder info is blank"
	case m.HasProDOS && pdos:
		if fork.FinderMatchesProDOS(m.FinderInfo, m.ProDOS) {
			if !m.ProDOS.FinderVisible() {
				return "prodos_extended_value", "record " + m.ProDOS.String() + " cannot be shown in full by Finder info"
			}
			return "", ""
		}
		ft, fa, _ := fork.ProDOSFromFinder(m.FinderInfo)
		return "prodos_mismatch", fmt.Sprintf("Finder info says type $%02X aux $%04X, ProDOS record says %s", ft, fa, m.ProDOS.String())
	case m.HasProDOS && m.HasFinder && !pdos:
		return "prodos_mac_conflict", fmt.Sprintf("Mac Finder info %s/%s beside ProDOS record %s",
			quoteCode(m.FinderInfo.Type()), quoteCode(m.FinderInfo.Creator()), m.ProDOS.String())
	case !m.HasProDOS && pdos:
		return "prodos_finder_only", fmt.Sprintf("pdos Finder info %s/%s but no ProDOS record",
			quoteCode(m.FinderInfo.Type()), quoteCode(m.FinderInfo.Creator()))
	}
	if m.HasProDOS && !m.ProDOS.FinderVisible() {
		return "prodos_extended_value", "record " + m.ProDOS.String() + " cannot be shown in full by Finder info"
	}
	return "", ""
}

func cmdProDOSRepair(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("prodos repair", stderr)
	apply := fs.Bool("apply", false, "write the repairs (default is a dry run)")
	prefer := fs.String("prefer", "finder", "when Finder info and the ProDOS record differ: finder or record")
	backupDir := fs.String("backup-dir", "", "where to save metadata backups (default: .resfork-prodos-backup next to each file)")
	backend := fs.String("backend", "auto", "where to store: auto, xattr, appledouble, dotunderscore")
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	fs.BoolVar(rec, "recursive", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("prodos repair needs a directory")
	}
	if *prefer != "finder" && *prefer != "record" {
		return fmt.Errorf("bad --prefer %q (want finder or record)", *prefer)
	}
	var items []prodosRepairItem
	var errs []error
	werr := walk(paths, *rec || true, func(p string) error {
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if st.IsDir() {
			return nil
		}
		if filepath.Base(filepath.Dir(p)) == ".resfork-prodos-backup" {
			return nil
		}
		obj, err := fork.Load(p)
		if err != nil {
			return err
		}
		kind, detail := checkProDOS(p, obj)
		if kind == "" {
			return nil
		}
		it := prodosRepairItem{Path: p, Kind: kind, Detail: detail, DryRun: !*apply, Action: "report"}
		m := obj.Meta
		var write *fork.Meta
		switch kind {
		case "prodos_record_only":
			fi := fork.ApplyProDOSFinder(m.FinderInfo, m.ProDOS)
			write = &fork.Meta{FinderInfo: fi, HasFinder: true}
			it.Action = "add matching pdos Finder info " + quoteCode(fi.Type()) + "/'pdos'"
		case "prodos_finder_only":
			t, aux, _ := fork.ProDOSFromFinder(m.FinderInfo)
			info := fork.ProDOSInfo{Access: fork.DefaultProDOSAccess, FileType: t, AuxType: uint32(aux)}
			write = &fork.Meta{ProDOS: info, HasProDOS: true}
			it.Action = "add ProDOS record " + info.String()
		case "prodos_mismatch":
			if *prefer == "finder" {
				t, aux, _ := fork.ProDOSFromFinder(m.FinderInfo)
				info := m.ProDOS
				info.FileType = t
				info.AuxType = uint32(aux)
				write = &fork.Meta{ProDOS: info, HasProDOS: true}
				it.Action = "update ProDOS record to match Finder info: " + info.String()
			} else {
				fi := fork.ApplyProDOSFinder(m.FinderInfo, m.ProDOS)
				write = &fork.Meta{FinderInfo: fi, HasFinder: true}
				it.Action = "update Finder info to match ProDOS record: " + quoteCode(fi.Type()) + "/'pdos'"
			}
		case "prodos_mac_conflict":
			it.Action = "leave unchanged"
		case "prodos_invalid_record":
			it.Action = "leave unchanged; original bytes kept"
		case "prodos_extended_value":
			it.Action = "leave unchanged; full value stays in the ProDOS record"
		}
		if write != nil && *apply {
			if err := backupProDOSMeta(p, *backupDir); err != nil {
				errs = append(errs, err)
				it.Action = "backup failed: " + err.Error()
				items = append(items, it)
				return nil
			}
			be, style, err := fork.ChooseBackend(p, *backend)
			if err == nil {
				err = fork.StoreMeta(p, be, style, *write)
			}
			if err != nil {
				errs = append(errs, err)
				it.Action = "error: " + err.Error()
			} else {
				it.Applied = true
			}
		} else if write != nil {
			it.Action = "would " + it.Action
		}
		items = append(items, it)
		return nil
	})
	sort.SliceStable(items, func(i, j int) bool { return items[i].Path < items[j].Path })
	if *asJSON {
		if items == nil {
			items = []prodosRepairItem{}
		}
		if err := writeJSON(stdout, items); err != nil {
			return err
		}
	} else {
		mode := "dry run"
		if *apply {
			mode = "apply"
		}
		fmt.Fprintf(stdout, "prodos repair (%s): %d item(s)\n", mode, len(items))
		for _, it := range items {
			fmt.Fprintf(stdout, "  %-24s %s: %s -> %s\n", it.Kind, it.Path, it.Detail, it.Action)
		}
	}
	return errors.Join(append(errs, werr)...)
}
