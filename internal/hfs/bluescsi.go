package hfs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// BlueSCSI / ZuluSCSI image kind constants.
const (
	BlueSCSIKindHD = "hd"
	BlueSCSIKindCD = "cd"

	BlueSCSISectorSizeHD = 512
	BlueSCSISectorSizeCD = 2048
)

// BlueSCSIOptions configures PrepareBlueSCSI.
type BlueSCSIOptions struct {
	// OutDir is the directory where the BlueSCSI image will be written.
	// Empty defaults to the parent directory of src.
	OutDir string
	// Kind is "hd" (default, 512-byte sectors, .hda) or "cd" (2048-byte sectors, .iso).
	Kind string
	// SCSIID is the SCSI target ID (0..6). When SCSIIDSet is false, defaults
	// to 1 for "hd" and 3 for "cd".
	SCSIID    int
	SCSIIDSet bool
	// Label is used in the canonical filename (HDx0_512_<Label>.hda or
	// CDx0_2048_<Label>.iso). Sanitized to ASCII alphanumeric, '-', and '_'.
	Label string
	// VolumeName sets the Classic HFS volume name when Kind == "hd".
	// Empty defaults to the source volume name (for images) or folder name.
	VolumeName string
	// Size sets the Classic HFS image size when Kind == "hd" ("auto", "20M",
	// "40M", "100M", "250M", etc.). Ignored for Kind == "cd".
	Size string
	// StripDesktop omits stale Desktop DB / Desktop DF / Desktop files at the
	// volume root when packing/repacking a hard disk image.
	StripDesktop bool
	// Overwrite allows the prepared image to replace an existing file.
	// By default PrepareBlueSCSI refuses when the output already exists.
	Overwrite bool
	// Filesystem selects "hfs" (default, Classic HFS) or "hfs+" (Mac OS Extended)
	// when Kind == "hd".
	Filesystem string
	// Bootable wraps the hard disk image in an Apple Partition Map with the
	// experimental built-in clean-room 68k SCSI driver (unless DriverPath is set)
	// and writes Classic HFS boot blocks.
	Bootable bool
	// DriverPath supplies a custom 68k/PowerPC SCSI driver binary for an
	// Apple_Driver / Apple_Driver43 partition (implies APM partitioning).
	DriverPath string
	// DriverType selects the APM driver partition type ("auto", "68k", "ppc").
	DriverType string
	// Bless controls System Folder blessing ("auto", "none", or relative path).
	Bless string
	// Backend controls how Mac metadata/forks are read when src is a folder
	// ("auto", "xattr", "appledouble", "dotunderscore", "plain").
	Backend string
}

// BlueSCSIResult summarizes a prepared BlueSCSI / ZuluSCSI SD-card image.
type BlueSCSIResult struct {
	Source              string `json:"src"`
	Output              string `json:"output"`
	Filename            string `json:"filename"`
	Kind                string `json:"kind"`
	SCSIID              int    `json:"scsi_id"`
	SectorSize          int    `json:"sector_size"`
	Label               string `json:"label"`
	SourceType          string `json:"source_type"`
	SourceContainer     string `json:"source_container,omitempty"`
	VolumeName          string `json:"volume_name,omitempty"`
	Filesystem          string `json:"filesystem,omitempty"`
	Partitioned         bool   `json:"partitioned,omitempty"`
	Bootable            bool   `json:"bootable,omitempty"`
	Driver              string `json:"driver,omitempty"`
	BlessedFolder       string `json:"blessed_folder,omitempty"`
	BlessedCNID         uint32 `json:"blessed_cnid,omitempty"`
	ImageSize           int64  `json:"image_size"`
	AllocationBlockSize uint32 `json:"allocation_block_size,omitempty"`
	AllocationBlocks    uint32 `json:"allocation_blocks,omitempty"`
	FreeBlocks          uint32 `json:"free_blocks,omitempty"`
	Files               int    `json:"files,omitempty"`
	Folders             int    `json:"folders,omitempty"`
	DataBytes           int64  `json:"data_bytes,omitempty"`
	ResourceBytes       int64  `json:"resource_bytes,omitempty"`
	StripDesktop        bool   `json:"strip_desktop,omitempty"`
}

// SanitizeBlueSCSILabel cleans a label for BlueSCSI/ZuluSCSI filenames,
// keeping only ASCII letters, digits, '-', and '_'.
func SanitizeBlueSCSILabel(label, kind string) string {
	label = strings.TrimSpace(label)
	var b strings.Builder
	lastUnderscore := false
	for _, r := range label {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
			lastUnderscore = (r == '_')
		default:
			if !lastUnderscore && b.Len() > 0 {
				b.WriteByte('_')
				lastUnderscore = true
			}
		}
	}
	s := strings.Trim(b.String(), "_-")
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "_-")
	}
	if s == "" {
		if strings.ToLower(strings.TrimSpace(kind)) == BlueSCSIKindCD {
			return "MacCD"
		}
		return "MacHD"
	}
	return s
}

// ValidateBlueSCSIID checks that id is a valid Classic Mac SCSI target ID (0..6).
// ID 7 is reserved for the Macintosh host initiator.
func ValidateBlueSCSIID(id int) error {
	if id < 0 || id > 6 {
		return fmt.Errorf("invalid SCSI ID %d (must be 0..6; ID 7 is reserved for the Mac)", id)
	}
	return nil
}

// BlueSCSIFilename returns the canonical BlueSCSI/ZuluSCSI filename for kind,
// SCSI ID (0..6), and label.
func BlueSCSIFilename(kind string, id int, label string) (string, int, string, error) {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		k = BlueSCSIKindHD
	}
	if err := ValidateBlueSCSIID(id); err != nil {
		return "", 0, "", err
	}
	safe := SanitizeBlueSCSILabel(label, k)
	switch k {
	case BlueSCSIKindHD:
		return fmt.Sprintf("HD%d0_512_%s.hda", id, safe), BlueSCSISectorSizeHD, safe, nil
	case BlueSCSIKindCD:
		return fmt.Sprintf("CD%d0_2048_%s.iso", id, safe), BlueSCSISectorSizeCD, safe, nil
	default:
		return "", 0, "", fmt.Errorf("unknown BlueSCSI kind %q (want hd or cd)", kind)
	}
}

func defaultLabelFromPath(src string, isDir bool) string {
	base := filepath.Base(filepath.Clean(src))
	if !isDir {
		ext := filepath.Ext(base)
		if ext != "" && len(ext) < len(base) {
			base = strings.TrimSuffix(base, ext)
		}
	}
	return base
}

// PrepareBlueSCSI converts a source folder or existing disk image (.dsk, .img,
// .dc42, .dmg, .ndif, .toast, .iso) into a canonically named BlueSCSI/ZuluSCSI
// SD-card image (HD<id>0_512_<Label>.hda or CD<id>0_2048_<Label>.iso).
func PrepareBlueSCSI(src string, opts BlueSCSIOptions) (BlueSCSIResult, error) {
	if strings.TrimSpace(src) == "" {
		return BlueSCSIResult{}, errors.New("bluescsi needs a source folder or disk image")
	}
	kind := strings.ToLower(strings.TrimSpace(opts.Kind))
	if kind == "" {
		kind = BlueSCSIKindHD
	}
	if kind != BlueSCSIKindHD && kind != BlueSCSIKindCD {
		return BlueSCSIResult{}, fmt.Errorf("unknown BlueSCSI kind %q (want hd or cd)", opts.Kind)
	}

	id := opts.SCSIID
	if !opts.SCSIIDSet {
		if kind == BlueSCSIKindCD {
			id = 3
		} else {
			id = 1
		}
	}
	if err := ValidateBlueSCSIID(id); err != nil {
		return BlueSCSIResult{}, err
	}

	st, err := os.Stat(src)
	if err != nil {
		return BlueSCSIResult{}, err
	}
	if !st.IsDir() && !st.Mode().IsRegular() {
		return BlueSCSIResult{}, fmt.Errorf("%s is neither a folder nor a regular file", src)
	}

	outDir := strings.TrimSpace(opts.OutDir)
	if outDir == "" {
		outDir = filepath.Dir(filepath.Clean(src))
	}
	if ost, err := os.Stat(outDir); err == nil {
		if !ost.IsDir() {
			return BlueSCSIResult{}, fmt.Errorf("output directory %s exists and is not a directory", outDir)
		}
	} else if !os.IsNotExist(err) {
		return BlueSCSIResult{}, err
	}

	if kind == BlueSCSIKindCD {
		if st.IsDir() {
			return BlueSCSIResult{}, errors.New("CD-ROM mode (--kind cd) requires an existing disc image (.toast, .iso, .dmg, .img), not a folder")
		}
		labelRaw := strings.TrimSpace(opts.Label)
		if labelRaw == "" {
			labelRaw = defaultLabelFromPath(src, false)
		}
		filename, sectorSz, safeLabel, err := BlueSCSIFilename(kind, id, labelRaw)
		if err != nil {
			return BlueSCSIResult{}, err
		}
		outPath := filepath.Join(outDir, filename)
		size, container, err := normalizeImageToRaw(src, outPath, BlueSCSISectorSizeCD, opts.Overwrite)
		if err != nil {
			return BlueSCSIResult{}, err
		}
		return BlueSCSIResult{
			Source:          src,
			Output:          outPath,
			Filename:        filename,
			Kind:            BlueSCSIKindCD,
			SCSIID:          id,
			SectorSize:      sectorSz,
			Label:           safeLabel,
			SourceType:      "image",
			SourceContainer: container,
			ImageSize:       size,
		}, nil
	}

	// Hard disk mode (kind == "hd").
	if st.IsDir() {
		labelRaw := strings.TrimSpace(opts.Label)
		if labelRaw == "" {
			labelRaw = strings.TrimSpace(opts.VolumeName)
		}
		if labelRaw == "" {
			labelRaw = defaultLabelFromPath(src, true)
		}
		filename, sectorSz, safeLabel, err := BlueSCSIFilename(kind, id, labelRaw)
		if err != nil {
			return BlueSCSIResult{}, err
		}
		outPath := filepath.Join(outDir, filename)
		volName := strings.TrimSpace(opts.VolumeName)
		if volName == "" {
			volName = strings.TrimSpace(opts.Label)
		}
		hdFormat := FormatRaw
		if opts.Bootable || opts.DriverPath != "" {
			hdFormat = FormatAPM
		}
		cres, err := Create(src, outPath, CreateOptions{
			VolumeName:     volName,
			Filesystem:     opts.Filesystem,
			Size:           opts.Size,
			Format:         hdFormat,
			Bootable:       opts.Bootable,
			DriverPath:     opts.DriverPath,
			DriverType:     opts.DriverType,
			Bless:          opts.Bless,
			Backend:        opts.Backend,
			ExcludeDesktop: opts.StripDesktop,
			Overwrite:      opts.Overwrite,
		})
		if err != nil {
			return BlueSCSIResult{}, err
		}
		return BlueSCSIResult{
			Source:              src,
			Output:              outPath,
			Filename:            filename,
			Kind:                BlueSCSIKindHD,
			SCSIID:              id,
			SectorSize:          sectorSz,
			Label:               safeLabel,
			SourceType:          "folder",
			VolumeName:          cres.VolumeName,
			Filesystem:          cres.Filesystem,
			Partitioned:         cres.Partitioned,
			Bootable:            cres.Bootable,
			Driver:              cres.Driver,
			BlessedFolder:       cres.BlessedFolder,
			BlessedCNID:         cres.BlessedCNID,
			ImageSize:           cres.ImageSize,
			AllocationBlockSize: cres.AllocationBlockSize,
			AllocationBlocks:    cres.AllocationBlocks,
			FreeBlocks:          cres.FreeBlocks,
			Files:               cres.Files,
			Folders:             cres.Folders,
			DataBytes:           cres.DataBytes,
			ResourceBytes:       cres.ResourceBytes,
			StripDesktop:        opts.StripDesktop,
		}, nil
	}

	// Source is an existing disk image: open, extract with full Mac forks into
	// a temp dir, and repack as a clean raw Classic HFS .hda image.
	v, err := Open(src)
	if err != nil {
		return BlueSCSIResult{}, err
	}
	info := v.Info()
	volName := strings.TrimSpace(opts.VolumeName)
	if volName == "" {
		volName = info.VolumeName
	}
	labelRaw := strings.TrimSpace(opts.Label)
	if labelRaw == "" {
		if volName != "" {
			labelRaw = volName
		} else {
			labelRaw = defaultLabelFromPath(src, false)
		}
	}
	filename, sectorSz, safeLabel, err := BlueSCSIFilename(kind, id, labelRaw)
	if err != nil {
		v.Close()
		return BlueSCSIResult{}, err
	}

	tmpDir, err := os.MkdirTemp("", "resfork-bluescsi-*")
	if err != nil {
		v.Close()
		return BlueSCSIResult{}, err
	}
	defer os.RemoveAll(tmpDir)

	_, xerr := v.Extract(tmpDir, fork.StyleDotUnderscore, ExtractOptions{SidecarStyle: fork.StyleDotUnderscore})
	v.Close()
	if xerr != nil {
		return BlueSCSIResult{}, fmt.Errorf("extract source image: %w", xerr)
	}

	outPath := filepath.Join(outDir, filename)
	hdFormat := FormatRaw
	if opts.Bootable || opts.DriverPath != "" {
		hdFormat = FormatAPM
	}
	cres, err := Create(tmpDir, outPath, CreateOptions{
		VolumeName:     volName,
		Filesystem:     opts.Filesystem,
		Size:           opts.Size,
		Format:         hdFormat,
		Bootable:       opts.Bootable,
		DriverPath:     opts.DriverPath,
		Bless:          opts.Bless,
		Backend:        fork.StyleDotUnderscore,
		ExcludeDesktop: opts.StripDesktop,
		Overwrite:      opts.Overwrite,
	})
	if err != nil {
		return BlueSCSIResult{}, err
	}
	return BlueSCSIResult{
		Source:              src,
		Output:              outPath,
		Filename:            filename,
		Kind:                BlueSCSIKindHD,
		SCSIID:              id,
		SectorSize:          sectorSz,
		Label:               safeLabel,
		SourceType:          "image",
		SourceContainer:     info.Container,
		VolumeName:          cres.VolumeName,
		Filesystem:          cres.Filesystem,
		Partitioned:         cres.Partitioned,
		Bootable:            cres.Bootable,
		Driver:              cres.Driver,
		BlessedFolder:       cres.BlessedFolder,
		BlessedCNID:         cres.BlessedCNID,
		ImageSize:           cres.ImageSize,
		AllocationBlockSize: cres.AllocationBlockSize,
		AllocationBlocks:    cres.AllocationBlocks,
		FreeBlocks:          cres.FreeBlocks,
		Files:               cres.Files,
		Folders:             cres.Folders,
		DataBytes:           cres.DataBytes,
		ResourceBytes:       cres.ResourceBytes,
		StripDesktop:        opts.StripDesktop,
	}, nil
}

// normalizeImageToRaw writes a raw sector-aligned disk image from a UDIF .dmg,
// Disk Copy 6 NDIF, Disk Copy 4.2 .dc42, or raw .toast/.iso/.img file.
func normalizeImageToRaw(srcPath, outPath string, sectorAlign int64, overwrite bool) (int64, string, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, "", err
	}
	if st.Size() == 0 {
		return 0, "", errors.New("source image is empty")
	}

	var (
		srcReader io.Reader
		srcSize   int64
		container string
	)

	// 0. Disk image wrapped in MacBinary, BinHex, or AppleSingle: decode the
	// wrapper and normalize the image stored inside it.
	if w, ok, werr := readWrappedImage(srcPath); ok {
		if werr != nil {
			return 0, "", werr
		}
		data, inner, nerr := normalizeWrappedImage(w, srcPath)
		if nerr != nil {
			return 0, "", nerr
		}
		srcReader = data
		srcSize = int64(data.Len())
		container = inner
	}

	// 1. Check for Disk Copy 6 NDIF ('bcem' in attached resource fork).
	if srcReader == nil {
		if obj, lerr := fork.Load(srcPath); lerr == nil && obj != nil && len(obj.Meta.ResourceFork) > 0 {
			if bcem, hasBCEM, berr := extractRsrcByType(obj.Meta.ResourceFork, "bcem"); berr == nil && hasBCEM {
				bmr, perr := parseBCEM(f, st.Size(), bcem)
				if perr != nil && isSegmentedNDIFErr(perr) {
					var joined []io.Closer
					bmr, joined, perr = joinSegmentedNDIF(srcPath)
					defer multiCloser(joined).Close()
				}
				if perr != nil {
					return 0, "", perr
				}
				srcReader = io.NewSectionReader(bmr, 0, bmr.size)
				srcSize = bmr.size
				container = ContainerNDIF
			} else if hasBCMSeg(obj.Meta.ResourceFork) {
				bmr, joined, perr := joinSegmentedNDIF(srcPath)
				defer multiCloser(joined).Close()
				if perr != nil {
					return 0, "", perr
				}
				srcReader = io.NewSectionReader(bmr, 0, bmr.size)
				srcSize = bmr.size
				container = ContainerNDIF
			}
		}

		// 2. Check for UDIF (.dmg).
		if srcReader == nil && isUDIF(f, st.Size()) {
			bmr, uerr := openUDIF(f, st.Size())
			if uerr != nil {
				return 0, "", uerr
			}
			srcReader = io.NewSectionReader(bmr, 0, bmr.size)
			srcSize = bmr.size
			container = ContainerUDIF
		}

		// 3. Check for Disk Copy 4.2 wrapper (84-byte header).
		if srcReader == nil && st.Size() >= 84 {
			hdr := make([]byte, 84)
			if m, rerr := f.ReadAt(hdr, 0); (rerr == nil || rerr == io.EOF) && m == 84 {
				nameLen := int(hdr[0])
				dataSize := int64(be32(hdr[64:68]))
				tagSize := int64(be32(hdr[68:72]))
				if nameLen <= 63 && be16(hdr[82:84]) == 0x0100 && dataSize > 0 && 84+dataSize+tagSize == st.Size() {
					srcReader = io.NewSectionReader(f, 84, dataSize)
					srcSize = dataSize
					container = ContainerDiskCopy
				}
			}
		}

	}

	// 4. Fallback: raw .toast / .iso / .img.
	if srcReader == nil {
		srcReader = io.NewSectionReader(f, 0, st.Size())
		srcSize = st.Size()
		container = ContainerRaw
	}

	if err := os.MkdirAll(filepath.Dir(filepath.Clean(outPath)), 0o755); err != nil {
		return 0, "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(filepath.Clean(outPath)), ".resfork-bluescsi-*.tmp")
	if err != nil {
		return 0, "", err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	written, err := io.Copy(tmp, srcReader)
	if err != nil {
		_ = tmp.Close()
		return 0, "", err
	}
	if written != srcSize {
		_ = tmp.Close()
		return 0, "", io.ErrUnexpectedEOF
	}
	if sectorAlign > 0 && written%sectorAlign != 0 {
		pad := sectorAlign - (written % sectorAlign)
		if _, err := tmp.Write(make([]byte, pad)); err != nil {
			_ = tmp.Close()
			return 0, "", err
		}
		written += pad
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return 0, "", err
	}
	if err := tmp.Close(); err != nil {
		return 0, "", err
	}
	_ = os.Chmod(tmpPath, 0o644)
	if !overwrite {
		if err := fork.CheckNewOutput(outPath); err != nil {
			return 0, "", err
		}
	}
	if err := fork.CommitTemp(tmpPath, outPath, overwrite); err != nil {
		return 0, "", err
	}
	cleanup = false
	return written, container, nil
}

// normalizeWrappedImage turns the image stored inside a decoded MacBinary,
// BinHex, or AppleSingle wrapper into raw sectors, handling NDIF (using the
// wrapped resource fork), UDIF, and Disk Copy 4.2 images.
func normalizeWrappedImage(w *wrappedImage, path string) (*bytes.Buffer, string, error) {
	var (
		r    io.ReaderAt = bytes.NewReader(w.data)
		size             = int64(len(w.data))
		kind             = ContainerRaw
	)
	switch {
	case hasBCEM(w.rsrc):
		bcem, _, err := extractRsrcByType(w.rsrc, "bcem")
		if err != nil {
			return nil, "", fmt.Errorf("ndif: parse resource fork: %w", err)
		}
		bmr, err := parseBCEM(r, size, bcem)
		if err != nil && isSegmentedNDIFErr(err) {
			var joined []io.Closer
			bmr, joined, err = joinSegmentedNDIF(path)
			defer multiCloser(joined).Close()
		}
		if err != nil {
			return nil, "", err
		}
		r, size, kind = bmr, bmr.size, ContainerNDIF
	case hasBCMSeg(w.rsrc):
		bmr, joined, err := joinSegmentedNDIF(path)
		defer multiCloser(joined).Close()
		if err != nil {
			return nil, "", err
		}
		r, size, kind = bmr, bmr.size, ContainerNDIF
	case isUDIF(r, size):
		bmr, err := openUDIF(r, size)
		if err != nil {
			return nil, "", err
		}
		r, size, kind = bmr, bmr.size, ContainerUDIF
	case size >= 84:
		hdr := make([]byte, 84)
		if m, rerr := r.ReadAt(hdr, 0); (rerr == nil || rerr == io.EOF) && m == 84 {
			nameLen := int(hdr[0])
			dataSize := int64(be32(hdr[64:68]))
			tagSize := int64(be32(hdr[68:72]))
			if nameLen <= 63 && be16(hdr[82:84]) == 0x0100 && dataSize > 0 && 84+dataSize+tagSize == size {
				r, size, kind = io.NewSectionReader(r, 84, dataSize), dataSize, ContainerDiskCopy
			}
		}
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, io.NewSectionReader(r, 0, size)); err != nil {
		return nil, "", err
	}
	if int64(buf.Len()) != size {
		return nil, "", io.ErrUnexpectedEOF
	}
	return &buf, kind, nil
}
