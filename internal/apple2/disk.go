// Package apple2 reads ProDOS and DOS 3.3 disk images (.po, .do, .dsk,
// .2mg/.2img), unpacks ShrinkIt/NuFX and Binary II archives, converts disk
// image sector order, looks up Apple II file types, and previews Apple II text.
package apple2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Disk geometry and format limits.
const (
	BlockSize          = 512
	SectorSize         = 256
	Tracks140K         = 35
	SectorsPerTrack    = 16
	Size140K           = Tracks140K * SectorsPerTrack * SectorSize // 143,360 bytes (280 blocks)
	Size160K           = 40 * SectorsPerTrack * SectorSize         // 163,840 bytes (40-track DOS)
	Size800K           = 1600 * BlockSize                          // 819,200 bytes
	MaxProDOSBlocks    = 65535
	MaxProDOSImageSize = MaxProDOSBlocks * BlockSize // 33,553,920 bytes (< 32 MiB)
	MaxImageReadSize   = 64 << 20

	Header2IMGLen = 64
	Magic2IMG     = "2IMG"

	// 2IMG image format codes.
	ImgFmtDOSOrder    = 0
	ImgFmtProDOSOrder = 1
	ImgFmtNIB         = 2
)

// Sector-order constants.
const (
	OrderProDOS = "prodos"
	OrderDOS    = "dos"
)

// Filesystem constants.
const (
	FSProDOS = "prodos"
	FSDOS33  = "dos33"
	FSHFS    = "hfs"
)

var (
	ErrUnknownFormat = errors.New("unrecognized Apple II disk image format")
	ErrUnsupported   = errors.New("unsupported Apple II disk image format")
	ErrCorrupt       = errors.New("corrupt Apple II disk image")
)

// prodosBlockToDOSSectors maps a ProDOS block index within a 16-sector track
// (0..7) to the pair of DOS 3.3 logical sector numbers [firstHalf, secondHalf].
var prodosBlockToDOSSectors = [8][2]int{
	{0, 14},
	{13, 12},
	{11, 10},
	{9, 8},
	{7, 6},
	{5, 4},
	{3, 2},
	{1, 15},
}

// dosSectorToProDOSHalf maps a DOS 3.3 logical sector (0..15) to its
// 256-byte half-block offset (0..15) within a ProDOS-ordered track.
var dosSectorToProDOSHalf = [16]int{
	0, 14, 13, 12, 11, 10, 9, 8,
	7, 6, 5, 4, 3, 2, 1, 15,
}

// Header2IMG is the 64-byte Universal Disk Image (.2mg/.2img) header.
type Header2IMG struct {
	Creator       string
	HeaderLen     uint16
	Version       uint16
	ImageFormat   uint32
	Flags         uint32
	ProDOSBlocks  uint32
	DataOffset    uint32
	DataLen       uint32
	CommentOffset uint32
	CommentLen    uint32
	CreatorOffset uint32
	CreatorLen    uint32
	Comment       string
}

// Parse2IMG parses a 2IMG header and returns the header and raw image data.
func Parse2IMG(b []byte) (Header2IMG, []byte, error) {
	if len(b) < Header2IMGLen || string(b[0:4]) != Magic2IMG {
		return Header2IMG{}, nil, fmt.Errorf("%w: not a 2IMG file", ErrUnknownFormat)
	}
	h := Header2IMG{
		Creator:       string(b[4:8]),
		HeaderLen:     binary.LittleEndian.Uint16(b[8:10]),
		Version:       binary.LittleEndian.Uint16(b[10:12]),
		ImageFormat:   binary.LittleEndian.Uint32(b[12:16]),
		Flags:         binary.LittleEndian.Uint32(b[16:20]),
		ProDOSBlocks:  binary.LittleEndian.Uint32(b[20:24]),
		DataOffset:    binary.LittleEndian.Uint32(b[24:28]),
		DataLen:       binary.LittleEndian.Uint32(b[28:32]),
		CommentOffset: binary.LittleEndian.Uint32(b[32:36]),
		CommentLen:    binary.LittleEndian.Uint32(b[36:40]),
		CreatorOffset: binary.LittleEndian.Uint32(b[40:44]),
		CreatorLen:    binary.LittleEndian.Uint32(b[44:48]),
	}
	if h.HeaderLen < Header2IMGLen || uint64(h.HeaderLen) > uint64(len(b)) {
		return h, nil, fmt.Errorf("%w: invalid 2IMG header length %d", ErrCorrupt, h.HeaderLen)
	}
	if h.DataOffset == 0 {
		h.DataOffset = uint32(h.HeaderLen)
	}
	if h.DataLen == 0 && uint64(h.DataOffset) <= uint64(len(b)) {
		h.DataLen = uint32(uint64(len(b)) - uint64(h.DataOffset))
	}
	end := uint64(h.DataOffset) + uint64(h.DataLen)
	if end > uint64(len(b)) || end < uint64(h.DataOffset) {
		return h, nil, fmt.Errorf("%w: 2IMG data range [%d..%d] exceeds file size %d", ErrCorrupt, h.DataOffset, end, len(b))
	}
	if h.CommentLen > 0 && uint64(h.CommentOffset)+uint64(h.CommentLen) <= uint64(len(b)) {
		h.Comment = strings.TrimRight(string(b[h.CommentOffset:h.CommentOffset+h.CommentLen]), "\x00")
	}
	return h, b[h.DataOffset:end], nil
}

// Encode2IMG wraps raw image bytes in a 64-byte 2IMG header.
func Encode2IMG(raw []byte, imageFormat uint32, comment string, dosVol int) []byte {
	h := make([]byte, Header2IMGLen)
	copy(h[0:4], Magic2IMG)
	copy(h[4:8], "RFRK")
	binary.LittleEndian.PutUint16(h[8:10], Header2IMGLen)
	binary.LittleEndian.PutUint16(h[10:12], 1)
	binary.LittleEndian.PutUint32(h[12:16], imageFormat)
	var flags uint32
	if imageFormat == ImgFmtDOSOrder && dosVol >= 0 && dosVol <= 255 {
		flags = (1 << 8) | uint32(dosVol)
	}
	binary.LittleEndian.PutUint32(h[16:20], flags)
	if imageFormat == ImgFmtProDOSOrder {
		binary.LittleEndian.PutUint32(h[20:24], uint32(len(raw)/BlockSize))
	}
	binary.LittleEndian.PutUint32(h[24:28], Header2IMGLen)
	binary.LittleEndian.PutUint32(h[28:32], uint32(len(raw)))
	var commentBytes []byte
	if comment != "" {
		commentBytes = []byte(comment)
		binary.LittleEndian.PutUint32(h[32:36], uint32(Header2IMGLen+len(raw)))
		binary.LittleEndian.PutUint32(h[36:40], uint32(len(commentBytes)))
	}
	out := make([]byte, 0, Header2IMGLen+len(raw)+len(commentBytes))
	out = append(out, h...)
	out = append(out, raw...)
	out = append(out, commentBytes...)
	return out
}

// Entry represents a file or directory on an Apple II disk image.
type Entry struct {
	Path         string    `json:"path"`
	Name         string    `json:"name"`
	IsDir        bool      `json:"is_dir"`
	FileType     uint16    `json:"file_type"`
	FileTypeHex  string    `json:"file_type_hex"`
	FileTypeCode string    `json:"file_type_code,omitempty"`
	AuxType      uint32    `json:"aux_type"`
	AuxTypeHex   string    `json:"aux_type_hex"`
	Access       uint16    `json:"access"`
	StorageType  uint8     `json:"storage_type,omitempty"`
	DataSize     int       `json:"data_size"`
	ResourceSize int       `json:"resource_size,omitempty"`
	BlocksUsed   int       `json:"blocks_used,omitempty"`
	Created      time.Time `json:"created,omitempty"`
	Modified     time.Time `json:"modified,omitempty"`
	DOSFileType  string    `json:"dos_file_type,omitempty"`
	Locked       bool      `json:"locked,omitempty"`
	Warnings     []string  `json:"warnings,omitempty"`

	keyBlock   uint16
	tsTrack    uint8
	tsSector   uint8
	dosRawType uint8
}

// Disk is a parsed Apple II disk image.
type Disk struct {
	Path        string      `json:"path,omitempty"`
	Container   string      `json:"container"`
	SectorOrder string      `json:"sector_order"`
	Filesystem  string      `json:"filesystem"`
	VolumeName  string      `json:"volume_name"`
	TotalBlocks int         `json:"total_blocks"`
	DOSVolume   int         `json:"dos_volume,omitempty"`
	Comment     string      `json:"comment,omitempty"`
	Entries     []Entry     `json:"entries"`
	Header2IMG  *Header2IMG `json:"-"`

	raw []byte
}

// Open opens and inspects an Apple II disk image file.
func Open(path string) (*Disk, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > MaxImageReadSize {
		return nil, fmt.Errorf("%s: image too large (%d bytes, limit %d)", path, st.Size(), MaxImageReadSize)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	d, err := OpenBytes(b, filepath.Base(path))
	if err != nil {
		return nil, err
	}
	d.Path = path
	return d, nil
}

// OpenBytes inspects an Apple II disk image from memory.
func OpenBytes(b []byte, name string) (*Disk, error) {
	d := &Disk{Container: "raw"}
	raw := b
	imgFmtHint := -1

	if len(b) >= Header2IMGLen && string(b[0:4]) == Magic2IMG {
		h, payload, err := Parse2IMG(b)
		if err != nil {
			return nil, err
		}
		if h.ImageFormat == ImgFmtNIB {
			return nil, fmt.Errorf("%w: 2IMG NIB nibble images are not supported yet", ErrUnsupported)
		}
		d.Container = "2mg"
		d.Comment = h.Comment
		d.Header2IMG = &h
		raw = payload
		imgFmtHint = int(h.ImageFormat)
	}

	if len(raw) < BlockSize*4 {
		return nil, fmt.Errorf("%w: image too small (%d bytes)", ErrUnknownFormat, len(raw))
	}
	if len(raw) > MaxProDOSImageSize && !looksLikeHFS(raw) {
		return nil, fmt.Errorf("%w: image size %d exceeds ProDOS 32 MB limit", ErrUnsupported, len(raw))
	}
	d.raw = raw

	if looksLikeHFS(raw) {
		d.Filesystem = FSHFS
		d.SectorOrder = OrderProDOS
		d.TotalBlocks = len(raw) / BlockSize
		return d, nil
	}

	is140K := len(raw) == Size140K
	isDOS40 := len(raw) == Size160K

	type candidate struct {
		fs    string
		order string
		score int
	}
	var cands []candidate

	if looksLikeProDOS(raw, OrderProDOS) {
		sc := 10
		if imgFmtHint == ImgFmtProDOSOrder {
			sc += 5
		}
		if strings.HasSuffix(strings.ToLower(name), ".po") {
			sc += 1
		}
		cands = append(cands, candidate{FSProDOS, OrderProDOS, sc})
	}
	if is140K && looksLikeProDOS(raw, OrderDOS) {
		sc := 10
		if imgFmtHint == ImgFmtDOSOrder {
			sc += 5
		}
		if strings.HasSuffix(strings.ToLower(name), ".do") || strings.HasSuffix(strings.ToLower(name), ".dsk") {
			sc += 1
		}
		cands = append(cands, candidate{FSProDOS, OrderDOS, sc})
	}
	if is140K || isDOS40 {
		if sc := scoreDOS33(raw, OrderDOS); sc > 0 {
			if imgFmtHint == ImgFmtDOSOrder {
				sc += 5
			}
			if strings.HasSuffix(strings.ToLower(name), ".do") || strings.HasSuffix(strings.ToLower(name), ".dsk") {
				sc += 2
			}
			cands = append(cands, candidate{FSDOS33, OrderDOS, sc})
		}
	}
	if is140K {
		if sc := scoreDOS33(raw, OrderProDOS); sc > 0 {
			if imgFmtHint == ImgFmtProDOSOrder {
				sc += 5
			}
			if strings.HasSuffix(strings.ToLower(name), ".po") {
				sc += 2
			}
			cands = append(cands, candidate{FSDOS33, OrderProDOS, sc})
		}
	}

	if len(cands) == 0 {
		return nil, ErrUnknownFormat
	}
	best := cands[0]
	for _, c := range cands[1:] {
		if c.score > best.score {
			best = c
		}
	}

	d.Filesystem = best.fs
	d.SectorOrder = best.order
	d.TotalBlocks = len(raw) / BlockSize

	switch d.Filesystem {
	case FSProDOS:
		if err := parseProDOS(d); err != nil {
			return nil, err
		}
	case FSDOS33:
		if err := parseDOS33(d); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// RawBytes returns the unwrapped disk image payload bytes.
func (d *Disk) RawBytes() []byte { return d.raw }

// ReadBlock reads a 512-byte ProDOS block, handling DOS-order sector interleaving
// transparently for 140K images.
func (d *Disk) ReadBlock(block int) ([]byte, error) {
	return readBlockFrom(d.raw, d.SectorOrder, block)
}

func readBlockFrom(raw []byte, order string, block int) ([]byte, error) {
	if block < 0 {
		return nil, fmt.Errorf("%w: negative block %d", ErrCorrupt, block)
	}
	if order == OrderDOS && len(raw) == Size140K {
		track := block / 8
		bt := block % 8
		if track >= Tracks140K {
			return nil, fmt.Errorf("%w: block %d out of range", ErrCorrupt, block)
		}
		s0 := prodosBlockToDOSSectors[bt][0]
		s1 := prodosBlockToDOSSectors[bt][1]
		off0 := (track*SectorsPerTrack + s0) * SectorSize
		off1 := (track*SectorsPerTrack + s1) * SectorSize
		out := make([]byte, BlockSize)
		copy(out[0:SectorSize], raw[off0:off0+SectorSize])
		copy(out[SectorSize:BlockSize], raw[off1:off1+SectorSize])
		return out, nil
	}
	off := block * BlockSize
	if off+BlockSize > len(raw) {
		return nil, fmt.Errorf("%w: block %d out of range (image has %d blocks)", ErrCorrupt, block, len(raw)/BlockSize)
	}
	out := make([]byte, BlockSize)
	copy(out, raw[off:off+BlockSize])
	return out, nil
}

// ReadSector reads a 256-byte DOS 3.3 logical sector, handling ProDOS-order
// interleaving transparently for 140K images.
func (d *Disk) ReadSector(track, sector int) ([]byte, error) {
	return readSectorFrom(d.raw, d.SectorOrder, track, sector)
}

func readSectorFrom(raw []byte, order string, track, sector int) ([]byte, error) {
	if track < 0 || sector < 0 || sector >= SectorsPerTrack {
		return nil, fmt.Errorf("%w: invalid track/sector %d/%d", ErrCorrupt, track, sector)
	}
	var off int
	if order == OrderProDOS && len(raw) == Size140K {
		half := dosSectorToProDOSHalf[sector]
		off = (track*SectorsPerTrack + half) * SectorSize
	} else {
		off = (track*SectorsPerTrack + sector) * SectorSize
	}
	if off+SectorSize > len(raw) {
		return nil, fmt.Errorf("%w: track %d sector %d out of range", ErrCorrupt, track, sector)
	}
	out := make([]byte, SectorSize)
	copy(out, raw[off:off+SectorSize])
	return out, nil
}

// ReadForks reads the data fork and (for GS/OS extended files) resource fork
// of an entry from the disk image.
func (d *Disk) ReadForks(e *Entry) (data, rsrc []byte, err error) {
	if e.IsDir {
		return nil, nil, nil
	}
	switch d.Filesystem {
	case FSProDOS:
		return d.readProDOSForks(e)
	case FSDOS33:
		data, err = d.readDOS33File(e)
		return data, nil, err
	default:
		return nil, nil, fmt.Errorf("%w: cannot read forks for filesystem %q", ErrUnsupported, d.Filesystem)
	}
}

// FindEntry locates an entry by its slash-separated path (case-insensitive).
func (d *Disk) FindEntry(path string) *Entry {
	want := strings.Trim(strings.ReplaceAll(path, "\\", "/"), "/")
	for i := range d.Entries {
		if strings.EqualFold(d.Entries[i].Path, want) {
			return &d.Entries[i]
		}
	}
	return nil
}

// looksLikeHFS reports whether raw starts with an HFS MDB ("BD"), HFS+ VH
// ("H+"/"HX"), or Apple Partition Map ("ER" + "PM").
func looksLikeHFS(raw []byte) bool {
	if len(raw) >= 1026 {
		sig := raw[1024:1026]
		if bytes.Equal(sig, []byte("BD")) || bytes.Equal(sig, []byte("H+")) || bytes.Equal(sig, []byte("HX")) {
			return true
		}
	}
	if len(raw) >= 1024 && bytes.Equal(raw[0:2], []byte("ER")) && bytes.Equal(raw[512:514], []byte("PM")) {
		return true
	}
	return false
}
