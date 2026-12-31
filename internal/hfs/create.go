package hfs

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// Image format constants for Create.
const (
	FormatRaw  = "raw"
	FormatDC42 = "dc42"
	FormatAPM  = "apm"
)

// CreateOptions controls Classic HFS disk image creation.
type CreateOptions struct {
	// VolumeName is the HFS volume name (max 27 Mac OS Roman bytes).
	// Empty defaults to the sanitized base name of srcDir, or "Untitled".
	VolumeName string
	// Size is "auto" (default) or an explicit size like "800K", "1440K", "20M".
	Size string
	// Filesystem is "hfs" (default, Classic HFS) or "hfs+" (Mac OS Extended).
	Filesystem string
	// Format is "raw" (default, .dsk/.img), "dc42" (Disk Copy 4.2 wrapper),
	// or "apm" (Apple Partition Map).
	Format string
	// Bootable creates an Apple Partition Map image with a 68k SCSI disk
	// driver (the built-in clean-room driver unless DriverPath is given) and
	// writes Classic HFS boot blocks when creating a Classic HFS volume.
	Bootable bool
	// DriverPath optionally supplies a custom 68k/PowerPC SCSI driver binary to
	// embed in an Apple_Driver / Apple_Driver43 partition. Implies FormatAPM.
	DriverPath string
	// DriverType selects the APM driver partition type: "" / "auto" (default:
	// Apple_Driver43 for the built-in 68k+PowerPC driver, Apple_Driver for
	// custom drivers), "68k" (Apple_Driver), or "ppc" (Apple_Driver43).
	DriverType string
	// Bless controls System Folder blessing: "" or "auto" (default: bless
	// top-level "System Folder" if it contains a "System" file), "none" to
	// disable, or a relative folder path to bless explicitly.
	Bless string
	// Backend selects how Mac metadata/resource forks are read from srcDir:
	// "" / "auto", "xattr", "appledouble", "dotunderscore", or "plain".
	Backend string
	// Overwrite allows the new image to replace an existing file at outPath.
	// By default Create refuses when outPath already exists.
	Overwrite bool
	// ExcludeDesktop skips Classic Mac Desktop DB / Desktop DF / Desktop files
	// at the root of the volume so Mac OS rebuilds the icon cache cleanly.
	ExcludeDesktop bool
}

// CreateResult summarizes a created Classic HFS disk image.
type CreateResult struct {
	Output              string `json:"output"`
	VolumeName          string `json:"volume_name"`
	Filesystem          string `json:"filesystem,omitempty"`
	Format              string `json:"format"`
	Partitioned         bool   `json:"partitioned,omitempty"`
	Bootable            bool   `json:"bootable,omitempty"`
	Driver              string `json:"driver,omitempty"`
	DriverPartitionType string `json:"driver_partition_type,omitempty"`
	DriverBytes         int    `json:"driver_bytes,omitempty"`
	BlessedFolder       string `json:"blessed_folder,omitempty"`
	BlessedCNID         uint32 `json:"blessed_cnid,omitempty"`
	BlessedTBXICNID     uint32 `json:"blessed_tbxi_cnid,omitempty"`
	ImageSize           int64  `json:"image_size"`
	AllocationBlockSize uint32 `json:"allocation_block_size"`
	AllocationBlocks    uint32 `json:"allocation_blocks"`
	FreeBlocks          uint32 `json:"free_blocks"`
	Files               int    `json:"files"`
	Folders             int    `json:"folders"`
	DataBytes           int64  `json:"data_bytes"`
	ResourceBytes       int64  `json:"resource_bytes"`
}

// ParseSize parses an HFS image size specification such as "auto", "400K",
// "800K", "1440K", "1.44M", "20M", or a byte count. Returns 0 for "auto".
func ParseSize(spec string) (int64, error) {
	s := strings.TrimSpace(strings.ToLower(spec))
	if s == "" || s == "auto" {
		return 0, nil
	}
	// Exact classic floppy presets.
	switch s {
	case "400k", "400kb":
		return 400 * 1024, nil
	case "800k", "800kb":
		return 800 * 1024, nil
	case "1440k", "1440kb", "1.44m", "1.44mb":
		return 1440 * 1024, nil
	}

	var mult float64 = 1
	numStr := s
	switch {
	case strings.HasSuffix(s, "gb"):
		mult = 1024 * 1024 * 1024
		numStr = strings.TrimSuffix(s, "gb")
	case strings.HasSuffix(s, "g"):
		mult = 1024 * 1024 * 1024
		numStr = strings.TrimSuffix(s, "g")
	case strings.HasSuffix(s, "mb"):
		mult = 1024 * 1024
		numStr = strings.TrimSuffix(s, "mb")
	case strings.HasSuffix(s, "m"):
		mult = 1024 * 1024
		numStr = strings.TrimSuffix(s, "m")
	case strings.HasSuffix(s, "kb"):
		mult = 1024
		numStr = strings.TrimSuffix(s, "kb")
	case strings.HasSuffix(s, "k"):
		mult = 1024
		numStr = strings.TrimSuffix(s, "k")
	case strings.HasSuffix(s, "b"):
		mult = 1
		numStr = strings.TrimSuffix(s, "b")
	}

	val, err := strconv.ParseFloat(strings.TrimSpace(numStr), 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
		return 0, fmt.Errorf("invalid HFS size %q (use auto, 800K, 1440K, 20M, etc.)", spec)
	}
	bytes := int64(math.Round(val * mult))
	// Round up to a 512-byte sector boundary.
	if rem := bytes % sectorSize; rem != 0 {
		bytes += sectorSize - rem
	}
	const minHFS = 64 * 1024
	const maxHFS = 2 << 30
	if bytes < minHFS {
		return 0, fmt.Errorf("HFS size %q (%d bytes) is smaller than minimum %d bytes", spec, bytes, minHFS)
	}
	if bytes > maxHFS {
		return 0, fmt.Errorf("HFS size %q (%d bytes) exceeds Classic HFS 2 GiB limit", spec, bytes)
	}
	return bytes, nil
}

type srcItem struct {
	isDir      bool
	cnid       uint32
	parentCNID uint32
	name       []byte   // Mac OS Roman, <= 31 bytes
	uniName    []uint16 // UTF-16 code units, <= 255 (HFS+)
	relPath    string   // slash-separated relative path from srcDir
	valence    uint16

	data       []byte
	rsrc       []byte
	finderInfo [32]byte
	created    uint32
	modified   uint32
	backup     uint32

	dataExt  []extent
	rsrcExt  []extent
	dataPhys   uint32
	rsrcPhys   uint32
	dataStart  uint32
	dataBlocks uint32
	rsrcStart  uint32
	rsrcBlocks uint32
}

// Create packs srcDir into a Classic Mac OS Standard (HFS) disk image at outPath.
func Create(srcDir, outPath string, opts CreateOptions) (CreateResult, error) {
	if srcDir == "" {
		return CreateResult{}, errors.New("create needs a source directory")
	}
	if outPath == "" {
		return CreateResult{}, errors.New("create needs an output image path")
	}
	fsKind, err := normalizeCreateFS(strings.ToLower(strings.TrimSpace(opts.Filesystem)))
	if err != nil {
		return CreateResult{}, err
	}
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" {
		if opts.Bootable || opts.DriverPath != "" {
			format = FormatAPM
		} else {
			format = FormatRaw
		}
	}
	switch format {
	case FormatRaw, FormatDC42, FormatAPM:
	default:
		return CreateResult{}, fmt.Errorf("unknown format %q (want raw, dc42, or apm)", opts.Format)
	}
	if (opts.Bootable || opts.DriverPath != "") && format != FormatAPM {
		return CreateResult{}, fmt.Errorf("format %q cannot be combined with bootable/driver options (use format apm)", format)
	}
	if fsKind == CreateFSHFSPlus && format == FormatDC42 {
		return CreateResult{}, errors.New("dc42 format is only supported for Classic HFS volumes")
	}
	backend := strings.ToLower(strings.TrimSpace(opts.Backend))
	switch backend {
	case "", "auto", fork.BackendXattr, fork.StyleAppleDouble, fork.StyleDotUnderscore, fork.BackendPlain:
	default:
		return CreateResult{}, fmt.Errorf("unknown backend %q (want auto, xattr, appledouble, dotunderscore, or plain)", opts.Backend)
	}
	reqSize, err := ParseSize(opts.Size)
	if err != nil {
		return CreateResult{}, err
	}

	st, err := os.Stat(srcDir)
	if err != nil {
		return CreateResult{}, err
	}
	if !st.IsDir() {
		return CreateResult{}, fmt.Errorf("%s is not a directory", srcDir)
	}

	volName := strings.TrimSpace(opts.VolumeName)
	if volName == "" {
		volName = filepath.Base(filepath.Clean(srcDir))
		if volName == "" || volName == "." || volName == string(filepath.Separator) {
			volName = "Untitled"
		}
	}
	volNameMac := sanitizeHFSName(volName, 27)
	if len(volNameMac) == 0 {
		volNameMac = []byte("Untitled")
	}

	var driverBytes []byte
	var driverKind string
	var driverParType string
	if opts.DriverPath != "" {
		driverBytes, err = os.ReadFile(opts.DriverPath)
		if err != nil {
			return CreateResult{}, fmt.Errorf("read SCSI driver %s: %w", opts.DriverPath, err)
		}
		if len(driverBytes) == 0 {
			return CreateResult{}, fmt.Errorf("SCSI driver %s is empty", opts.DriverPath)
		}
		driverKind = "custom"
		driverParType, err = resolveDriverPartitionType(opts.DriverType, false)
		if err != nil {
			return CreateResult{}, err
		}
	} else if opts.Bootable {
		driverBytes = BuiltinSCSI68kDriver()
		driverParType, err = resolveDriverPartitionType(opts.DriverType, true)
		if err != nil {
			return CreateResult{}, err
		}
		if driverParType == APMDriverTypeSCSI43 {
			driverKind = "builtin-scsi43"
		} else {
			driverKind = "builtin-scsi68k"
		}
	}

	volNameUni := sanitizeHFSPlusName(volName)
	if len(volNameUni) == 0 {
		volNameUni = sanitizeHFSPlusName("Untitled")
	}

	nowMac := timeToMacSec(time.Now().UTC())
	items, nextCNID, rootFiles, rootDirs, totalFiles, totalDirs, totalData, totalRsrc, err := collectSourceItems(srcDir, volNameMac, volNameUni, backend, nowMac, opts.ExcludeDesktop)
	if err != nil {
		return CreateResult{}, err
	}

	blessedCNID, blessedTBXI, blessedFolder, err := resolveBlessedFolder(items, opts.Bless)
	if err != nil {
		return CreateResult{}, err
	}

	var img []byte
	var res CreateResult
	if fsKind == CreateFSHFSPlus {
		img, res, err = buildHFSPlus(items, decodeUTF16BE(encodeUTF16BEUnits(volNameUni)), nextCNID, totalFiles, totalDirs, reqSize, nowMac, blessedCNID, blessedTBXI)
	} else {
		img, res, err = buildClassicHFS(items, volNameMac, nextCNID, rootFiles, rootDirs, totalFiles, totalDirs, reqSize, nowMac, blessedCNID, blessedTBXI, opts.Bootable)
	}
	if err != nil {
		return CreateResult{}, err
	}
	res.DataBytes = totalData
	res.ResourceBytes = totalRsrc
	res.Format = format
	res.Output = outPath
	res.BlessedFolder = blessedFolder
	res.BlessedCNID = blessedCNID
	res.BlessedTBXICNID = blessedTBXI

	switch format {
	case FormatDC42:
		img = wrapDC42(volNameMac, img)
	case FormatAPM:
		img, err = buildAPMImage(res.VolumeName, img, driverBytes, driverParType)
		if err != nil {
			return CreateResult{}, err
		}
		res.Partitioned = true
		if len(driverBytes) > 0 {
			res.Bootable = true
			res.Driver = driverKind
			res.DriverPartitionType = driverParType
			res.DriverBytes = len(driverBytes)
		}
	}
	res.ImageSize = int64(len(img))

	if err := os.MkdirAll(filepath.Dir(filepath.Clean(outPath)), 0o755); err != nil {
		return CreateResult{}, err
	}
	if !opts.Overwrite {
		if err := fork.CheckNewOutput(outPath); err != nil {
			return CreateResult{}, err
		}
	}
	if err := fork.WriteOutput(outPath, img, 0o644, opts.Overwrite); err != nil {
		return CreateResult{}, err
	}
	return res, nil
}

func timeToMacSec(t time.Time) uint32 {
	if t.IsZero() {
		return 0
	}
	sec := t.Unix() - hfsEpoch.Unix()
	if sec < 0 {
		return 0
	}
	if sec > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(sec)
}

func sanitizeHFSName(name string, maxBytes int) []byte {
	if name == SambaFruitIconName {
		name = FolderIconName
	}
	name = strings.ReplaceAll(name, ":", "-")
	b := EncodeMacRoman(name)
	if len(b) > maxBytes {
		b = b[:maxBytes]
	}
	return b
}

func uniqueHFSName(raw string, maxBytes int, used map[string]bool) []byte {
	base := sanitizeHFSName(raw, maxBytes)
	if len(base) == 0 {
		base = []byte("_")
	}
	key := foldedKey(base)
	if !used[key] {
		used[key] = true
		return base
	}
	for n := 2; ; n++ {
		suf := []byte(fmt.Sprintf("~%d", n))
		trim := base
		if len(trim)+len(suf) > maxBytes {
			trim = trim[:maxBytes-len(suf)]
		}
		cand := append(append([]byte(nil), trim...), suf...)
		k := foldedKey(cand)
		if !used[k] {
			used[k] = true
			return cand
		}
	}
}

func foldedKey(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = hfsFoldTable[c]
	}
	return string(out)
}

func readMetaForCreate(path, backend string) (fork.Meta, error) {
	switch backend {
	case fork.BackendPlain:
		return fork.Meta{}, nil
	case fork.BackendXattr:
		m, _, err := fork.ReadXattrMeta(path)
		if errors.Is(err, fork.ErrNoXattrSupport) {
			return fork.Meta{}, nil
		}
		return m, err
	case fork.StyleAppleDouble, fork.StyleDotUnderscore:
		sp := fork.SidecarPathFor(path, backend)
		if ad, err := fork.ReadSidecar(sp); err == nil {
			return metaFromSidecar(ad), nil
		}
		if other, _, ok := fork.FindSidecar(path); ok {
			if ad, err := fork.ReadSidecar(other); err == nil {
				return metaFromSidecar(ad), nil
			}
		}
		return fork.Meta{}, nil
	default: // "" or "auto"
		obj, err := fork.Load(path)
		if err != nil {
			return fork.Meta{}, err
		}
		return obj.Meta, nil
	}
}

func metaFromSidecar(ad *fork.AppleDouble) fork.Meta {
	var m fork.Meta
	if fi, ok := ad.FinderInfo(); ok {
		m.FinderInfo = fi
		m.HasFinder = true
	}
	if r, ok := ad.Get(fork.IDResourceFork); ok && len(r) > 0 {
		m.ResourceFork = r
		m.HasResource = true
	}
	if d, ok := ad.Dates(); ok {
		m.Dates = d
		m.HasDates = true
	}
	return m
}

func isDesktopDatabaseName(name string) bool {
	return strings.EqualFold(name, "Desktop DB") || strings.EqualFold(name, "Desktop DF") || strings.EqualFold(name, "Desktop")
}

func collectSourceItems(srcDir string, volNameMac []byte, volNameUni []uint16, backend string, nowMac uint32, excludeDesktop bool) (
	items []*srcItem, nextCNID uint32, rootFiles, rootDirs, totalFiles, totalDirs int, totalData, totalRsrc int64, err error,
) {
	root := &srcItem{
		isDir:      true,
		cnid:       rootCNID,
		parentCNID: 1,
		name:       volNameMac,
		uniName:    volNameUni,
		created:    nowMac,
		modified:   nowMac,
	}
	items = append(items, root)
	nextCNID = 16

	var walk func(dirPath string, parent *srcItem) error
	walk = func(dirPath string, parent *srcItem) error {
		entries, rerr := os.ReadDir(dirPath)
		if rerr != nil {
			return rerr
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		used := map[string]bool{}
		usedUni := map[string]bool{}
		for _, de := range entries {
			name := de.Name()
			if fork.IsSidecarName(name) || name == ".DS_Store" {
				continue
			}
			if excludeDesktop && parent.cnid == rootCNID && isDesktopDatabaseName(name) {
				continue
			}
			full := filepath.Join(dirPath, name)
			info, lerr := os.Lstat(full)
			if lerr != nil {
				return lerr
			}
			if info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if info.IsDir() {
				macName := uniqueHFSName(name, 31, used)
				uName := uniqueHFSPlusName(name, usedUni)
				rel := name
				if parent.relPath != "" {
					rel = parent.relPath + "/" + name
				}
				mt := timeToMacSec(info.ModTime().UTC())
				if mt == 0 {
					mt = nowMac
				}
				cr, md, bk := mt, mt, uint32(0)
				var fi [32]byte
				if meta, merr := readMetaForCreate(full, backend); merr == nil {
					if meta.HasFinder {
						fi = meta.FinderInfo.Raw
					}
					if meta.HasDates {
						if meta.Dates.Create != 0 {
							cr = uint32(meta.Dates.Create)
						}
						if meta.Dates.Modify != 0 {
							md = uint32(meta.Dates.Modify)
						}
						if meta.Dates.Backup != 0 {
							bk = uint32(meta.Dates.Backup)
						}
					}
				}
				d := &srcItem{
					isDir:      true,
					cnid:       nextCNID,
					parentCNID: parent.cnid,
					name:       macName,
					uniName:    uName,
					relPath:    rel,
					finderInfo: fi,
					created:    cr,
					modified:   md,
					backup:     bk,
				}
				nextCNID++
				parent.valence++
				totalDirs++
				if parent.cnid == rootCNID {
					rootDirs++
				}
				items = append(items, d)
				if werr := walk(full, d); werr != nil {
					return werr
				}
				continue
			}
			if !info.Mode().IsRegular() {
				continue
			}
			data, derr := fork.ReadFileLimited(full, fork.MaxDataFork)
			if derr != nil {
				return derr
			}
			meta, merr := readMetaForCreate(full, backend)
			if merr != nil {
				return merr
			}
			mt := timeToMacSec(info.ModTime().UTC())
			if mt == 0 {
				mt = nowMac
			}
			cr, md, bk := mt, mt, uint32(0)
			if meta.HasDates {
				if meta.Dates.Create != 0 {
					cr = uint32(meta.Dates.Create)
				}
				if meta.Dates.Modify != 0 {
					md = uint32(meta.Dates.Modify)
				}
				if meta.Dates.Backup != 0 {
					bk = uint32(meta.Dates.Backup)
				}
			}
			var fi [32]byte
			if meta.HasFinder {
				fi = meta.FinderInfo.Raw
			}
			macName := uniqueHFSName(name, 31, used)
			uName := uniqueHFSPlusName(name, usedUni)
			rel := name
			if parent.relPath != "" {
				rel = parent.relPath + "/" + name
			}
			f := &srcItem{
				isDir:      false,
				cnid:       nextCNID,
				parentCNID: parent.cnid,
				name:       macName,
				uniName:    uName,
				relPath:    rel,
				data:       data,
				rsrc:       meta.ResourceFork,
				finderInfo: fi,
				created:    cr,
				modified:   md,
				backup:     bk,
			}
			nextCNID++
			parent.valence++
			totalFiles++
			if parent.cnid == rootCNID {
				rootFiles++
			}
			totalData += int64(len(data))
			totalRsrc += int64(len(meta.ResourceFork))
			items = append(items, f)
		}
		return nil
	}
	if err = walk(srcDir, root); err != nil {
		return nil, 0, 0, 0, 0, 0, 0, 0, err
	}
	return items, nextCNID, rootFiles, rootDirs, totalFiles, totalDirs, totalData, totalRsrc, nil
}

// buildClassicHFS lays out Boot Blocks, MDB, Volume Bitmap, Extents Overflow
// B-tree, Catalog B-tree, file forks, and Alternate MDB.
func buildClassicHFS(
	items []*srcItem,
	volNameMac []byte,
	nextCNID uint32,
	rootFiles, rootDirs, totalFiles, totalDirs int,
	reqSize int64,
	nowMac uint32,
	blessedCNID uint32,
	blessedTBXI uint32,
	writeBootBlocks bool,
) ([]byte, CreateResult, error) {
	// First pass: measure exact Catalog B-tree size (independent of extent block numbers).
	catDraft := buildCatalogBTree(items)
	extTree := buildExtentsBTree(nil)
	catBytes := int64(len(catDraft))
	extBytes := int64(len(extTree))

	calcUsedBlocks := func(alBlkSiz uint32) uint32 {
		blks := uint32((extBytes + int64(alBlkSiz) - 1) / int64(alBlkSiz))
		blks += uint32((catBytes + int64(alBlkSiz) - 1) / int64(alBlkSiz))
		for _, it := range items {
			if it.isDir {
				continue
			}
			if len(it.data) > 0 {
				blks += uint32((int64(len(it.data)) + int64(alBlkSiz) - 1) / int64(alBlkSiz))
			}
			if len(it.rsrc) > 0 {
				blks += uint32((int64(len(it.rsrc)) + int64(alBlkSiz) - 1) / int64(alBlkSiz))
			}
		}
		return blks
	}

	var alBlkSiz uint32 = 512
	var numAlloc uint32
	var vbmSectors uint32
	var alBlSt uint32
	var totalSectors uint32

	if reqSize == 0 {
		// Auto-size: pick smallest power-of-2 allocation block size where
		// total blocks (used + headroom) fits in Classic HFS uint16 limit.
		for {
			used := calcUsedBlocks(alBlkSiz)
			headroom := used / 8
			minHead := uint32(64 * 1024 / alBlkSiz)
			if headroom < minHead {
				headroom = minHead
			}
			want := used + headroom
			// Minimum comfortable floppy-like size (~400 KiB) so Classic Mac OS
			// has room for Desktop DB if mounted read-write.
			minBlocks := uint32(400 * 1024 / alBlkSiz)
			if want < minBlocks {
				want = minBlocks
			}
			if want <= 65535 {
				numAlloc = want
				break
			}
			alBlkSiz *= 2
			if alBlkSiz > 32768 {
				return nil, CreateResult{}, errors.New("source directory exceeds Classic HFS 2 GiB maximum volume size")
			}
		}
		vbmSectors = (numAlloc + 4095) / 4096
		if vbmSectors == 0 {
			vbmSectors = 1
		}
		alBlSt = 3 + vbmSectors
		totalSectors = alBlSt + numAlloc*(alBlkSiz/sectorSize) + 2
	} else {
		totalSectors = uint32(reqSize / sectorSize)
		for {
			// Estimate available sectors after boot(2) + MDB(1) + VBM(>=1) + altMDB(2).
			if totalSectors <= 8 {
				return nil, CreateResult{}, fmt.Errorf("requested size %d bytes is too small for HFS", reqSize)
			}
			avail := totalSectors - 6
			est := avail / (alBlkSiz / sectorSize)
			if est <= 65535 {
				break
			}
			alBlkSiz *= 2
			if alBlkSiz > 32768 {
				return nil, CreateResult{}, fmt.Errorf("requested size %d bytes exceeds Classic HFS limit", reqSize)
			}
		}
		// Converge VBM sector count and allocation block count.
		vbmSectors = 1
		for i := 0; i < 4; i++ {
			alBlSt = 3 + vbmSectors
			if totalSectors <= alBlSt+2 {
				return nil, CreateResult{}, fmt.Errorf("requested size %d bytes is too small for HFS", reqSize)
			}
			avail := totalSectors - alBlSt - 2
			numAlloc = avail / (alBlkSiz / sectorSize)
			if numAlloc > 65535 {
				numAlloc = 65535
			}
			needVBM := (numAlloc + 4095) / 4096
			if needVBM == 0 {
				needVBM = 1
			}
			if needVBM == vbmSectors {
				break
			}
			vbmSectors = needVBM
		}
		used := calcUsedBlocks(alBlkSiz)
		if used > numAlloc {
			return nil, CreateResult{}, fmt.Errorf("source directory needs %d bytes (%d blocks), which does not fit in requested %d-byte HFS image (%d blocks available)",
				int64(used)*int64(alBlkSiz), used, reqSize, numAlloc)
		}
	}

	// Allocate blocks sequentially: extents tree, catalog tree, then file forks.
	var nextBlk uint32
	alloc := func(size int64) ([]extent, uint32) {
		if size <= 0 {
			return nil, 0
		}
		cnt := uint32((size + int64(alBlkSiz) - 1) / int64(alBlkSiz))
		e := extent{start: nextBlk, count: cnt}
		nextBlk += cnt
		return []extent{e}, cnt * alBlkSiz
	}

	extExts, extPhys := alloc(extBytes)
	catExts, catPhys := alloc(catBytes)
	for _, it := range items {
		if it.isDir {
			continue
		}
		it.dataExt, it.dataPhys = alloc(int64(len(it.data)))
		it.rsrcExt, it.rsrcPhys = alloc(int64(len(it.rsrc)))
	}

	// Final Catalog B-tree with real extent records.
	catTree := buildCatalogBTree(items)

	// Assemble volume bytes.
	img := make([]byte, int64(totalSectors)*sectorSize)
	freeBlocks := numAlloc - nextBlk

	// Write Classic HFS Boot Blocks at sectors 0..1 when blessed or bootable.
	if blessedCNID != 0 || writeBootBlocks {
		writeClassicBootBlocks(img[:mdbOffset])
	}

	// Write MDB at offset 1024.
	mdb := img[mdbOffset : mdbOffset+sectorSize]
	put16(mdb[0:2], sigHFS)
	put32(mdb[2:6], nowMac)
	put32(mdb[6:10], nowMac)
	put16(mdb[10:12], 0x0100) // kHFSVolumeUnmountedBit
	put16(mdb[12:14], uint16(min(rootFiles, 0xFFFF)))
	put16(mdb[14:16], 3) // drVBMSt
	put16(mdb[16:18], 0) // drAllocPtr
	put16(mdb[18:20], uint16(numAlloc))
	put32(mdb[20:24], alBlkSiz)
	put32(mdb[24:28], alBlkSiz*4) // drClpSiz
	put16(mdb[28:30], uint16(alBlSt))
	put32(mdb[30:34], nextCNID)
	put16(mdb[34:36], uint16(freeBlocks))
	mdb[36] = byte(len(volNameMac))
	copy(mdb[37:37+len(volNameMac)], volNameMac)
	put32(mdb[70:74], 1) // drWrCnt
	put32(mdb[74:78], alBlkSiz)
	put32(mdb[78:82], alBlkSiz)
	put16(mdb[82:84], uint16(min(rootDirs, 0xFFFF)))
	put32(mdb[84:88], uint32(totalFiles))
	put32(mdb[88:92], uint32(totalDirs))
	if blessedCNID != 0 {
		put32(mdb[92:96], blessedCNID) // drFndrInfo[0] = blessed System Folder CNID
		if blessedTBXI != 0 {
			put32(mdb[96:100], blessedTBXI) // drFndrInfo[1] = New World 'tbxi' bootfile CNID
		}
		put32(mdb[104:108], blessedCNID) // drFndrInfo[3] = Mac OS 8/9 System Folder CNID
	}
	put32(mdb[130:134], extPhys)
	writeClassicExtents(mdb[134:146], extExts)
	put32(mdb[146:150], catPhys)
	writeClassicExtents(mdb[150:162], catExts)

	// Volume Bitmap at sector 3: mark allocated blocks 0..nextBlk-1 (MSB first).
	vbmOff := 3 * sectorSize
	for b := uint32(0); b < nextBlk; b++ {
		img[vbmOff+int(b/8)] |= 1 << (7 - (b % 8))
	}

	// Copy B-trees and file forks into allocation blocks.
	writeBlocks := func(exts []extent, data []byte) {
		if len(data) == 0 || len(exts) == 0 {
			return
		}
		off := int64(alBlSt)*sectorSize + int64(exts[0].start)*int64(alBlkSiz)
		copy(img[off:], data)
	}
	writeBlocks(extExts, extTree)
	writeBlocks(catExts, catTree)
	for _, it := range items {
		if it.isDir {
			continue
		}
		writeBlocks(it.dataExt, it.data)
		writeBlocks(it.rsrcExt, it.rsrc)
	}

	// Alternate MDB at second-to-last sector.
	altOff := int64(totalSectors-2) * sectorSize
	copy(img[altOff:altOff+sectorSize], mdb)

	res := CreateResult{
		VolumeName:          DecodeMacRoman(volNameMac),
		Filesystem:          FilesystemHFS,
		AllocationBlockSize: alBlkSiz,
		AllocationBlocks:    numAlloc,
		FreeBlocks:          freeBlocks,
		Files:               totalFiles,
		Folders:             totalDirs,
	}
	return img, res, nil
}

func put16(b []byte, v uint16) { binary.BigEndian.PutUint16(b, v) }
func put32(b []byte, v uint32) { binary.BigEndian.PutUint32(b, v) }

func writeClassicExtents(dst []byte, exts []extent) {
	for i := 0; i < 3 && i < len(exts); i++ {
		put16(dst[i*4:i*4+2], uint16(exts[i].start))
		put16(dst[i*4+2:i*4+4], uint16(exts[i].count))
	}
}

// ---------- Classic HFS B-tree builder ----------

type btEntry struct {
	parent uint32
	name   []byte
	key    []byte
	data   []byte
}

func makeCatalogKey(parent uint32, name []byte) []byte {
	k := make([]byte, 7+len(name))
	k[0] = byte(6 + len(name))
	k[1] = 0
	put32(k[2:6], parent)
	k[6] = byte(len(name))
	copy(k[7:], name)
	return k
}

func makeCatalogDirRecord(it *srcItem) []byte {
	d := make([]byte, 70)
	d[0] = cdrDir
	put16(d[4:6], it.valence)
	put32(d[6:10], it.cnid)
	put32(d[10:14], it.created)
	put32(d[14:18], it.modified)
	put32(d[18:22], it.backup)
	copy(d[22:38], it.finderInfo[0:16])
	copy(d[38:54], it.finderInfo[16:32])
	return d
}

func makeCatalogThreadRecord(it *srcItem) []byte {
	d := make([]byte, 46)
	d[0] = cdrThread
	put32(d[10:14], it.parentCNID)
	d[14] = byte(len(it.name))
	copy(d[15:], it.name)
	return d
}

func makeCatalogFileRecord(it *srcItem) []byte {
	d := make([]byte, 102)
	d[0] = cdrFile
	copy(d[4:20], it.finderInfo[0:16])
	put32(d[20:24], it.cnid)
	put32(d[26:30], uint32(len(it.data)))
	put32(d[30:34], it.dataPhys)
	put32(d[36:40], uint32(len(it.rsrc)))
	put32(d[40:44], it.rsrcPhys)
	put32(d[44:48], it.created)
	put32(d[48:52], it.modified)
	put32(d[52:56], it.backup)
	copy(d[56:72], it.finderInfo[16:32])
	writeClassicExtents(d[74:86], it.dataExt)
	writeClassicExtents(d[86:98], it.rsrcExt)
	return d
}

func buildCatalogBTree(items []*srcItem) []byte {
	recs := make([]btEntry, 0, len(items)*2)
	for _, it := range items {
		if it.isDir {
			recs = append(recs, btEntry{
				parent: it.parentCNID,
				name:   it.name,
				key:    makeCatalogKey(it.parentCNID, it.name),
				data:   makeCatalogDirRecord(it),
			})
			recs = append(recs, btEntry{
				parent: it.cnid,
				name:   nil,
				key:    makeCatalogKey(it.cnid, nil),
				data:   makeCatalogThreadRecord(it),
			})
		} else {
			recs = append(recs, btEntry{
				parent: it.parentCNID,
				name:   it.name,
				key:    makeCatalogKey(it.parentCNID, it.name),
				data:   makeCatalogFileRecord(it),
			})
		}
	}
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].parent != recs[j].parent {
			return recs[i].parent < recs[j].parent
		}
		return hfsCompareNames(recs[i].name, recs[j].name) < 0
	})
	return packClassicBTree(recs, 37)
}

func buildExtentsBTree(recs []btEntry) []byte {
	return packClassicBTree(recs, 7)
}

func encodeLeafRecord(key, data []byte) []byte {
	kl := len(key)
	pad := kl % 2
	out := make([]byte, kl+pad+len(data))
	copy(out, key)
	copy(out[kl+pad:], data)
	return out
}

func encodeIndexRecord(firstKey []byte, maxKeyLen int, childNode uint32) []byte {
	// Classic HFS index keys are fixed-length: keyLen byte = maxKeyLen, followed by maxKeyLen bytes.
	keyBytes := 1 + maxKeyLen
	if keyBytes%2 == 1 {
		keyBytes++
	}
	out := make([]byte, keyBytes+4)
	out[0] = byte(maxKeyLen)
	if len(firstKey) > 1 {
		n := len(firstKey) - 1
		if n > maxKeyLen {
			n = maxKeyLen
		}
		copy(out[1:1+n], firstKey[1:1+n])
	}
	put32(out[keyBytes:keyBytes+4], childNode)
	return out
}

func packNode(nodeType byte, height byte, fLink, bLink uint32, rawRecs [][]byte) []byte {
	node := make([]byte, sectorSize)
	put32(node[0:4], fLink)
	put32(node[4:8], bLink)
	node[8] = nodeType
	node[9] = height
	put16(node[10:12], uint16(len(rawRecs)))
	off := 14
	for i, r := range rawRecs {
		put16(node[sectorSize-2*(i+1):sectorSize-2*i], uint16(off))
		copy(node[off:], r)
		off += len(r)
	}
	put16(node[sectorSize-2*(len(rawRecs)+1):sectorSize-2*len(rawRecs)], uint16(off))
	return node
}

// packClassicBTree builds a complete 512-byte-node Classic HFS B-tree
// (Header node, optional chained Map nodes if >2048 nodes, Leaf nodes,
// and Index levels up to a single root node).
func packClassicBTree(recs []btEntry, maxKeyLen int) []byte {
	if len(recs) == 0 {
		return buildHeaderOnlyBTree(maxKeyLen)
	}

	// Pack sorted records into leaf nodes.
	type builtNode struct {
		nodeNum  uint32
		firstKey []byte
		rawRecs  [][]byte
	}
	var leaves []builtNode
	var cur [][]byte
	var curFirst []byte
	usedBytes := 14 + 2 // descriptor + free-space offset
	for _, r := range recs {
		enc := encodeLeafRecord(r.key, r.data)
		if len(cur) > 0 && usedBytes+len(enc)+2 > sectorSize {
			leaves = append(leaves, builtNode{firstKey: curFirst, rawRecs: cur})
			cur = nil
			curFirst = nil
			usedBytes = 14 + 2
		}
		if len(cur) == 0 {
			curFirst = r.key
		}
		cur = append(cur, enc)
		usedBytes += len(enc) + 2
	}
	if len(cur) > 0 {
		leaves = append(leaves, builtNode{firstKey: curFirst, rawRecs: cur})
	}

	// Node 0 is the header node. Assign leaf node numbers starting at 1.
	nextNode := uint32(1)
	for i := range leaves {
		leaves[i].nodeNum = nextNode
		nextNode++
	}
	firstLeaf := leaves[0].nodeNum
	lastLeaf := leaves[len(leaves)-1].nodeNum

	// Build index levels if there is more than one leaf.
	type levelSpec struct {
		height byte
		nodes  []builtNode
	}
	var indexLevels []levelSpec
	children := leaves
	depth := uint16(1)
	for len(children) > 1 {
		depth++
		var idxNodes []builtNode
		var curIdx [][]byte
		var curFirst []byte
		used := 14 + 2
		for _, ch := range children {
			enc := encodeIndexRecord(ch.firstKey, maxKeyLen, ch.nodeNum)
			if len(curIdx) > 0 && used+len(enc)+2 > sectorSize {
				idxNodes = append(idxNodes, builtNode{nodeNum: nextNode, firstKey: curFirst, rawRecs: curIdx})
				nextNode++
				curIdx = nil
				curFirst = nil
				used = 14 + 2
			}
			if len(curIdx) == 0 {
				curFirst = ch.firstKey
			}
			curIdx = append(curIdx, enc)
			used += len(enc) + 2
		}
		if len(curIdx) > 0 {
			idxNodes = append(idxNodes, builtNode{nodeNum: nextNode, firstKey: curFirst, rawRecs: curIdx})
			nextNode++
		}
		indexLevels = append(indexLevels, levelSpec{height: byte(depth), nodes: idxNodes})
		children = idxNodes
	}
	rootNode := children[0].nodeNum

	// If total nodes > 2048, append map nodes to hold the extra allocation bits.
	var mapNodeNums []uint32
	for {
		capBits := uint32(256*8 + len(mapNodeNums)*494*8)
		if nextNode <= capBits {
			break
		}
		mapNodeNums = append(mapNodeNums, nextNode)
		nextNode++
	}
	totalNodes := nextNode

	buf := make([]byte, int(totalNodes)*sectorSize)

	// Build Header node (node 0).
	hdrRec := make([]byte, 106)
	put16(hdrRec[0:2], depth)
	put32(hdrRec[2:6], rootNode)
	put32(hdrRec[6:10], uint32(len(recs)))
	put32(hdrRec[10:14], firstLeaf)
	put32(hdrRec[14:18], lastLeaf)
	put16(hdrRec[18:20], sectorSize)
	put16(hdrRec[20:22], uint16(maxKeyLen))
	put32(hdrRec[22:26], totalNodes)
	put32(hdrRec[26:30], 0) // free nodes
	userRec := make([]byte, 128)
	mapRec := make([]byte, 256)
	for n := uint32(0); n < totalNodes && n < 256*8; n++ {
		mapRec[n/8] |= 1 << (7 - (n % 8))
	}
	hdrFLink := uint32(0)
	if len(mapNodeNums) > 0 {
		hdrFLink = mapNodeNums[0]
	}
	copy(buf[0:sectorSize], packNode(nodeHeader, 0, hdrFLink, 0, [][]byte{hdrRec, userRec, mapRec}))

	// Write leaf nodes with doubly-linked forward/backward pointers.
	for i, lf := range leaves {
		var fLink, bLink uint32
		if i > 0 {
			bLink = leaves[i-1].nodeNum
		}
		if i+1 < len(leaves) {
			fLink = leaves[i+1].nodeNum
		}
		off := int(lf.nodeNum) * sectorSize
		copy(buf[off:off+sectorSize], packNode(nodeLeaf, 1, fLink, bLink, lf.rawRecs))
	}

	// Write index nodes.
	for _, lvl := range indexLevels {
		for i, ix := range lvl.nodes {
			var fLink, bLink uint32
			if i > 0 {
				bLink = lvl.nodes[i-1].nodeNum
			}
			if i+1 < len(lvl.nodes) {
				fLink = lvl.nodes[i+1].nodeNum
			}
			off := int(ix.nodeNum) * sectorSize
			copy(buf[off:off+sectorSize], packNode(nodeIndex, lvl.height, fLink, bLink, ix.rawRecs))
		}
	}

	// Write any extra map nodes.
	for i, mn := range mapNodeNums {
		var fLink uint32
		if i+1 < len(mapNodeNums) {
			fLink = mapNodeNums[i+1]
		}
		mrec := make([]byte, 494)
		baseBit := uint32(256*8 + i*494*8)
		for bit := uint32(0); bit < 494*8 && baseBit+bit < totalNodes; bit++ {
			mrec[bit/8] |= 1 << (7 - (bit % 8))
		}
		off := int(mn) * sectorSize
		copy(buf[off:off+sectorSize], packNode(nodeMap, 0, fLink, 0, [][]byte{mrec}))
	}

	return buf
}

func buildHeaderOnlyBTree(maxKeyLen int) []byte {
	hdrRec := make([]byte, 106)
	put16(hdrRec[18:20], sectorSize)
	put16(hdrRec[20:22], uint16(maxKeyLen))
	put32(hdrRec[22:26], 1)
	put32(hdrRec[26:30], 0)
	userRec := make([]byte, 128)
	mapRec := make([]byte, 256)
	mapRec[0] = 0x80 // node 0 allocated
	return packNode(nodeHeader, 0, 0, 0, [][]byte{hdrRec, userRec, mapRec})
}

// wrapDC42 wraps a raw HFS image in a Disk Copy 4.2 container (84-byte header).
func wrapDC42(volNameMac, raw []byte) []byte {
	out := make([]byte, 84+len(raw))
	name := volNameMac
	if len(name) > 63 {
		name = name[:63]
	}
	out[0] = byte(len(name))
	copy(out[1:1+len(name)], name)
	put32(out[64:68], uint32(len(raw)))
	put32(out[68:72], 0) // tagSize
	put32(out[72:76], dc42Checksum(raw))
	put32(out[76:80], 0) // tagChecksum

	// Disk encoding & format byte matching standard floppy sizes.
	switch len(raw) {
	case 400 * 1024:
		out[80] = 0x00 // 400K GCR
		out[81] = 0x12
	case 800 * 1024:
		out[80] = 0x01 // 800K GCR
		out[81] = 0x22
	case 720 * 1024:
		out[80] = 0x02 // 720K MFM
		out[81] = 0x22
	default:
		out[80] = 0x03 // 1440K MFM (or generic)
		out[81] = 0x22
	}
	put16(out[82:84], 0x0100) // DC42 magic
	copy(out[84:], raw)
	return out
}

func dc42Checksum(data []byte) uint32 {
	var sum uint32
	for i := 0; i+1 < len(data); i += 2 {
		sum += uint32(be16(data[i : i+2]))
		sum = (sum >> 1) | (sum << 31)
	}
	return sum
}
