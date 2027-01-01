package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/apple2"
	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/hfs"
)

const apple2Usage = `Usage:
  resfork apple2 ls [--json] <image>
  resfork apple2 extract [--to dir] [--file path] [--backend auto|xattr|appledouble|dotunderscore] [--naps] [--overwrite] [--dry-run] [--json] <image>
  resfork apple2 convert --to po|do|dsk|2mg [-o output] [--overwrite] [--json] <image>
  resfork apple2 lookup [--platform prodos|dos33] [--rules file] [--json] [query]
  resfork apple2 preview [--max bytes] [--json] <file-or-image> [entry-path]
  resfork apple2 naps [--import] [--rename] [--backend auto|...] [--dry-run] [--json] <path...>

ls       List files in a ProDOS or DOS 3.3 disk image (.po, .do, .dsk, .2mg/.2img)
extract  Extract files keeping ProDOS type/aux/access, dates, and GS/OS resource forks
convert  Losslessly convert between .po, .do/.dsk, and .2mg (sector-order & 2IMG)
lookup   Search the built-in Apple II ProDOS & DOS 3.3 file type catalog
preview  Preview Apple II text (high-bit ASCII, CR line endings) without modifying the file
naps     Parse or import NAPS filename tags (e.g. NAME#062000) into ProDOS metadata
`

func cmdApple2(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, apple2Usage)
		return errors.New("apple2 needs a subcommand: ls, extract, convert, lookup, preview, or naps")
	}
	switch args[0] {
	case "ls", "list":
		return cmdApple2List(args[1:], stdout, stderr)
	case "extract":
		return cmdApple2Extract(args[1:], stdout, stderr)
	case "convert":
		return cmdApple2Convert(args[1:], stdout, stderr)
	case "lookup":
		return cmdApple2Lookup(args[1:], stdout, stderr)
	case "preview":
		return cmdApple2Preview(args[1:], stdout, stderr)
	case "naps":
		return cmdApple2NAPS(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		fmt.Fprint(stdout, apple2Usage)
		return nil
	}
	return fmt.Errorf("unknown apple2 subcommand %q", args[0])
}

func cmdApple2List(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("apple2 ls", stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("apple2 ls needs one disk image path")
	}
	d, err := apple2.Open(pos[0])
	if err != nil {
		return err
	}
	// If this .2mg / raw image holds an HFS volume (e.g. Apple IIgs HFS disk),
	// delegate to the existing HFS reader.
	if d.Filesystem == apple2.FSHFS {
		raw := d.RawBytes()
		v, herr := hfs.OpenReader(bytes.NewReader(raw), int64(len(raw)))
		if herr != nil {
			return fmt.Errorf("HFS volume inside %s: %w", pos[0], herr)
		}
		entries := v.List()
		info := v.Info()
		if *asJSON {
			return writeJSON(stdout, map[string]any{
				"path": pos[0], "container": d.Container, "filesystem": "hfs",
				"volume_name": info.VolumeName, "entries": entries,
			})
		}
		fmt.Fprintf(stdout, "%s  [HFS inside %s, %d entries]\n", info.VolumeName, d.Container, len(entries))
		for _, e := range entries {
			if e.IsDir {
				fmt.Fprintf(stdout, "  DIR   %s/\n", e.Path)
			} else {
				fmt.Fprintf(stdout, "  %4s/%4s  %8d  %s\n", e.Type, e.Creator, e.DataSize, e.Path)
			}
		}
		return nil
	}
	if *asJSON {
		return writeJSON(stdout, d)
	}
	fmt.Fprintf(stdout, "%s  [%s, %s order, %s, %d blocks, %d entries]\n",
		d.VolumeName, d.Filesystem, d.SectorOrder, d.Container, d.TotalBlocks, len(d.Entries))
	for _, e := range d.Entries {
		if e.IsDir {
			fmt.Fprintf(stdout, "  DIR               %s/\n", e.Path)
			continue
		}
		rf := ""
		if e.ResourceSize > 0 {
			rf = fmt.Sprintf(" (+%d rsrc)", e.ResourceSize)
		}
		dt := ""
		if !e.Modified.IsZero() {
			dt = "  " + e.Modified.Format("2006-01-02 15:04")
		}
		fmt.Fprintf(stdout, "  %-3s %s/%s  %8d%s%s  %s\n",
			e.FileTypeCode, e.FileTypeHex, e.AuxTypeHex, e.DataSize, rf, dt, e.Path)
		for _, w := range e.Warnings {
			fmt.Fprintf(stdout, "    warning: %s\n", w)
		}
	}
	return nil
}

func cmdApple2Extract(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("apple2 extract", stderr)
	toDir := fs.String("to", "", "destination directory (default: <image-stem>)")
	onlyFile := fs.String("file", "", "extract only this entry path inside the image")
	backend := fs.String("backend", "auto", "metadata backend: auto, xattr, appledouble, dotunderscore")
	naps := fs.Bool("naps", false, "append #TTAAAA NAPS tags to extracted file names")
	overwrite := fs.Bool("overwrite", false, "replace existing files")
	dry := fs.Bool("dry-run", false, "show what would be extracted without writing")
	asJSON := fs.Bool("json", false, "output JSON")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("apple2 extract needs one disk image path")
	}
	d, err := apple2.Open(pos[0])
	if err != nil {
		return err
	}
	dest := *toDir
	if dest == "" {
		base := filepath.Base(pos[0])
		dest = strings.TrimSuffix(base, filepath.Ext(base))
	}
	res, err := d.Extract(apple2.ExtractOptions{
		DestDir:   dest,
		OnlyFile:  *onlyFile,
		Backend:   *backend,
		NAPS:      *naps,
		Overwrite: *overwrite,
		DryRun:    *dry,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	verb := "extracted"
	if *dry {
		verb = "would extract"
	}
	fmt.Fprintf(stdout, "%s %d file(s) from %s (%s) -> %s\n", verb, len(res.Files), d.VolumeName, d.Filesystem, dest)
	for _, f := range res.Files {
		rf := ""
		if f.ResourceSize > 0 {
			rf = fmt.Sprintf(", rsrc %d B", f.ResourceSize)
		}
		fmt.Fprintf(stdout, "  %s -> %s (%s/%s, %d B%s)\n", f.EntryPath, f.OutputPath, f.FileType, f.AuxType, f.DataSize, rf)
		for _, w := range f.Warnings {
			fmt.Fprintf(stdout, "    warning: %s\n", w)
		}
	}
	return nil
}

func cmdApple2Convert(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("apple2 convert", stderr)
	toFmt := fs.String("to", "", "target format: po, do, dsk, or 2mg")
	outPath := fs.String("o", "", "output file path (default: <stem>.<to>)")
	overwrite := fs.Bool("overwrite", false, "replace existing output file")
	asJSON := fs.Bool("json", false, "output JSON")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("apple2 convert needs one disk image path")
	}
	if *toFmt == "" {
		return errors.New("apple2 convert needs --to (po, do, dsk, or 2mg)")
	}
	dst := *outPath
	if dst == "" {
		ext := "." + strings.TrimPrefix(strings.ToLower(*toFmt), ".")
		dst = strings.TrimSuffix(pos[0], filepath.Ext(pos[0])) + ext
	}
	d, outOrder, err := apple2.ConvertFile(pos[0], dst, *toFmt, *overwrite)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"source": pos[0], "output": dst, "filesystem": d.Filesystem,
			"from_order": d.SectorOrder, "to_order": outOrder, "format": strings.ToLower(*toFmt),
		})
	}
	fmt.Fprintf(stdout, "converted %s (%s, %s order) -> %s (%s order)\n", pos[0], d.Filesystem, d.SectorOrder, dst, outOrder)
	return nil
}

func cmdApple2Lookup(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("apple2 lookup", stderr)
	platform := fs.String("platform", "", "filter by platform: prodos or dos33")
	rulesFile := fs.String("rules", "", "optional JSON file with user Apple II file type overrides")
	asJSON := fs.Bool("json", false, "output JSON")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	var overrides []apple2.UserTypeOverride
	if *rulesFile != "" {
		overrides, err = apple2.LoadUserOverrides(*rulesFile)
		if err != nil {
			return err
		}
	}
	cat := apple2.NewCatalog(overrides)
	q := strings.Join(pos, " ")
	matches := cat.Search(q, *platform)
	if *asJSON {
		if matches == nil {
			matches = []apple2.FileTypeEntry{}
		}
		return writeJSON(stdout, matches)
	}
	if len(matches) == 0 {
		fmt.Fprintf(stdout, "no Apple II file types matched %q\n", q)
		return nil
	}
	for _, m := range matches {
		aux := ""
		if m.AuxTypeHex != "" {
			aux = "/" + m.AuxTypeHex
		}
		src := ""
		if m.Source == "user" {
			src = " [user]"
		}
		fmt.Fprintf(stdout, "%-6s %-10s %-4s  %s — %s%s\n", m.Platform, m.FileTypeHex+aux, m.Code, m.Name, m.Description, src)
	}
	return nil
}

func cmdApple2Preview(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("apple2 preview", stderr)
	maxBytes := fs.Int("max", 65536, "maximum bytes to preview")
	asJSON := fs.Bool("json", false, "output JSON")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 || len(pos) > 2 {
		return errors.New("apple2 preview needs <file> or <disk-image> <entry-path>")
	}
	var raw []byte
	label := pos[0]
	if len(pos) == 2 {
		d, err := apple2.Open(pos[0])
		if err != nil {
			return err
		}
		e := d.FindEntry(pos[1])
		if e == nil {
			return fmt.Errorf("entry %q not found in %s", pos[1], pos[0])
		}
		raw, _, err = d.ReadForks(e)
		if err != nil {
			return err
		}
		label = pos[0] + ":" + e.Path
	} else {
		raw, err = fork.ReadFileLimited(pos[0], 16<<20)
		if err != nil {
			return err
		}
	}
	text, truncated := apple2.PreviewText(raw, *maxBytes)
	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"source": label, "size": len(raw), "truncated": truncated, "text": text,
		})
	}
	fmt.Fprint(stdout, text)
	if !strings.HasSuffix(text, "\n") {
		fmt.Fprintln(stdout)
	}
	return nil
}

func cmdApple2NAPS(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("apple2 naps", stderr)
	doImport := fs.Bool("import", false, "write ProDOS metadata from #TTAAAA filename tags")
	rename := fs.Bool("rename", false, "with --import, also strip the #TTAAAA suffix from the filename")
	backend := fs.String("backend", "auto", "metadata backend: auto, xattr, appledouble, dotunderscore")
	dry := fs.Bool("dry-run", false, "preview without modifying files")
	asJSON := fs.Bool("json", false, "output JSON")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return errors.New("apple2 naps needs at least one file path")
	}
	var results []map[string]any
	for _, p := range pos {
		cleanBase, ft, aux, ok := apple2.ParseNAPS(p)
		if !ok {
			if *asJSON {
				results = append(results, map[string]any{"path": p, "naps": false})
			} else {
				fmt.Fprintf(stdout, "%s: no NAPS #TTAAAA tag\n", p)
			}
			continue
		}
		action := "parsed"
		target := p
		if *doImport {
			action = "imported"
			if *dry {
				action = "would_import"
			} else {
				if *rename && cleanBase != p {
					if _, err := os.Stat(cleanBase); err == nil {
						return fmt.Errorf("cannot rename %s -> %s: destination exists", p, cleanBase)
					}
					if err := os.Rename(p, cleanBase); err != nil {
						return err
					}
					target = cleanBase
				}
				if _, err := apple2.WriteProDOSMetadata(target, ft, aux, fork.DefaultProDOSAccess, nil, time.Time{}, time.Time{}, *backend, ""); err != nil {
					return err
				}
			}
		}
		rec := map[string]any{
			"path": p, "target": target, "naps": true,
			"file_type": fmt.Sprintf("$%02X", ft), "aux_type": fmt.Sprintf("$%04X", aux),
			"code": apple2.ProDOSFileTypeCode(ft), "action": action,
		}
		if *asJSON {
			results = append(results, rec)
		} else {
			fmt.Fprintf(stdout, "%s %s -> %s ($%02X/%04X %s)\n", action, p, target, ft, aux, apple2.ProDOSFileTypeCode(ft))
		}
	}
	if *asJSON {
		if results == nil {
			results = []map[string]any{}
		}
		return writeJSON(stdout, results)
	}
	return nil
}

func parseFlexibleDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid date %q (use YYYY-MM-DD, YYYY-MM-DD HH:MM, or RFC3339)", s)
}
