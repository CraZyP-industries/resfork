package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/rsrc"
)

const rsrcUsage = `resfork rsrc - inspect Classic Mac OS resource forks

Usage:
  resfork rsrc ls [--backend auto|xattr|appledouble|dotunderscore] [--json] <file>
`

func cmdRsrc(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, rsrcUsage)
		return nil
	}
	switch args[0] {
	case "ls", "list":
		return cmdRsrcLS(args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown subcommand %q (want ls)", args[0])
	}
}

func loadResourceForkBytes(path, backend string) ([]byte, string, error) {
	switch backend {
	case "", "auto":
		l, err := loadAny(path)
		if err != nil {
			return nil, "", err
		}
		if l.file != nil {
			return l.file.ResourceFork, l.Backend, nil
		}
		return l.meta.ResourceFork, l.Backend, nil
	case "xattr":
		m, found, err := fork.ReadXattrMeta(path)
		if err != nil {
			return nil, "", err
		}
		if !found {
			return nil, fork.BackendPlain, nil
		}
		return m.ResourceFork, fork.BackendXattr, nil
	case "appledouble", "dotunderscore":
		var sidecar string
		if backend == "dotunderscore" {
			sidecar = fork.SidecarPathFor(path, fork.StyleDotUnderscore)
		} else {
			if p, _, ok := fork.FindSidecar(path); ok {
				sidecar = p
			} else {
				sidecar = fork.SidecarPathFor(path, fork.StyleAppleDouble)
			}
		}
		if _, err := os.Stat(sidecar); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fork.BackendPlain, nil
			}
			return nil, "", err
		}
		ad, err := fork.ReadSidecar(sidecar)
		if err != nil {
			return nil, "", err
		}
		rf, _ := ad.Get(fork.IDResourceFork)
		return rf, fork.BackendAppleDouble, nil
	default:
		return nil, "", fmt.Errorf("unknown backend %q (want auto, xattr, appledouble, or dotunderscore)", backend)
	}
}

type rsrcLSJSON struct {
	Path            string              `json:"path"`
	Backend         string              `json:"backend"`
	HasResourceFork bool                `json:"has_resource_fork"`
	Size            int                 `json:"size"`
	Inspect         *rsrc.InspectResult `json:"inspect,omitempty"`
}

func cmdRsrcLS(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("rsrc ls", stderr)
	backend := fs.String("backend", "auto", "storage backend: auto, xattr, appledouble, or dotunderscore")
	asJSON := fs.Bool("json", false, "output JSON")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: resfork rsrc ls [--backend ...] [--json] <file>")
	}
	rf, be, err := loadResourceForkBytes(pos[0], *backend)
	if err != nil {
		return err
	}
	if len(rf) == 0 {
		if *asJSON {
			return writeJSON(stdout, rsrcLSJSON{Path: pos[0], Backend: be, HasResourceFork: false, Size: 0})
		}
		fmt.Fprintf(stdout, "%s: no resource fork (%s)\n", pos[0], be)
		return nil
	}
	f, err := rsrc.Parse(rf)
	if err != nil {
		return err
	}
	insp := rsrc.Inspect(f)
	if *asJSON {
		return writeJSON(stdout, rsrcLSJSON{
			Path:            pos[0],
			Backend:         be,
			HasResourceFork: true,
			Size:            len(rf),
			Inspect:         insp,
		})
	}
	fmt.Fprintf(stdout, "%s (%d bytes, %d resources, %s)\n", pos[0], len(rf), insp.Count, be)
	for _, v := range insp.Versions {
		fmt.Fprintf(stdout, "  vers #%d: %d.%d.%d (%s) short=%q long=%q\n", v.ID, v.Major, v.Minor, v.Bugfix, v.Stage, v.Short, v.Long)
	}
	for _, b := range insp.Bundles {
		ft := ""
		if len(b.FileTypes) > 0 {
			ft = " types=[" + strings.Join(b.FileTypes, ", ") + "]"
		}
		fmt.Fprintf(stdout, "  BNDL #%d: owner=%s%s\n", b.ID, b.Owner, ft)
	}
	if len(insp.Icons) > 0 {
		fmt.Fprintf(stdout, "  icons: %d rendered (ICN#/ics#/icl8)\n", len(insp.Icons))
	}
	if len(insp.Sounds) > 0 {
		fmt.Fprintf(stdout, "  sounds: %d ('snd ')\n", len(insp.Sounds))
	}
	if len(insp.Texts) > 0 {
		fmt.Fprintf(stdout, "  texts: %d ('TEXT')\n", len(insp.Texts))
	}
	fmt.Fprintln(stdout, "  TYPE     ID    SIZE  NAME / PREVIEW")
	for _, r := range insp.Resources {
		detail := r.Name
		if r.Preview != "" {
			if detail != "" {
				detail += " — " + r.Preview
			} else {
				detail = r.Preview
			}
		}
		fmt.Fprintf(stdout, "  %-4s  %5d  %6d  %s\n", r.Type, r.ID, r.Size, detail)
	}
	return nil
}

func (d *daemon) handleRsrc(w http.ResponseWriter, r *http.Request) {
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
	rf, be, err := loadResourceForkBytes(full, p.str("backend"))
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	rel := d.relPath(full)
	typ := ""
	if l, lerr := loadAny(full); lerr == nil {
		typ = l.Type
	}
	pictures := picturePreviews(full, typ, rf)
	if len(rf) == 0 {
		writeAPIJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"path":              rel,
			"backend":           be,
			"has_resource_fork": false,
			"size":              0,
			"count":             0,
			"types":             []rsrc.TypeCount{},
			"resources":         []rsrc.ResourceInfo{},
			"icons":             []rsrc.IconInfo{},
			"sounds":            []rsrc.SoundInfo{},
			"texts":             []rsrc.TextInfo{},
			"pictures":          pictures,
		})
		return
	}
	f, err := rsrc.Parse(rf)
	if err != nil {
		apiError(w, http.StatusUnprocessableEntity, err)
		return
	}
	insp := rsrc.Inspect(f)
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"path":              rel,
		"backend":           be,
		"has_resource_fork": true,
		"size":              len(rf),
		"attributes":        insp.Attributes,
		"count":             insp.Count,
		"types":             insp.Types,
		"resources":         insp.Resources,
		"versions":          insp.Versions,
		"strings":           insp.Strings,
		"string_lists":      insp.StringLists,
		"bundles":           insp.Bundles,
		"file_refs":         insp.FileRefs,
		"icons":             insp.Icons,
		"sounds":            insp.Sounds,
		"texts":             insp.Texts,
		"pictures":          pictures,
	})
}
