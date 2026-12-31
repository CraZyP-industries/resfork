package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/hfs"
	"github.com/CraZyP-industries/resfork/internal/rsrc"
)

var customIconRsrcTypes = []string{"icns", "ICN#", "icl8", "icl4", "ics#", "ics8", "ics4"}

func hasCustomIconResource(rf *rsrc.Fork) bool {
	if rf == nil {
		return false
	}
	for _, typ := range customIconRsrcTypes {
		if _, ok := rf.Find(typ, -16455); ok {
			return true
		}
	}
	return false
}

func isDesktopDBName(base string) bool {
	return base == "Desktop DB" || base == "Desktop DF"
}

type fixIconsOptions struct {
	Recursive      bool
	DryRun         bool
	StripDesktopDB bool
	Backend        string
	RelPath        func(string) string
}

type fixIconResult struct {
	Path     string   `json:"path"`
	IsDir    bool     `json:"is_dir,omitempty"`
	Action   string   `json:"action"`
	OldFlags string   `json:"old_flags,omitempty"`
	NewFlags string   `json:"new_flags,omitempty"`
	Changes  []string `json:"changes,omitempty"`
	Backend  string   `json:"backend,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

type fixIconsSummary struct {
	DryRun         bool            `json:"dry_run"`
	StripDesktopDB bool            `json:"strip_desktop_db"`
	Scanned        int             `json:"scanned"`
	Changed        int             `json:"changed"`
	Deleted        int             `json:"deleted"`
	Results        []fixIconResult `json:"results"`
}

func (o fixIconsOptions) dispPath(p string) string {
	if o.RelPath != nil {
		return o.RelPath(p)
	}
	return p
}

func runFixIcons(paths []string, opts fixIconsOptions) (fixIconsSummary, error) {
	if opts.Backend == "" {
		opts.Backend = "auto"
	}
	sum := fixIconsSummary{
		DryRun:         opts.DryRun,
		StripDesktopDB: opts.StripDesktopDB,
		Results:        []fixIconResult{},
	}
	seen := map[string]bool{}
	var errs []error

	visitFile := func(p string) {
		clean := filepath.Clean(p)
		if seen[clean] {
			return
		}
		seen[clean] = true
		base := filepath.Base(clean)
		if fork.IsSidecarName(base) {
			return
		}
		sum.Scanned++
		res, changed, err := fixIconFile(clean, opts)
		if err != nil {
			errs = append(errs, err)
			sum.Results = append(sum.Results, fixIconResult{
				Path:   opts.dispPath(clean),
				Action: "error",
				Reason: err.Error(),
			})
			return
		}
		if changed {
			sum.Results = append(sum.Results, res)
			if res.Action == "deleted" || res.Action == "would_delete" {
				sum.Deleted++
			} else {
				sum.Changed++
			}
		}
	}

	visitDir := func(dir string) {
		clean := filepath.Clean(dir)
		if seen[clean] {
			return
		}
		seen[clean] = true
		sum.Scanned++
		res, changed, err := fixIconDir(clean, opts)
		if err != nil {
			errs = append(errs, err)
			sum.Results = append(sum.Results, fixIconResult{
				Path:   opts.dispPath(clean),
				IsDir:  true,
				Action: "error",
				Reason: err.Error(),
			})
		} else if changed {
			sum.Results = append(sum.Results, res)
			sum.Changed++
		}
		// Ensure Icon\r inside this folder is also checked even in non-recursive mode.
		iconPath := filepath.Join(clean, "Icon\r")
		if st, serr := os.Stat(iconPath); serr == nil && st.Mode().IsRegular() {
			visitFile(iconPath)
		}
	}

	for _, p := range paths {
		st, err := os.Lstat(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !st.IsDir() {
			visitFile(p)
			continue
		}
		if !opts.Recursive {
			visitDir(p)
			des, rerr := os.ReadDir(p)
			if rerr != nil {
				errs = append(errs, rerr)
				continue
			}
			for _, de := range des {
				if de.IsDir() || fork.IsSidecarName(de.Name()) {
					continue
				}
				if de.Type().IsRegular() {
					visitFile(filepath.Join(p, de.Name()))
				}
			}
			continue
		}
		werr := filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				errs = append(errs, err)
				return nil
			}
			if d.IsDir() {
				if d.Name() == ".AppleDouble" {
					return filepath.SkipDir
				}
				visitDir(path)
				return nil
			}
			if d.Type().IsRegular() {
				visitFile(path)
			}
			return nil
		})
		if werr != nil {
			errs = append(errs, werr)
		}
	}

	return sum, errors.Join(errs...)
}

func fixIconFile(p string, opts fixIconsOptions) (fixIconResult, bool, error) {
	base := filepath.Base(p)
	if opts.StripDesktopDB && isDesktopDBName(base) {
		act := "deleted"
		if opts.DryRun {
			act = "would_delete"
		} else {
			if err := os.Remove(p); err != nil {
				return fixIconResult{}, false, err
			}
			if sp, _, ok := fork.FindSidecar(p); ok {
				_ = os.Remove(sp)
			}
		}
		return fixIconResult{
			Path:    opts.dispPath(p),
			Action:  act,
			Changes: []string{"strip stale Desktop Database"},
			Reason:  "stale Desktop Database file",
		}, true, nil
	}

	obj, err := fork.Load(p)
	if err != nil {
		return fixIconResult{}, false, err
	}
	fi := obj.Meta.FinderInfo
	oldFlags := fi.Flags()
	var changes []string

	if base == "Icon\r" {
		if !fi.HasFlag(fork.FlagIsInvisible) {
			fi.SetFlag(fork.FlagIsInvisible, true)
			changes = append(changes, "set Invisible on Icon\\r")
		}
	}

	if len(obj.Meta.ResourceFork) > 0 {
		rf, perr := rsrc.Parse(obj.Meta.ResourceFork)
		if perr == nil {
			if len(rf.ByType("BNDL")) > 0 {
				if !fi.HasFlag(fork.FlagHasBundle) {
					fi.SetFlag(fork.FlagHasBundle, true)
					changes = append(changes, "set HasBundle (BNDL present)")
				}
				if fi.HasFlag(fork.FlagHasBeenInited) {
					fi.SetFlag(fork.FlagHasBeenInited, false)
					changes = append(changes, "clear Inited (BNDL present)")
				}
			}
			hasCustom := hasCustomIconResource(rf)
			if hasCustom && !fi.HasFlag(fork.FlagHasCustomIcon) {
				fi.SetFlag(fork.FlagHasCustomIcon, true)
				changes = append(changes, "set HasCustomIcon (-16455 resource present)")
			} else if !hasCustom && fi.HasFlag(fork.FlagHasCustomIcon) {
				fi.SetFlag(fork.FlagHasCustomIcon, false)
				changes = append(changes, "clear HasCustomIcon (no -16455 resource)")
			}
		}
	} else if fi.HasFlag(fork.FlagHasCustomIcon) {
		fi.SetFlag(fork.FlagHasCustomIcon, false)
		changes = append(changes, "clear HasCustomIcon (no resource fork)")
	}

	if len(changes) == 0 {
		return fixIconResult{}, false, nil
	}

	be, style, err := fork.ChooseBackend(p, opts.Backend)
	if err != nil {
		return fixIconResult{}, false, err
	}
	act := "fixed"
	if opts.DryRun {
		act = "would_fix"
	} else {
		if err := fork.StoreMeta(p, be, style, fork.Meta{FinderInfo: fi, HasFinder: true}); err != nil {
			return fixIconResult{}, false, err
		}
	}
	return fixIconResult{
		Path:     opts.dispPath(p),
		Action:   act,
		OldFlags: fmt.Sprintf("0x%04x", oldFlags),
		NewFlags: fmt.Sprintf("0x%04x", fi.Flags()),
		Changes:  changes,
		Backend:  be,
	}, true, nil
}

func fixIconDir(dir string, opts fixIconsOptions) (fixIconResult, bool, error) {
	iconPath := filepath.Join(dir, "Icon\r")
	hasIcon := false
	if st, err := os.Stat(iconPath); err == nil && st.Mode().IsRegular() {
		hasIcon = true
	}

	obj, err := fork.Load(dir)
	if err != nil {
		return fixIconResult{}, false, err
	}
	fi := obj.Meta.FinderInfo
	oldFlags := fi.Flags()
	var changes []string

	if hasIcon {
		if !fi.HasFlag(fork.FlagHasCustomIcon) {
			fi.SetFlag(fork.FlagHasCustomIcon, true)
			changes = append(changes, "set HasCustomIcon (Icon\\r present)")
		}
	} else if obj.Meta.HasFinder && fi.HasFlag(fork.FlagHasCustomIcon) {
		fi.SetFlag(fork.FlagHasCustomIcon, false)
		changes = append(changes, "clear HasCustomIcon (no Icon\\r file)")
	}

	if len(changes) == 0 {
		return fixIconResult{}, false, nil
	}

	be, style, err := fork.ChooseBackend(dir, opts.Backend)
	if err != nil {
		return fixIconResult{}, false, err
	}
	act := "fixed"
	if opts.DryRun {
		act = "would_fix"
	} else {
		if err := fork.StoreMeta(dir, be, style, fork.Meta{FinderInfo: fi, HasFinder: true}); err != nil {
			return fixIconResult{}, false, err
		}
	}
	return fixIconResult{
		Path:     opts.dispPath(dir),
		IsDir:    true,
		Action:   act,
		OldFlags: fmt.Sprintf("0x%04x", oldFlags),
		NewFlags: fmt.Sprintf("0x%04x", fi.Flags()),
		Changes:  changes,
		Backend:  be,
	}, true, nil
}

// ---------- CLI: fix-icons ----------

func cmdFixIcons(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("fix-icons", stderr)
	dry := fs.Bool("dry-run", false, "show changes without writing")
	rec := fs.Bool("r", false, "recurse into directories")
	fs.BoolVar(rec, "recursive", false, "recurse into directories")
	stripDB := fs.Bool("strip-desktop-db", false, "delete stale Desktop DB and Desktop DF files")
	backend := fs.String("backend", "auto", "where to store: auto, xattr, appledouble, dotunderscore")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("fix-icons needs at least one path")
	}
	sum, runErr := runFixIcons(paths, fixIconsOptions{
		Recursive:      *rec,
		DryRun:         *dry,
		StripDesktopDB: *stripDB,
		Backend:        *backend,
	})
	if *asJSON {
		if jerr := writeJSON(stdout, sum); jerr != nil {
			return jerr
		}
		return runErr
	}
	for _, r := range sum.Results {
		if r.Action == "error" {
			fmt.Fprintf(stdout, "error %s: %s\n", r.Path, r.Reason)
			continue
		}
		if r.Action == "deleted" || r.Action == "would_delete" {
			fmt.Fprintf(stdout, "%s %s (%s)\n", r.Action, r.Path, strings.Join(r.Changes, "; "))
			continue
		}
		fmt.Fprintf(stdout, "%s %s: %s -> %s (%s)\n", r.Action, r.Path, r.OldFlags, r.NewFlags, strings.Join(r.Changes, "; "))
	}
	if len(sum.Results) == 0 {
		fmt.Fprintf(stdout, "no icon issues found (%d scanned)\n", sum.Scanned)
	}
	return runErr
}

// ---------- CLI: set-flags ----------

type flagUpdate struct {
	HasLabel      bool
	Label         int
	HasBundle     *bool
	HasCustomIcon *bool
	Invisible     *bool
	Stationery    *bool
	Inited        *bool
}

func (u flagUpdate) empty() bool {
	return !u.HasLabel && u.HasBundle == nil && u.HasCustomIcon == nil && u.Invisible == nil && u.Stationery == nil && u.Inited == nil
}

func (u flagUpdate) apply(fi *fork.FinderInfo) {
	if u.HasLabel {
		fi.SetLabel(u.Label)
	}
	if u.HasBundle != nil {
		fi.SetFlag(fork.FlagHasBundle, *u.HasBundle)
	}
	if u.HasCustomIcon != nil {
		fi.SetFlag(fork.FlagHasCustomIcon, *u.HasCustomIcon)
	}
	if u.Invisible != nil {
		fi.SetFlag(fork.FlagIsInvisible, *u.Invisible)
	}
	if u.Stationery != nil {
		fi.SetFlag(fork.FlagIsStationery, *u.Stationery)
	}
	if u.Inited != nil {
		fi.SetFlag(fork.FlagHasBeenInited, *u.Inited)
	}
}

type setFlagsResult struct {
	Path          string `json:"path"`
	FinderFlags   string `json:"finder_flags"`
	Label         int    `json:"label"`
	LabelName     string `json:"label_name"`
	HasBundle     bool   `json:"has_bundle"`
	HasCustomIcon bool   `json:"has_custom_icon"`
	Invisible     bool   `json:"invisible"`
	Stationery    bool   `json:"stationery"`
	Inited        bool   `json:"inited"`
	Backend       string `json:"backend"`
	SidecarStyle  string `json:"sidecar_style,omitempty"`
	DryRun        bool   `json:"dry_run,omitempty"`
}

func parseOptBool(name, raw string) (*bool, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	v, err := parseBool(raw)
	if err != nil {
		return nil, fmt.Errorf("--%s: %w", name, err)
	}
	return &v, nil
}

func cmdSetFlags(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("set-flags", stderr)
	labelStr := fs.String("label", "", "Classic Mac Finder label (0..7 or none, gray, green, purple, blue, yellow, red, orange)")
	hasBundleStr := fs.String("has-bundle", "", "set HasBundle flag (true|false)")
	hasCustomStr := fs.String("has-custom-icon", "", "set HasCustomIcon flag (true|false)")
	invisibleStr := fs.String("invisible", "", "set Invisible flag (true|false)")
	stationeryStr := fs.String("stationery", "", "set Stationery flag (true|false)")
	initedStr := fs.String("inited", "", "set Inited flag (true|false)")
	backend := fs.String("backend", "auto", "where to store: auto, xattr, appledouble, dotunderscore")
	dry := fs.Bool("dry-run", false, "show changes without writing")
	rec := fs.Bool("r", false, "recurse into directories")
	fs.BoolVar(rec, "recursive", false, "recurse into directories")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("set-flags needs at least one path")
	}

	var upd flagUpdate
	if strings.TrimSpace(*labelStr) != "" {
		lbl, err := fork.ParseLabel(*labelStr)
		if err != nil {
			return err
		}
		upd.HasLabel = true
		upd.Label = lbl
	}
	if upd.HasBundle, err = parseOptBool("has-bundle", *hasBundleStr); err != nil {
		return err
	}
	if upd.HasCustomIcon, err = parseOptBool("has-custom-icon", *hasCustomStr); err != nil {
		return err
	}
	if upd.Invisible, err = parseOptBool("invisible", *invisibleStr); err != nil {
		return err
	}
	if upd.Stationery, err = parseOptBool("stationery", *stationeryStr); err != nil {
		return err
	}
	if upd.Inited, err = parseOptBool("inited", *initedStr); err != nil {
		return err
	}
	if upd.empty() {
		return errors.New("set-flags needs at least one flag option (--label, --has-bundle, --has-custom-icon, --invisible, --stationery, --inited)")
	}

	var results []setFlagsResult
	werr := walk(paths, *rec, func(p string) error {
		obj, err := fork.Load(p)
		if err != nil {
			return err
		}
		fi := obj.Meta.FinderInfo
		upd.apply(&fi)
		be, style, err := fork.ChooseBackend(p, *backend)
		if err != nil {
			return err
		}
		if !*dry {
			if err := fork.StoreMeta(p, be, style, fork.Meta{FinderInfo: fi, HasFinder: true}); err != nil {
				return err
			}
		}
		dec := fi.DecodedFlags()
		r := setFlagsResult{
			Path:          p,
			FinderFlags:   fmt.Sprintf("0x%04x", fi.Flags()),
			Label:         dec.Label,
			LabelName:     dec.LabelName,
			HasBundle:     dec.HasBundle,
			HasCustomIcon: dec.HasCustomIcon,
			Invisible:     dec.Invisible,
			Stationery:    dec.Stationery,
			Inited:        dec.Inited,
			Backend:       be,
			SidecarStyle:  style,
			DryRun:        *dry,
		}
		if *asJSON {
			results = append(results, r)
			return nil
		}
		prefix := "set"
		if *dry {
			prefix = "would set"
		}
		fmt.Fprintf(stdout, "%s %s: flags %s label=%s(%d) bundle=%v custom_icon=%v invisible=%v stationery=%v inited=%v [%s]\n",
			prefix, p, r.FinderFlags, r.LabelName, r.Label, r.HasBundle, r.HasCustomIcon, r.Invisible, r.Stationery, r.Inited, be)
		return nil
	})
	if *asJSON {
		if results == nil {
			results = []setFlagsResult{}
		}
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	}
	return werr
}

// ---------- HFS fix-icons ----------

type hfsFixIconsResult struct {
	Input      string          `json:"input"`
	Output     string          `json:"output"`
	VolumeName string          `json:"volume_name"`
	Filesystem string          `json:"filesystem,omitempty"`
	Format     string          `json:"format"`
	ImageSize  int64           `json:"image_size"`
	Files      int             `json:"files"`
	Folders    int             `json:"folders"`
	Scanned    int             `json:"scanned"`
	Changed    int             `json:"changed"`
	Deleted    int             `json:"deleted"`
	Results    []fixIconResult `json:"results"`
}

func runHFSFixIcons(inImage, outImage, size, format string, overwrite bool) (hfsFixIconsResult, error) {
	return runHFSFixIconsFS(inImage, outImage, "", size, format, overwrite)
}

func runHFSFixIconsFS(inImage, outImage, fsOpt, size, format string, overwrite bool) (hfsFixIconsResult, error) {
	if format == "" {
		format = hfs.FormatRaw
	}
	if size == "" {
		size = "auto"
	}
	v, err := hfs.Open(inImage)
	if err != nil {
		return hfsFixIconsResult{}, err
	}
	inInfo := v.Info()
	volName := inInfo.VolumeName
	targetFS := strings.ToLower(strings.TrimSpace(fsOpt))
	if targetFS == "" || targetFS == "auto" {
		if (inInfo.Filesystem == hfs.FilesystemHFSPlus || inInfo.Filesystem == hfs.FilesystemHFSX) && format != hfs.FormatDC42 {
			targetFS = hfs.CreateFSHFSPlus
		} else {
			targetFS = hfs.CreateFSHFS
		}
	}
	tmpDir, err := os.MkdirTemp("", "resfork-hfs-fix-icons-*")
	if err != nil {
		v.Close()
		return hfsFixIconsResult{}, err
	}
	defer os.RemoveAll(tmpDir)

	if _, err := v.Extract(tmpDir, fork.StyleDotUnderscore, hfs.ExtractOptions{}); err != nil {
		v.Close()
		return hfsFixIconsResult{}, fmt.Errorf("extract %s: %w", inImage, err)
	}
	v.Close()

	sum, err := runFixIcons([]string{tmpDir}, fixIconsOptions{
		Recursive:      true,
		DryRun:         false,
		StripDesktopDB: true,
		Backend:        fork.StyleDotUnderscore,
		RelPath: func(p string) string {
			rel, rerr := filepath.Rel(tmpDir, p)
			if rerr != nil || rel == "." {
				return ""
			}
			return filepath.ToSlash(rel)
		},
	})
	if err != nil {
		return hfsFixIconsResult{}, err
	}

	cr, err := hfs.Create(tmpDir, outImage, hfs.CreateOptions{
		VolumeName: volName,
		Filesystem: targetFS,
		Size:       size,
		Format:     format,
		Backend:    fork.StyleDotUnderscore,
		Overwrite:  overwrite,
	})
	if err != nil {
		return hfsFixIconsResult{}, fmt.Errorf("repack %s: %w", outImage, err)
	}

	return hfsFixIconsResult{
		Input:      inImage,
		Output:     cr.Output,
		VolumeName: cr.VolumeName,
		Filesystem: cr.Filesystem,
		Format:     cr.Format,
		ImageSize:  cr.ImageSize,
		Files:      cr.Files,
		Folders:    cr.Folders,
		Scanned:    sum.Scanned,
		Changed:    sum.Changed,
		Deleted:    sum.Deleted,
		Results:    sum.Results,
	}, nil
}

func cmdHFSFixIcons(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("hfs fix-icons", stderr)
	fsKind := fs.String("fs", "auto", "output filesystem: auto (preserve source), hfs, or hfs+")
	size := fs.String("size", "auto", "output image size: auto, 400K, 800K, 1440K, 20M, etc.")
	format := fs.String("format", "raw", "output image format: raw (.dsk/.img), dc42 (Disk Copy 4.2), or apm (Apple Partition Map)")
	asJSON := fs.Bool("json", false, "output JSON")
	overwrite := fs.Bool("overwrite", false, "replace the output image if it already exists")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) != 2 {
		return errors.New("hfs fix-icons needs <in-image> and <out-image>")
	}
	res, err := runHFSFixIconsFS(paths[0], paths[1], *fsKind, *size, *format, *overwrite)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "repacked:    %s (%d bytes, %s)\n", res.Output, res.ImageSize, res.Format)
	fmt.Fprintf(stdout, "volume:      %s (%d file(s), %d folder(s))\n", res.VolumeName, res.Files, res.Folders)
	fmt.Fprintf(stdout, "icon fixes:  %d changed, %d desktop DB deleted (%d scanned)\n", res.Changed, res.Deleted, res.Scanned)
	for _, r := range res.Results {
		if r.Action == "deleted" {
			fmt.Fprintf(stdout, "  deleted %s (%s)\n", r.Path, strings.Join(r.Changes, "; "))
		} else {
			fmt.Fprintf(stdout, "  %s %s: %s -> %s (%s)\n", r.Action, r.Path, r.OldFlags, r.NewFlags, strings.Join(r.Changes, "; "))
		}
	}
	return nil
}

// ---------- HTTP API handlers ----------

func (d *daemon) handleFixIcons(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	dry := p.boolean("dry_run")
	rec := p.boolean("recursive")
	stripDB := p.boolean("strip_desktop_db")
	be := strings.TrimSpace(p.str("backend"))
	if be == "" {
		be = d.cfg.Backend
	}

	d.opMu.Lock()
	defer d.opMu.Unlock()
	sum, runErr := runFixIcons([]string{full}, fixIconsOptions{
		Recursive:      rec,
		DryRun:         dry,
		StripDesktopDB: stripDB,
		Backend:        be,
		RelPath:        d.relPath,
	})
	if !dry {
		if d.events != nil { d.events.add("fix-icons", d.relPath(full), fmt.Sprintf("%d fixed, %d deleted", sum.Changed, sum.Deleted), "ok") }
	}
	resp := map[string]any{
		"ok":               runErr == nil,
		"path":             d.relPath(full),
		"dry_run":          sum.DryRun,
		"strip_desktop_db": sum.StripDesktopDB,
		"scanned":          sum.Scanned,
		"changed":          sum.Changed,
		"deleted":          sum.Deleted,
		"results":          sum.Results,
	}
	if runErr != nil {
		resp["error"] = runErr.Error()
	}
	writeAPIJSON(w, http.StatusOK, resp)
}

func paramOptBool(p params, key string) (*bool, error) {
	if !hasKey(p, key) {
		return nil, nil
	}
	switch v := p[key].(type) {
	case bool:
		b := v
		return &b, nil
	case string:
		b, err := parseBool(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		return &b, nil
	default:
		return nil, fmt.Errorf("%s must be a boolean", key)
	}
}

func (d *daemon) handleSetFlags(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	full, err := d.resolve(p.str("path"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	var upd flagUpdate
	if hasKey(p, "label") {
		lbl, err := fork.ParseLabel(p.str("label"))
		if err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
		upd.HasLabel = true
		upd.Label = lbl
	}
	if upd.HasBundle, err = paramOptBool(p, "has_bundle"); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	if upd.HasCustomIcon, err = paramOptBool(p, "has_custom_icon"); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	if upd.Invisible, err = paramOptBool(p, "invisible"); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	if upd.Stationery, err = paramOptBool(p, "stationery"); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	if upd.Inited, err = paramOptBool(p, "inited"); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	if upd.empty() {
		apiError(w, http.StatusBadRequest, errors.New("need at least one flag field (label, has_bundle, has_custom_icon, invisible, stationery, inited)"))
		return
	}

	dry := p.boolean("dry_run")
	wantBe := strings.TrimSpace(p.str("backend"))
	if wantBe == "" {
		wantBe = d.cfg.Backend
	}

	d.opMu.Lock()
	defer d.opMu.Unlock()
	obj, err := fork.Load(full)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	fi := obj.Meta.FinderInfo
	upd.apply(&fi)
	be, style, err := fork.ChooseBackend(full, wantBe)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	if !dry {
		if err := fork.StoreMeta(full, be, style, fork.Meta{FinderInfo: fi, HasFinder: true}); err != nil {
			apiError(w, http.StatusInternalServerError, err)
			return
		}
		if d.events != nil { d.events.add("set-flags", d.relPath(full), fmt.Sprintf("flags=0x%04x label=%s", fi.Flags(), fork.LabelName(fi.Label())), "ok") }
	}
	dec := fi.DecodedFlags()
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"path":            d.relPath(full),
		"finder_flags":    fmt.Sprintf("0x%04x", fi.Flags()),
		"label":           dec.Label,
		"label_name":      dec.LabelName,
		"has_bundle":      dec.HasBundle,
		"has_custom_icon": dec.HasCustomIcon,
		"invisible":       dec.Invisible,
		"stationery":      dec.Stationery,
		"inited":          dec.Inited,
		"backend":         be,
		"sidecar_style":   style,
		"dry_run":         dry,
	})
}

func (d *daemon) handleHFSFixIcons(w http.ResponseWriter, r *http.Request) {
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	inReq := strings.TrimSpace(p.str("path"))
	if inReq == "" {
		apiError(w, http.StatusBadRequest, errors.New("missing image path"))
		return
	}
	inFull, err := d.resolve(inReq)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	st, err := os.Stat(inFull)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	if st.IsDir() {
		apiError(w, http.StatusBadRequest, fmt.Errorf("%s is a directory, not a disk image", d.relPath(inFull)))
		return
	}

	format := strings.ToLower(strings.TrimSpace(p.str("format")))
	if format == "" {
		format = hfs.FormatRaw
	}
	if format != hfs.FormatRaw && format != hfs.FormatDC42 {
		apiError(w, http.StatusBadRequest, fmt.Errorf("unknown format %q (want raw or dc42)", format))
		return
	}
	size := strings.TrimSpace(p.str("size"))
	if size == "" {
		size = "auto"
	}

	ext := ".dsk"
	if format == hfs.FormatDC42 {
		ext = ".dc42"
	}
	outReq := strings.TrimSpace(p.str("out"))
	var outFull string
	if outReq != "" {
		outFull, err = d.resolve(outReq)
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	} else {
		base := strings.TrimSuffix(inFull, filepath.Ext(inFull))
		outFull, err = d.resolve(d.relPath(base + "-fixed" + ext))
		if err != nil {
			apiError(w, statusFor(err), err)
			return
		}
	}
	if !within(d.root, outFull) {
		apiError(w, http.StatusForbidden, errOutsideRoot)
		return
	}
	if outFull == d.root {
		apiError(w, http.StatusBadRequest, errors.New("output path cannot be the share root"))
		return
	}

	d.opMu.Lock()
	defer d.opMu.Unlock()
	res, err := runHFSFixIcons(inFull, outFull, size, format, p.boolean("overwrite") || p.boolean("force"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	res.Input = d.relPath(inFull)
	res.Output = d.relPath(outFull)
	if d.events != nil { d.events.add("hfs-fix-icons", res.Output, fmt.Sprintf("%d fixed, %d deleted", res.Changed, res.Deleted), "ok") }
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"input":       res.Input,
		"output":      res.Output,
		"out":         res.Output,
		"volume_name": res.VolumeName,
		"format":      res.Format,
		"image_size":  res.ImageSize,
		"files":       res.Files,
		"folders":     res.Folders,
		"scanned":     res.Scanned,
		"changed":     res.Changed,
		"deleted":     res.Deleted,
		"results":     res.Results,
	})
}
