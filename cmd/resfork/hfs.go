package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/hfs"
)

const hfsUsage = `Usage:
  resfork hfs ls [--json] <image>
  resfork hfs extract [--out <dir>] [--backend xattr|appledouble|dotunderscore] [--dry-run] [--overwrite] [--json] <image> [path...]
  resfork hfs create [--name <volname>] [--fs hfs|hfs+] [--size auto|400K|800K|1440K|20M|...] [--format raw|dc42|apm] [--bootable] [--driver <file>] [--driver-type auto|68k|ppc] [--bless auto|none|<folder>] [--backend auto|xattr|appledouble|dotunderscore|plain] [--json] <src-dir> <out-image>
  resfork hfs bluescsi [--out-dir <dir>] [--id 0..6] [--kind hd|cd] [--label <name>] [--name <volname>] [--fs hfs|hfs+] [--size auto|20M|40M|100M|250M|...] [--bootable] [--driver <file>] [--driver-type auto|68k|ppc] [--bless auto|none|<folder>] [--strip-desktop] [--backend auto|xattr|appledouble|dotunderscore|plain] [--json] <src>
  resfork hfs fix-icons [--fs auto|hfs|hfs+] [--size auto|400K|800K|1440K|20M|...] [--format raw|dc42|apm] [--json] <in-image> <out-image>
  resfork hfs add [--backend auto|xattr|appledouble|dotunderscore|plain] [--overwrite] [-p] [--json] <image> <src-file> [dst-path]
  resfork hfs replace [--backend auto|xattr|appledouble|dotunderscore|plain] [--json] <image> <src-file> <dst-path>
  resfork hfs rm [-r] [--json] <image> <hfs-path>
  resfork hfs mkdir [-p] [--json] <image> <hfs-path>

Reads Classic Mac OS Standard (HFS), Mac OS Extended (HFS+/HFSX), MFS, and Mac ISO 9660 CD disk images
(raw images, Disk Copy 4.2 .dc42/.img, Apple Partition Map / .toast CD images,
and HFS+-wrapped volumes) and creates Classic HFS and HFS+ disk images
(.dsk/.img/.dc42, and Apple Partition Map / bootable SCSI images).
`

func cmdHFS(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, hfsUsage)
		return errors.New("hfs needs a subcommand: ls, extract, create, or bluescsi")
	}
	switch args[0] {
	case "ls", "list":
		return cmdHFSList(args[1:], stdout, stderr)
	case "extract":
		return cmdHFSExtract(args[1:], stdout, stderr)
	case "create", "pack":
		return cmdHFSCreate(args[1:], stdout, stderr)
	case "bluescsi", "zuluscsi":
		return cmdHFSBlueSCSI(args[1:], stdout, stderr)
	case "fix-icons":
		return cmdHFSFixIcons(args[1:], stdout, stderr)
	case "add":
		return cmdHFSAdd(args[1:], stdout, stderr)
	case "replace":
		return cmdHFSReplace(args[1:], stdout, stderr)
	case "rm", "remove", "delete":
		return cmdHFSRemove(args[1:], stdout, stderr)
	case "mkdir":
		return cmdHFSMkdir(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		fmt.Fprint(stdout, hfsUsage)
		return nil
	}
	fmt.Fprint(stderr, hfsUsage)
	return fmt.Errorf("unknown hfs subcommand %q", args[0])
}

type hfsEntryJSON struct {
	Path             string `json:"path"`
	Name             string `json:"name"`
	IsDir            bool   `json:"is_dir"`
	CNID             uint32 `json:"cnid"`
	ParentCNID       uint32 `json:"parent_cnid"`
	Type             string `json:"type,omitempty"`
	Creator          string `json:"creator,omitempty"`
	FinderFlags      string `json:"finder_flags,omitempty"`
	DataForkSize     int64  `json:"data_fork_size"`
	ResourceForkSize int64  `json:"resource_fork_size"`
	Created          string `json:"created,omitempty"`
	Modified         string `json:"modified,omitempty"`
}

type hfsVolumeJSON struct {
	Image               string `json:"image"`
	Container           string `json:"container"`
	Filesystem          string `json:"filesystem,omitempty"`
	VolumeName          string `json:"volume_name"`
	Created             string `json:"created,omitempty"`
	Modified            string `json:"modified,omitempty"`
	AllocationBlockSize uint32 `json:"allocation_block_size"`
	AllocationBlocks    uint32 `json:"allocation_blocks"`
	FreeBlocks          uint32 `json:"free_blocks"`
	FileCount           uint32 `json:"file_count"`
	FolderCount         uint32 `json:"folder_count"`
	PartitionOffset     int64  `json:"partition_offset"`
}

func timeStr(t interface {
	IsZero() bool
	Format(string) string
}) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02T15:04:05Z")
}

func cmdHFSList(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("hfs ls", stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) != 1 {
		return errors.New("hfs ls needs exactly one image")
	}
	v, err := hfs.Open(paths[0])
	if err != nil {
		return err
	}
	defer v.Close()
	info := v.Info()
	entries := v.List()
	if *asJSON {
		out := struct {
			Volume  hfsVolumeJSON  `json:"volume"`
			Entries []hfsEntryJSON `json:"entries"`
		}{
			Volume: hfsVolumeJSON{
				Image: paths[0], Container: info.Container, Filesystem: info.Filesystem, VolumeName: info.VolumeName,
				Created: timeStr(info.Created), Modified: timeStr(info.Modified),
				AllocationBlockSize: info.AllocationBlockSize, AllocationBlocks: info.AllocationBlocks,
				FreeBlocks: info.FreeBlocks, FileCount: info.FileCount, FolderCount: info.FolderCount,
				PartitionOffset: info.PartitionOffset,
			},
			Entries: []hfsEntryJSON{},
		}
		for _, e := range entries {
			j := hfsEntryJSON{
				Path: e.Path, Name: e.Name, IsDir: e.IsDir, CNID: e.CNID, ParentCNID: e.ParentCNID,
				DataForkSize: e.DataSize, ResourceForkSize: e.RsrcSize,
				Created: timeStr(e.Created), Modified: timeStr(e.Modified),
			}
			if !e.IsDir {
				j.Type, j.Creator = code(e.Type), code(e.Creator)
				j.FinderFlags = fmt.Sprintf("0x%04x", e.Flags)
			}
			out.Entries = append(out.Entries, j)
		}
		return writeJSON(stdout, out)
	}
	fmt.Fprintf(stdout, "volume:      %s\n", info.VolumeName)
	fmt.Fprintf(stdout, "filesystem:  %s\n", info.Filesystem)
	fmt.Fprintf(stdout, "container:   %s\n", info.Container)
	fmt.Fprintf(stdout, "created:     %s\n", timeStr(info.Created))
	fmt.Fprintf(stdout, "modified:    %s\n", timeStr(info.Modified))
	fmt.Fprintf(stdout, "alloc block: %d bytes\n", info.AllocationBlockSize)
	fmt.Fprintf(stdout, "%-6s %-6s %-8s %10s %10s  %s\n", "type", "creator", "flags", "data", "rsrc", "path")
	for _, e := range entries {
		if e.IsDir {
			fmt.Fprintf(stdout, "%-6s %-6s %-8s %10s %10s  %s/\n", "dir", "", "", "", "", e.Path)
			continue
		}
		fmt.Fprintf(stdout, "%-6s %-6s 0x%04x   %10d %10d  %s\n", code(e.Type), code(e.Creator), e.Flags, e.DataSize, e.RsrcSize, e.Path)
	}
	return nil
}

func cmdHFSExtract(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("hfs extract", stderr)
	outDir := fs.String("out", "", "output directory (default: <image>-extracted next to the image)")
	backend := fs.String("backend", "auto", "storage for forks: auto, xattr, appledouble, dotunderscore")
	dry := fs.Bool("dry-run", false, "show what would be extracted")
	overwrite := fs.Bool("overwrite", false, "replace files that already exist in the output directory")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) < 1 {
		return errors.New("hfs extract needs an image path (and optional HFS entry paths)")
	}
	imgPath := paths[0]
	selected := paths[1:]
	dst := *outDir
	if dst == "" {
		base := filepath.Base(imgPath)
		dst = filepath.Join(filepath.Dir(imgPath), strings.TrimSuffix(base, filepath.Ext(base))+"-extracted")
	}
	v, err := hfs.Open(imgPath)
	if err != nil {
		return err
	}
	defer v.Close()
	results, err := v.Extract(dst, *backend, hfs.ExtractOptions{DryRun: *dry, Overwrite: *overwrite, Paths: selected})
	if *asJSON {
		if results == nil {
			results = []hfs.ExtractResult{}
		}
		out := struct {
			Image   string              `json:"image"`
			Output  string              `json:"output"`
			Backend string              `json:"backend"`
			DryRun  bool                `json:"dry_run"`
			Volume  string              `json:"volume_name"`
			Entries []hfs.ExtractResult `json:"entries"`
			Error   string              `json:"error,omitempty"`
		}{Image: paths[0], Output: dst, Backend: *backend, DryRun: *dry, Volume: v.Info().VolumeName, Entries: results}
		if err != nil {
			out.Error = err.Error()
		}
		if jerr := writeJSON(stdout, out); jerr != nil && err == nil {
			err = jerr
		}
		return err
	}
	for _, r := range results {
		if r.IsDir {
			fmt.Fprintf(stdout, "%s %s/\n", r.Action, r.Output)
			continue
		}
		fmt.Fprintf(stdout, "%s %s -> %s (data %d bytes, resource %d bytes, %s/%s)\n",
			r.Action, r.Path, r.Output, r.DataForkSize, r.ResourceForkSize, code(r.Type), code(r.Creator))
	}
	return err
}

func cmdHFSCreate(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("hfs create", stderr)
	name := fs.String("name", "", "volume name (default: source folder name)")
	fsKind := fs.String("fs", "hfs", "filesystem: hfs (Classic HFS) or hfs+ (Mac OS Extended)")
	size := fs.String("size", "auto", "image size: auto, 400K, 800K, 1440K, 20M, etc.")
	format := fs.String("format", "", "image format: raw (.dsk/.img), dc42 (Disk Copy 4.2), or apm (Apple Partition Map)")
	bootable := fs.Bool("bootable", false, "create bootable APM image with clean-room 68k/PowerPC SCSI Manager 4.3 driver (Apple_Driver43)")
	driver := fs.String("driver", "", "path to custom 68k/PowerPC SCSI driver binary (implies --format apm)")
	driverType := fs.String("driver-type", "auto", "APM driver partition type: auto (Apple_Driver43 for built-in, Apple_Driver for custom), 68k, or ppc")
	bless := fs.String("bless", "auto", "System Folder blessing: auto, none, or relative folder path")
	backend := fs.String("backend", "auto", "metadata source: auto, xattr, appledouble, dotunderscore, plain")
	overwrite := fs.Bool("overwrite", false, "replace the output image if it already exists")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) != 2 {
		return errors.New("hfs create needs <src-dir> and <out-image>")
	}
	res, err := hfs.Create(paths[0], paths[1], hfs.CreateOptions{
		VolumeName: *name,
		Filesystem: *fsKind,
		Size:       *size,
		Format:     *format,
		Bootable:   *bootable,
		DriverPath: *driver,
		DriverType: *driverType,
		Bless:      *bless,
		Backend:    *backend,
		Overwrite:  *overwrite,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "created:     %s (%d bytes, %s, %s)\n", res.Output, res.ImageSize, res.Filesystem, res.Format)
	fmt.Fprintf(stdout, "volume:      %s\n", res.VolumeName)
	if res.Driver != "" {
		fmt.Fprintf(stdout, "driver:      %s (%s, %d bytes)\n", res.Driver, res.DriverPartitionType, res.DriverBytes)
	}
	if res.BlessedFolder != "" {
		fmt.Fprintf(stdout, "blessed:     %s (CNID %d)\n", res.BlessedFolder, res.BlessedCNID)
	}
	fmt.Fprintf(stdout, "contents:    %d file(s), %d folder(s) (data %d bytes, resource %d bytes)\n",
		res.Files, res.Folders, res.DataBytes, res.ResourceBytes)
	fmt.Fprintf(stdout, "blocks:      %d x %d bytes (%d free)\n",
		res.AllocationBlocks, res.AllocationBlockSize, res.FreeBlocks)
	return nil
}

func cmdHFSBlueSCSI(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("hfs bluescsi", stderr)
	outDir := fs.String("out-dir", "", "output directory (default: same folder as source)")
	scsiID := fs.Int("id", 1, "SCSI target ID (0..6; default 1 for hd, 3 for cd)")
	kind := fs.String("kind", hfs.BlueSCSIKindHD, "image kind: hd (.hda, 512B sectors) or cd (.iso, 2048B sectors)")
	label := fs.String("label", "", "BlueSCSI filename label (sanitized to A-Z, 0-9, -, _)")
	name := fs.String("name", "", "volume name for hd mode")
	fsKind := fs.String("fs", "hfs", "filesystem for hd mode: hfs (Classic HFS) or hfs+ (Mac OS Extended)")
	size := fs.String("size", "auto", "image size for hd mode: auto, 20M, 40M, 100M, 250M, etc.")
	bootable := fs.Bool("bootable", false, "create bootable APM .hda with clean-room 68k/PowerPC SCSI Manager 4.3 driver (hd mode)")
	driver := fs.String("driver", "", "path to custom 68k/PowerPC SCSI driver binary for hd mode (implies APM)")
	driverType := fs.String("driver-type", "auto", "APM driver partition type for hd mode: auto, 68k, or ppc")
	bless := fs.String("bless", "auto", "System Folder blessing for hd mode: auto, none, or relative folder path")
	stripDesktop := fs.Bool("strip-desktop", false, "omit stale Desktop DB/DF files at volume root (hd mode)")
	backend := fs.String("backend", "auto", "metadata source for folder input: auto, xattr, appledouble, dotunderscore, plain")
	overwrite := fs.Bool("overwrite", false, "replace the BlueSCSI image if it already exists")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) != 1 {
		return errors.New("hfs bluescsi needs exactly one <src> folder or disk image")
	}
	idSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "id" {
			idSet = true
		}
	})
	res, err := hfs.PrepareBlueSCSI(paths[0], hfs.BlueSCSIOptions{
		OutDir:       *outDir,
		Kind:         *kind,
		SCSIID:       *scsiID,
		SCSIIDSet:    idSet,
		Label:        *label,
		VolumeName:   *name,
		Filesystem:   *fsKind,
		Size:         *size,
		Bootable:     *bootable,
		DriverPath:   *driver,
		DriverType:   *driverType,
		Bless:        *bless,
		StripDesktop: *stripDesktop,
		Backend:      *backend,
		Overwrite:    *overwrite,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "prepared:    %s (%d bytes, %s, SCSI ID %d, %d-byte sectors)\n",
		res.Output, res.ImageSize, res.Kind, res.SCSIID, res.SectorSize)
	if res.VolumeName != "" {
		fmt.Fprintf(stdout, "volume:      %s\n", res.VolumeName)
	}
	if res.Kind == hfs.BlueSCSIKindHD {
		fmt.Fprintf(stdout, "contents:    %d file(s), %d folder(s) (data %d bytes, resource %d bytes)\n",
			res.Files, res.Folders, res.DataBytes, res.ResourceBytes)
	}
	return nil
}

func cmdHFSAdd(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("hfs add", stderr)
	backend := fs.String("backend", "auto", "metadata source: auto, xattr, appledouble, dotunderscore, plain")
	overwrite := fs.Bool("overwrite", false, "replace the destination file if it already exists in the image")
	parents := fs.Bool("p", false, "create missing parent folders inside the image")
	fs.BoolVar(parents, "parents", false, "create missing parent folders inside the image")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) < 2 || len(paths) > 3 {
		return errors.New("hfs add needs <image> <src-file> [dst-path]")
	}
	dst := ""
	if len(paths) == 3 {
		dst = paths[2]
	}
	res, err := hfs.AddFile(paths[0], paths[1], dst, hfs.EditOptions{
		Backend:   *backend,
		Overwrite: *overwrite,
		Parents:   *parents,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "%s: %s (%d data, %d rsrc, %s/%s; %d free blocks)\n",
		res.Action, res.Path, res.DataForkSize, res.ResourceForkSize, code(res.Type), code(res.Creator), res.FreeBlocks)
	return nil
}

func cmdHFSReplace(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("hfs replace", stderr)
	backend := fs.String("backend", "auto", "metadata source: auto, xattr, appledouble, dotunderscore, plain")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) != 3 {
		return errors.New("hfs replace needs <image> <src-file> <dst-path>")
	}
	res, err := hfs.ReplaceFile(paths[0], paths[1], paths[2], hfs.EditOptions{
		Backend: *backend,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "%s: %s (%d data, %d rsrc, %s/%s; %d free blocks)\n",
		res.Action, res.Path, res.DataForkSize, res.ResourceForkSize, code(res.Type), code(res.Creator), res.FreeBlocks)
	return nil
}

func cmdHFSRemove(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("hfs rm", stderr)
	recursive := fs.Bool("r", false, "remove folders and their contents recursively")
	fs.BoolVar(recursive, "recursive", false, "remove folders and their contents recursively")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) != 2 {
		return errors.New("hfs rm needs <image> <hfs-path>")
	}
	res, err := hfs.Remove(paths[0], paths[1], hfs.EditOptions{
		Recursive: *recursive,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "%s: %s (%d item(s) removed; %d free blocks)\n",
		res.Action, res.Path, res.Removed, res.FreeBlocks)
	return nil
}

func cmdHFSMkdir(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("hfs mkdir", stderr)
	parents := fs.Bool("p", false, "create missing parent folders inside the image")
	fs.BoolVar(parents, "parents", false, "create missing parent folders inside the image")
	asJSON := fs.Bool("json", false, "output JSON")
	paths, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(paths) != 2 {
		return errors.New("hfs mkdir needs <image> <hfs-path>")
	}
	res, err := hfs.Mkdir(paths[0], paths[1], hfs.EditOptions{
		Parents: *parents,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "%s: %s/ (%d free blocks)\n", res.Action, res.Path, res.FreeBlocks)
	return nil
}
