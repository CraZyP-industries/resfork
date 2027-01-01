// Package fork reads and writes Classic Mac OS metadata (Finder info, resource
// forks, dates, comments) stored as AppleDouble files or as the Linux extended
// attributes used by Netatalk and Samba vfs_fruit.
package fork

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
)

// AppleDouble / AppleSingle constants.
const (
	MagicAppleDouble = 0x00051607
	MagicAppleSingle = 0x00051600
	Version1         = 0x00010000
	Version2         = 0x00020000

	HeaderLen = 26
	EntryLen  = 12

	IDDataFork     = 1
	IDResourceFork = 2
	IDRealName     = 3
	IDComment      = 4
	IDIconBW       = 5
	IDIconColor    = 6
	IDFileInfo     = 7
	IDFileDates    = 8
	IDFinderInfo   = 9
	IDMacFileInfo  = 10
	IDProDOSInfo   = 11
	IDMSDOSInfo    = 12
	IDShortName    = 13
	IDAFPFileInfo  = 14
	IDDirectoryID  = 15
)

// Filler tags written into the 16-byte home file system field.
const (
	FillerMacOSX   = "Mac OS X        "
	FillerNetatalk = "Netatalk        "
)

// FinderInfoLen is the size of the Finder info entry.
const FinderInfoLen = 32

// MaxAppleDoubleSize bounds how much of a sidecar file is read.
const MaxAppleDoubleSize = 64 << 20

var (
	// ErrNotAppleDouble means the magic or version did not match.
	ErrNotAppleDouble = errors.New("not an AppleDouble/AppleSingle file")
	// ErrCorrupt means the header or an entry is malformed.
	ErrCorrupt = errors.New("corrupt AppleDouble header")
)

// Entry is one AppleDouble entry.
type Entry struct {
	ID   uint32
	Data []byte
}

// AppleDouble is a parsed AppleDouble or AppleSingle container.
type AppleDouble struct {
	Magic   uint32
	Version uint32
	Filler  [16]byte
	Entries []Entry
}

// FinderInfo holds the fields of the 32-byte Finder info structure that
// ResFork cares about. Raw keeps every byte so updates preserve the rest.
type FinderInfo struct {
	Raw [FinderInfoLen]byte
}

// Type returns the 4-character Finder type.
func (f FinderInfo) Type() string { return string(f.Raw[0:4]) }

// Creator returns the 4-character Finder creator.
func (f FinderInfo) Creator() string { return string(f.Raw[4:8]) }

// Flags returns the Finder flags word.
func (f FinderInfo) Flags() uint16 { return binary.BigEndian.Uint16(f.Raw[8:10]) }

// SetType sets the Finder type. It must be exactly 4 bytes.
func (f *FinderInfo) SetType(t string) error {
	if len(t) != 4 {
		return fmt.Errorf("type must be exactly 4 characters, got %q", t)
	}
	copy(f.Raw[0:4], t)
	return nil
}

// SetCreator sets the Finder creator. It must be exactly 4 bytes.
func (f *FinderInfo) SetCreator(c string) error {
	if len(c) != 4 {
		return fmt.Errorf("creator must be exactly 4 characters, got %q", c)
	}
	copy(f.Raw[4:8], c)
	return nil
}

// SetFlags sets the Finder flags word.
func (f *FinderInfo) SetFlags(v uint16) { binary.BigEndian.PutUint16(f.Raw[8:10], v) }

// IsBlank reports whether a 4-byte type or creator code is unset.
func IsBlank(code string) bool {
	switch code {
	case "", "\x00\x00\x00\x00", "    ", "????":
		return true
	}
	if len(code) != 4 {
		return true
	}
	for i := 0; i < 4; i++ {
		if code[i] != 0 && code[i] != ' ' && code[i] != '?' {
			return false
		}
	}
	return true
}

// Dates holds the AppleDouble file dates entry (seconds since 1904-01-01).
type Dates struct {
	Create int32
	Modify int32
	Backup int32
	Access int32
}

// ParseAppleDouble parses an AppleDouble or AppleSingle byte stream.
func ParseAppleDouble(b []byte) (*AppleDouble, error) {
	if len(b) < HeaderLen {
		return nil, fmt.Errorf("%w: short header (%d bytes)", ErrCorrupt, len(b))
	}
	ad := &AppleDouble{
		Magic:   binary.BigEndian.Uint32(b[0:4]),
		Version: binary.BigEndian.Uint32(b[4:8]),
	}
	copy(ad.Filler[:], b[8:24])
	if ad.Magic != MagicAppleDouble && ad.Magic != MagicAppleSingle {
		return nil, fmt.Errorf("%w: bad magic 0x%08x", ErrNotAppleDouble, ad.Magic)
	}
	if ad.Version != Version1 && ad.Version != Version2 {
		return nil, fmt.Errorf("%w: unsupported version 0x%08x", ErrNotAppleDouble, ad.Version)
	}
	n := int(binary.BigEndian.Uint16(b[24:26]))
	tableEnd := HeaderLen + n*EntryLen
	if n > 64 || tableEnd > len(b) {
		return nil, fmt.Errorf("%w: entry table (%d entries) exceeds file", ErrCorrupt, n)
	}
	seen := map[uint32]bool{}
	for i := 0; i < n; i++ {
		p := HeaderLen + i*EntryLen
		id := binary.BigEndian.Uint32(b[p : p+4])
		off := uint64(binary.BigEndian.Uint32(b[p+4 : p+8]))
		ln := uint64(binary.BigEndian.Uint32(b[p+8 : p+12]))
		if off+ln > uint64(len(b)) || off+ln < off {
			return nil, fmt.Errorf("%w: entry %d (offset %d, length %d) exceeds file size %d", ErrCorrupt, id, off, ln, len(b))
		}
		if ln > 0 && off < uint64(tableEnd) {
			return nil, fmt.Errorf("%w: entry %d overlaps the header", ErrCorrupt, id)
		}
		if seen[id] {
			return nil, fmt.Errorf("%w: duplicate entry %d", ErrCorrupt, id)
		}
		seen[id] = true
		data := make([]byte, ln)
		copy(data, b[off:off+ln])
		ad.Entries = append(ad.Entries, Entry{ID: id, Data: data})
	}
	return ad, nil
}

// Get returns the data of entry id.
func (ad *AppleDouble) Get(id uint32) ([]byte, bool) {
	for _, e := range ad.Entries {
		if e.ID == id {
			return e.Data, true
		}
	}
	return nil, false
}

// Set replaces or appends entry id.
func (ad *AppleDouble) Set(id uint32, data []byte) {
	for i := range ad.Entries {
		if ad.Entries[i].ID == id {
			ad.Entries[i].Data = data
			return
		}
	}
	ad.Entries = append(ad.Entries, Entry{ID: id, Data: data})
}

// Remove deletes entry id.
func (ad *AppleDouble) Remove(id uint32) {
	out := ad.Entries[:0]
	for _, e := range ad.Entries {
		if e.ID != id {
			out = append(out, e)
		}
	}
	ad.Entries = out
}

// FinderInfo returns the Finder info entry, if present and long enough.
func (ad *AppleDouble) FinderInfo() (FinderInfo, bool) {
	var fi FinderInfo
	d, ok := ad.Get(IDFinderInfo)
	if !ok || len(d) < FinderInfoLen {
		return fi, false
	}
	copy(fi.Raw[:], d[:FinderInfoLen])
	return fi, true
}

// SetFinderInfo stores fi, keeping any bytes past the first 32 of an
// existing longer Finder info entry.
func (ad *AppleDouble) SetFinderInfo(fi FinderInfo) {
	d, ok := ad.Get(IDFinderInfo)
	if ok && len(d) > FinderInfoLen {
		nd := append([]byte(nil), d...)
		copy(nd, fi.Raw[:])
		ad.Set(IDFinderInfo, nd)
		return
	}
	ad.Set(IDFinderInfo, append([]byte(nil), fi.Raw[:]...))
}

// EncodeDates encodes d into the 16-byte AppleDouble entry 8 format.
func EncodeDates(d Dates) []byte {
	b := make([]byte, 16)
	binary.BigEndian.PutUint32(b[0:4], uint32(d.Create))
	binary.BigEndian.PutUint32(b[4:8], uint32(d.Modify))
	binary.BigEndian.PutUint32(b[8:12], uint32(d.Backup))
	binary.BigEndian.PutUint32(b[12:16], uint32(d.Access))
	return b
}

// SetDates stores the 16-byte file dates entry (entry 8).
func (ad *AppleDouble) SetDates(d Dates) {
	ad.Set(IDFileDates, EncodeDates(d))
}

// Dates returns the file dates entry.
func (ad *AppleDouble) Dates() (Dates, bool) {
	d, ok := ad.Get(IDFileDates)
	if !ok || len(d) < 16 {
		return Dates{}, false
	}
	return Dates{
		Create: int32(binary.BigEndian.Uint32(d[0:4])),
		Modify: int32(binary.BigEndian.Uint32(d[4:8])),
		Backup: int32(binary.BigEndian.Uint32(d[8:12])),
		Access: int32(binary.BigEndian.Uint32(d[12:16])),
	}, true
}

// Encode serializes the container. Entries are written in their current
// order, packed right after the entry table.
func (ad *AppleDouble) Encode() []byte {
	n := len(ad.Entries)
	total := HeaderLen + n*EntryLen
	for _, e := range ad.Entries {
		total += len(e.Data)
	}
	out := make([]byte, HeaderLen+n*EntryLen, total)
	binary.BigEndian.PutUint32(out[0:4], ad.Magic)
	binary.BigEndian.PutUint32(out[4:8], ad.Version)
	copy(out[8:24], ad.Filler[:])
	binary.BigEndian.PutUint16(out[24:26], uint16(n))
	off := HeaderLen + n*EntryLen
	for i, e := range ad.Entries {
		p := HeaderLen + i*EntryLen
		binary.BigEndian.PutUint32(out[p:p+4], e.ID)
		binary.BigEndian.PutUint32(out[p+4:p+8], uint32(off))
		binary.BigEndian.PutUint32(out[p+8:p+12], uint32(len(e.Data)))
		off += len(e.Data)
	}
	for _, e := range ad.Entries {
		out = append(out, e.Data...)
	}
	return out
}

// NewSidecar builds a macOS-style AppleDouble sidecar (Finder info followed
// by the resource fork), the layout also used by "._" files.
func NewSidecar(fi FinderInfo, rsrc []byte) *AppleDouble {
	ad := &AppleDouble{Magic: MagicAppleDouble, Version: Version2}
	copy(ad.Filler[:], FillerMacOSX)
	ad.Entries = []Entry{
		{ID: IDFinderInfo, Data: append([]byte(nil), fi.Raw[:]...)},
		{ID: IDResourceFork, Data: append([]byte(nil), rsrc...)},
	}
	return ad
}

// SortedIDs returns the entry IDs in ascending order (for display).
func (ad *AppleDouble) SortedIDs() []uint32 {
	ids := make([]uint32, 0, len(ad.Entries))
	for _, e := range ad.Entries {
		ids = append(ids, e.ID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
