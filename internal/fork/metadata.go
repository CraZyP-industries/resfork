package fork

import (
	"encoding/binary"
	"fmt"
)

// NetatalkEASize is the size of the Netatalk metadata xattr blob (AD_DATASZ_EA).
const NetatalkEASize = 402

// Offsets inside the Netatalk EA layout.
const (
	eaEntries     = 8
	eaFinderOff   = HeaderLen + eaEntries*EntryLen // 122
	eaCommentOff  = eaFinderOff + FinderInfoLen    // 154
	eaCommentLen  = 200
	eaDatesOff    = eaCommentOff + eaCommentLen // 354
	eaAFPOff      = eaDatesOff + 16             // 370
	eaPrivDevOff  = eaAFPOff + 4                // 374
	eaPrivInoOff  = eaPrivDevOff + 8            // 382
	eaPrivSyncOff = eaPrivInoOff + 8            // 390
	eaPrivIDOff   = eaPrivSyncOff + 8           // 398
	idPrivDev     = 16
	idPrivIno     = 17
	idPrivSync    = 18
	idPrivID      = 19
	noBackupDate  = 0x80000000
)

// NewNetatalkMetadata builds a fresh 402-byte Netatalk metadata EA blob in the
// layout Netatalk (ea = sys) and Samba vfs_fruit (fruit:metadata = netatalk)
// use: AppleDouble magic, version 0x00020000, filler "Netatalk", 8 entries.
func NewNetatalkMetadata(fi FinderInfo) []byte {
	b := make([]byte, NetatalkEASize)
	binary.BigEndian.PutUint32(b[0:4], MagicAppleDouble)
	binary.BigEndian.PutUint32(b[4:8], Version2)
	copy(b[8:24], FillerNetatalk)
	binary.BigEndian.PutUint16(b[24:26], eaEntries)
	order := []struct {
		id, off, ln uint32
	}{
		{IDFinderInfo, eaFinderOff, FinderInfoLen},
		{IDComment, eaCommentOff, 0},
		{IDFileDates, eaDatesOff, 16},
		{IDAFPFileInfo, eaAFPOff, 4},
		{idPrivDev, eaPrivDevOff, 0},
		{idPrivIno, eaPrivInoOff, 0},
		{idPrivSync, eaPrivSyncOff, 0},
		{idPrivID, eaPrivIDOff, 0},
	}
	for i, e := range order {
		p := HeaderLen + i*EntryLen
		binary.BigEndian.PutUint32(b[p:p+4], e.id)
		binary.BigEndian.PutUint32(b[p+4:p+8], e.off)
		binary.BigEndian.PutUint32(b[p+8:p+12], e.ln)
	}
	copy(b[eaFinderOff:], fi.Raw[:])
	// Dates left at zero; backup date "none" matches Netatalk's AD_DATE_START.
	binary.BigEndian.PutUint32(b[eaDatesOff+8:], noBackupDate)
	return b
}

// ParseMetadataEA parses a metadata xattr blob. It accepts the Netatalk
// layout and any other well-formed AppleDouble header.
func ParseMetadataEA(b []byte) (*AppleDouble, error) {
	ad, err := ParseAppleDouble(b)
	if err != nil {
		return nil, err
	}
	if ad.Magic != MagicAppleDouble {
		return nil, fmt.Errorf("%w: metadata xattr is not AppleDouble", ErrNotAppleDouble)
	}
	return ad, nil
}

// UpdateMetadataFinderInfo returns a copy of an existing metadata blob with
// its Finder info replaced by fi, preserving comments, dates, and private
// Netatalk fields. If existing is nil or unparsable, a fresh blob is built.
func UpdateMetadataFinderInfo(existing []byte, fi FinderInfo) ([]byte, error) {
	if len(existing) == 0 {
		return NewNetatalkMetadata(fi), nil
	}
	ad, err := ParseMetadataEA(existing)
	if err != nil {
		return nil, err
	}
	d, ok := ad.Get(IDFinderInfo)
	if !ok {
		return nil, fmt.Errorf("%w: metadata xattr has no Finder info entry", ErrCorrupt)
	}
	// Locate the entry in the raw bytes and patch in place so the layout and
	// any trailing data (such as Samba xattr lists) stay untouched.
	n := int(binary.BigEndian.Uint16(existing[24:26]))
	for i := 0; i < n; i++ {
		p := HeaderLen + i*EntryLen
		if binary.BigEndian.Uint32(existing[p:p+4]) == IDFinderInfo {
			off := int(binary.BigEndian.Uint32(existing[p+4 : p+8]))
			if len(d) < FinderInfoLen || off+FinderInfoLen > len(existing) {
				return nil, fmt.Errorf("%w: Finder info entry too short", ErrCorrupt)
			}
			out := append([]byte(nil), existing...)
			copy(out[off:off+FinderInfoLen], fi.Raw[:])
			return out, nil
		}
	}
	return nil, fmt.Errorf("%w: metadata xattr has no Finder info entry", ErrCorrupt)
}
