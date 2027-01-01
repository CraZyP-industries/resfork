package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// sidecarRef is one AppleDouble sidecar found on disk.
type sidecarRef struct {
	Path   string // sidecar path
	Target string // the file or directory it describes
	Style  string
	IsDir  bool // target is a directory (.Parent or ._dir)
}

// findSidecars lists sidecars under root (recursively if recursive).
func findSidecars(root string, recursive bool, from string) ([]sidecarRef, error) {
	var refs []sidecarRef
	visitDir := func(dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "._") && len(name) > 2 && e.Type().IsRegular() &&
				(from == "auto" || from == fork.StyleDotUnderscore) {
				target := filepath.Join(dir, name[2:])
				st, err := os.Stat(target)
				refs = append(refs, sidecarRef{Path: filepath.Join(dir, name), Target: target,
					Style: fork.StyleDotUnderscore, IsDir: err == nil && st.IsDir()})
			}
			if name == ".AppleDouble" && e.IsDir() && (from == "auto" || from == fork.StyleAppleDouble) {
				adDir := filepath.Join(dir, name)
				subs, err := os.ReadDir(adDir)
				if err != nil {
					return err
				}
				for _, s := range subs {
					if !s.Type().IsRegular() {
						continue
					}
					if s.Name() == ".Parent" {
						refs = append(refs, sidecarRef{Path: filepath.Join(adDir, ".Parent"), Target: dir,
							Style: fork.StyleAppleDouble, IsDir: true})
						continue
					}
					target := filepath.Join(dir, s.Name())
					st, err := os.Stat(target)
					refs = append(refs, sidecarRef{Path: filepath.Join(adDir, s.Name()), Target: target,
						Style: fork.StyleAppleDouble, IsDir: err == nil && st.IsDir()})
				}
			}
		}
		return nil
	}
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s: not a directory", root)
	}
	if !recursive {
		return refs, visitDir(root)
	}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if (d.Name() == ".AppleDouble" || d.Name() == ".resfork-prodos-backup") && path != root {
			return filepath.SkipDir
		}
		return visitDir(path)
	})
	return refs, err
}

func cmdMigrate(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("migrate", stderr)
	from := fs.String("from", "auto", "source: auto, appledouble (.AppleDouble/), or dotunderscore (._*)")
	to := fs.String("to", "xattr", "destination: xattr or appledouble")
	cleanup := fs.Bool("cleanup", false, "remove source sidecars after a successful migration")
	dry := fs.Bool("dry-run", false, "show what would be migrated")
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	fs.BoolVar(rec, "recursive", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("migrate needs a directory")
	}
	switch *from {
	case "auto", fork.StyleAppleDouble, fork.StyleDotUnderscore:
	default:
		return fmt.Errorf("bad --from %q", *from)
	}
	toStyle := ""
	switch *to {
	case fork.BackendXattr:
	case fork.BackendAppleDouble:
		toStyle = fork.StyleAppleDouble
	case fork.StyleDotUnderscore:
		toStyle = fork.StyleDotUnderscore
	default:
		return fmt.Errorf("bad --to %q", *to)
	}
	var errs []error
	var results []migrateResult
	note := func(r migrateResult) { results = append(results, r) }
	for _, root := range paths {
		refs, err := findSidecars(root, *rec, *from)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		sort.Slice(refs, func(i, j int) bool { return refs[i].Path < refs[j].Path })
		migratedDirs := map[string]bool{}
		for _, r := range refs {
			if _, err := os.Lstat(r.Target); err != nil {
				if *asJSON {
					note(migrateResult{Sidecar: r.Path, Target: r.Target, Action: "skipped", Reason: "orphan: no matching file", DryRun: *dry})
				} else {
					fmt.Fprintf(stdout, "skip orphan %s (no matching file %s)\n", r.Path, r.Target)
				}
				continue
			}
			ad, err := fork.ReadSidecar(r.Path)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			m := fork.Meta{}
			if fi, ok := ad.FinderInfo(); ok {
				m.FinderInfo = fi
				m.HasFinder = true
			}
			if dt, ok := ad.Dates(); ok {
				m.Dates = dt
				m.HasDates = true
			}
			if rs, ok := ad.Get(fork.IDResourceFork); ok && len(rs) > 0 {
				m.ResourceFork = rs
				m.HasResource = true
			}
			if d, ok := ad.Get(fork.IDProDOSInfo); ok {
				m.ProDOSRaw = d
				if p, derr := fork.DecodeProDOSInfo(d); derr == nil {
					// Skip the all-zero placeholder entry that Netatalk reserves.
					if p != (fork.ProDOSInfo{}) {
						m.ProDOS = p
						m.HasProDOS = true
					} else {
						m.ProDOSRaw = nil
					}
				} else {
					m.ProDOSInvalid = true
				}
			}
			if !m.HasFinder && !m.HasResource && !m.HasProDOS && !m.ProDOSInvalid {
				if *asJSON {
					note(migrateResult{Sidecar: r.Path, Target: r.Target, Action: "skipped", Reason: "no Finder info, resource fork, or ProDOS info", DryRun: *dry})
				} else {
					fmt.Fprintf(stdout, "skip %s: no Finder info, resource fork, or ProDOS info\n", r.Path)
				}
				continue
			}
			dest := *to
			if toStyle != "" {
				dest = toStyle
			}
			if toStyle != "" && toStyle == r.Style {
				if *asJSON {
					note(migrateResult{Sidecar: r.Path, Target: r.Target, Action: "skipped", Reason: "already " + r.Style, DryRun: *dry})
				} else {
					fmt.Fprintf(stdout, "skip %s: already %s\n", r.Path, r.Style)
				}
				continue
			}
			if *dry {
				if *asJSON {
					note(migrateResult{Sidecar: r.Path, Target: r.Target, Action: "would_migrate", Backend: dest,
						Type: code(m.FinderInfo.Type()), Creator: code(m.FinderInfo.Creator()), ResourceForkSize: len(m.ResourceFork), DryRun: true})
					continue
				}
				fmt.Fprintf(stdout, "would migrate %s -> %s [%s] (type %s creator %s, resource %d bytes)\n",
					r.Path, r.Target, dest, code(m.FinderInfo.Type()), code(m.FinderInfo.Creator()), len(m.ResourceFork))
				continue
			}
			be := fork.BackendXattr
			if toStyle != "" {
				be = fork.BackendAppleDouble
			}
			if err := fork.StoreMeta(r.Target, be, toStyle, m); err != nil {
				errs = append(errs, err)
				continue
			}
			if *asJSON {
				note(migrateResult{Sidecar: r.Path, Target: r.Target, Action: "migrated", Backend: dest,
					Type: code(m.FinderInfo.Type()), Creator: code(m.FinderInfo.Creator()), ResourceForkSize: len(m.ResourceFork)})
			} else {
				fmt.Fprintf(stdout, "migrated %s -> %s [%s] (type %s creator %s, resource %d bytes)\n",
					r.Path, r.Target, dest, code(m.FinderInfo.Type()), code(m.FinderInfo.Creator()), len(m.ResourceFork))
			}
			if *cleanup {
				if m.HasProDOS || m.ProDOSInvalid {
					rec, rerr := fork.ReadProDOSRecord(r.Target)
					if rerr != nil || !(rec.Found || rec.Invalid) || string(rec.Raw) != string(m.ProDOSRaw) {
						errs = append(errs, fmt.Errorf("%s: ProDOS info was not verified at %s; source sidecar kept", r.Path, r.Target))
						continue
					}
				}
				if err := os.Remove(r.Path); err != nil {
					errs = append(errs, err)
					continue
				}
				if r.Style == fork.StyleAppleDouble {
					migratedDirs[filepath.Dir(r.Path)] = true
				}
			}
		}
		for d := range migratedDirs {
			left, err := os.ReadDir(d)
			if err != nil {
				continue
			}
			onlyParent := true
			for _, e := range left {
				if e.Name() != ".Parent" {
					onlyParent = false
				}
			}
			if len(left) == 0 || onlyParent {
				// Keep .Parent (directory metadata) unless it was migrated too.
				if len(left) == 0 {
					_ = os.Remove(d)
				}
			}
		}
	}
	if *asJSON {
		if results == nil {
			results = []migrateResult{}
		}
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	}
	return errors.Join(errs...)
}

type migrateResult struct {
	Sidecar          string `json:"sidecar"`
	Target           string `json:"target"`
	Action           string `json:"action"`
	Backend          string `json:"backend,omitempty"`
	Type             string `json:"type,omitempty"`
	Creator          string `json:"creator,omitempty"`
	ResourceForkSize int    `json:"resource_fork_size"`
	Reason           string `json:"reason,omitempty"`
	DryRun           bool   `json:"dry_run"`
}

// ---------- audit ----------

type auditIssue struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Detail string `json:"detail,omitempty"`
}

type auditReport struct {
	Root         string         `json:"root"`
	FilesScanned int            `json:"files_scanned"`
	DirsScanned  int            `json:"dirs_scanned"`
	IssueCount   int            `json:"issue_count"`
	Counts       map[string]int `json:"counts"`
	Issues       []auditIssue   `json:"issues"`
}

func cmdAudit(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("audit", stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	rec := fs.Bool("r", false, "recurse into directories")
	fs.BoolVar(rec, "recursive", false, "recurse into directories")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("audit needs a directory")
	}
	var errs []error
	for _, root := range paths {
		rep, err := auditDir(root, *rec)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if *asJSON {
			if err := writeJSON(stdout, rep); err != nil {
				return err
			}
			continue
		}
		fmt.Fprintf(stdout, "%s: %d files, %d directories, %d issues\n", root, rep.FilesScanned, rep.DirsScanned, rep.IssueCount)
		for _, is := range rep.Issues {
			if is.Detail != "" {
				fmt.Fprintf(stdout, "  %-24s %s (%s)\n", is.Kind, is.Path, is.Detail)
			} else {
				fmt.Fprintf(stdout, "  %-24s %s\n", is.Kind, is.Path)
			}
		}
	}
	return errors.Join(errs...)
}

func auditDir(root string, recursive bool) (*auditReport, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s: not a directory", root)
	}
	rep := &auditReport{Root: root, Counts: map[string]int{}, Issues: []auditIssue{}}
	add := func(path, kind, detail string) {
		rep.Issues = append(rep.Issues, auditIssue{Path: path, Kind: kind, Detail: detail})
		rep.Counts[kind]++
	}

	var dirs []string
	if !recursive {
		dirs = []string{root}
	} else {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if (d.Name() == ".AppleDouble" || d.Name() == ".resfork-prodos-backup") && path != root {
					return filepath.SkipDir
				}
				dirs = append(dirs, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	for _, dir := range dirs {
		rep.DirsScanned++
		entries, err := os.ReadDir(dir)
		if err != nil {
			add(dir, "unreadable", err.Error())
			continue
		}
		names := map[string]bool{}
		for _, e := range entries {
			names[e.Name()] = true
		}
		for _, e := range entries {
			name := e.Name()
			p := filepath.Join(dir, name)
			if !utf8.ValidString(name) {
				add(p, "encoding", "file name is not valid UTF-8")
			} else if strings.ContainsAny(name, "\r\n") {
				add(p, "encoding", "file name contains a line break")
			}
			// Sidecars: check for orphans and corruption.
			if strings.HasPrefix(name, "._") && len(name) > 2 && e.Type().IsRegular() {
				if _, err := fork.ReadSidecar(p); err != nil {
					add(p, "corrupt_appledouble", err.Error())
				}
				if !names[name[2:]] {
					add(p, "orphaned_sidecar", "no matching file "+name[2:])
				}
				continue
			}
			if name == ".AppleDouble" && e.IsDir() {
				subs, err := os.ReadDir(p)
				if err != nil {
					add(p, "unreadable", err.Error())
					continue
				}
				for _, s := range subs {
					sp := filepath.Join(p, s.Name())
					if !s.Type().IsRegular() {
						continue
					}
					if _, err := fork.ReadSidecar(sp); err != nil {
						add(sp, "corrupt_appledouble", err.Error())
					}
					if s.Name() != ".Parent" && !names[s.Name()] {
						add(sp, "orphaned_sidecar", "no matching file "+s.Name())
					}
					if !utf8.ValidString(s.Name()) {
						add(sp, "encoding", "file name is not valid UTF-8")
					}
				}
				continue
			}
			if !e.Type().IsRegular() && !e.IsDir() {
				continue
			}
			if e.Type().IsRegular() {
				rep.FilesScanned++
			}
			if e.Type().IsRegular() {
				if head, herr := readHead(p, 8192); herr == nil {
					if kind := containerKind(p, head); kind != "" && kind != "appledouble" {
						rep.FilesScanned++
						if _, err := loadAny(p); err != nil {
							add(p, "corrupt_container", err.Error())
						}
						continue
					}
				}
			}
			obj, err := fork.Load(p)
			if err != nil {
				if errors.Is(err, fork.ErrCorrupt) || errors.Is(err, fork.ErrNotAppleDouble) ||
					strings.Contains(err.Error(), "AppleDouble") || strings.Contains(err.Error(), "appledouble") {
					add(p, "corrupt_appledouble", err.Error())
				} else {
					add(p, "unreadable", err.Error())
				}
				continue
			}
			if obj.Meta.HasResource && len(obj.Meta.ResourceFork) == 0 {
				add(p, "zero_byte_resource_fork", "resource fork xattr is empty")
			}
			if obj.Backend == fork.BackendAppleDouble && obj.SidecarPath != "" {
				if ad, err := fork.ReadSidecar(obj.SidecarPath); err == nil {
					if rs, ok := ad.Get(fork.IDResourceFork); ok && len(rs) == 0 {
						add(p, "zero_byte_resource_fork", "sidecar resource fork entry is empty")
					}
				}
			}
			if e.Type().IsRegular() {
				if kind, detail := checkProDOS(p, obj); kind != "" {
					add(p, kind, detail)
				}
				appleII := obj.Meta.HasProDOS || obj.Meta.ProDOSInvalid || (obj.Meta.HasFinder && fork.IsProDOSFinder(obj.Meta.FinderInfo))
				if appleII {
					// Apple II files are covered by the ProDOS checks.
				} else if !obj.Meta.HasFinder {
					add(p, "missing_type_creator", "no Finder info")
				} else if fork.IsBlank(obj.Meta.FinderInfo.Type()) || fork.IsBlank(obj.Meta.FinderInfo.Creator()) {
					add(p, "missing_type_creator", fmt.Sprintf("type %s creator %s",
						quoteCode(obj.Meta.FinderInfo.Type()), quoteCode(obj.Meta.FinderInfo.Creator())))
				}
			}
			// Both xattr and sidecar present: possible divergence.
			if obj.Backend == fork.BackendXattr {
				if sp, _, ok := fork.FindSidecar(p); ok {
					add(sp, "duplicate_metadata", "file also has Netatalk/Samba xattrs")
				}
			}
		}
	}
	sort.SliceStable(rep.Issues, func(i, j int) bool {
		if rep.Issues[i].Path != rep.Issues[j].Path {
			return rep.Issues[i].Path < rep.Issues[j].Path
		}
		return rep.Issues[i].Kind < rep.Issues[j].Kind
	})
	rep.IssueCount = len(rep.Issues)
	return rep, nil
}
