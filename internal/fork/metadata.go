package fork

import (
	"encoding/binary"
	"fmt"
)

// NetatalkEASize is the size of the Netatalk metadata xattr blob (AD_DATASZ_EA).
const NetatalkEASize = 402

// MaxCommentLen is the Classic Mac / Netatalk Finder comment byte limit.
const MaxCommentLen = eaCommentLen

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
	// Private Netatalk entry IDs, as observed in metadata xattrs written by
	// Netatalk 4.2.3. Netatalk rejects a metadata xattr whose private entries
	// use other IDs and deletes it on the next client access.
	idPrivDev    = 0x80444556
	idPrivIno    = 0x80494E4F
	idPrivSync   = 0x8053594E
	idPrivID     = 0x8053567E
	noBackupDate = 0x80000000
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
		{idPrivDev, eaPrivDevOff, 8},
		{idPrivIno, eaPrivInoOff, 8},
		{idPrivSync, eaPrivSyncOff, 8},
		{idPrivID, eaPrivIDOff, 4},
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
	if hasLegacyPrivateIDs(existing) {
		// Older ResFork versions wrote private entries 16-19. Netatalk treats
		// that layout as invalid and deletes it, so rebuild it in Netatalk's
		// layout and copy over the Finder info, comment, and dates.
		existing = rebuildLegacyMetadata(existing)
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

// UpdateMetadataComment returns a copy of an existing metadata blob with its
// Finder comment replaced by comment, preserving Finder info, dates, and
// private Netatalk fields. Passing "" clears the comment.
func UpdateMetadataComment(existing []byte, comment string) ([]byte, error) {
	if len(comment) > MaxCommentLen {
		return nil, fmt.Errorf("comment is %d bytes (Classic Mac limit is %d bytes)", len(comment), MaxCommentLen)
	}
	if len(existing) == 0 {
		existing = NewNetatalkMetadata(FinderInfo{})
	}
	if hasLegacyPrivateIDs(existing) {
		existing = rebuildLegacyMetadata(existing)
	}
	if _, err := ParseMetadataEA(existing); err != nil {
		return nil, err
	}
	// In the standard 402-byte Netatalk EA layout, patch the 200-byte comment
	// slot and its entry length in place so private fields and offsets stay put.
	if len(existing) >= eaCommentOff+eaCommentLen {
		n := int(binary.BigEndian.Uint16(existing[24:26]))
		for i := 0; i < n; i++ {
			p := HeaderLen + i*EntryLen
			if binary.BigEndian.Uint32(existing[p:p+4]) == IDComment {
				off := int(binary.BigEndian.Uint32(existing[p+4 : p+8]))
				if off == eaCommentOff {
					out := append([]byte(nil), existing...)
					clear(out[eaCommentOff : eaCommentOff+eaCommentLen])
					copy(out[eaCommentOff:], comment)
					binary.BigEndian.PutUint32(out[p+8:p+12], uint32(len(comment)))
					return out, nil
				}
			}
		}
	}
	// Non-standard AppleDouble metadata xattr: rebuild via AppleDouble encoder.
	ad, err := ParseMetadataEA(existing)
	if err != nil {
		return nil, err
	}
	if comment == "" {
		ad.Remove(IDComment)
	} else {
		ad.Set(IDComment, []byte(comment))
	}
	return ad.Encode(), nil
}

// UpdateMetadataDates returns a copy of an existing metadata blob with its
// file dates entry (ID 8) replaced by d, preserving Finder info, comment,
// and private Netatalk fields.
func UpdateMetadataDates(existing []byte, d Dates) ([]byte, error) {
	if len(existing) == 0 {
		existing = NewNetatalkMetadata(FinderInfo{})
	}
	if hasLegacyPrivateIDs(existing) {
		existing = rebuildLegacyMetadata(existing)
	}
	if _, err := ParseMetadataEA(existing); err != nil {
		return nil, err
	}
	nd := EncodeDates(d)
	n := int(binary.BigEndian.Uint16(existing[24:26]))
	for i := 0; i < n; i++ {
		p := HeaderLen + i*EntryLen
		if binary.BigEndian.Uint32(existing[p:p+4]) == IDFileDates {
			off := int(binary.BigEndian.Uint32(existing[p+4 : p+8]))
			ln := int(binary.BigEndian.Uint32(existing[p+8 : p+12]))
			if ln >= 16 && off+16 <= len(existing) {
				out := append([]byte(nil), existing...)
				copy(out[off:off+16], nd)
				return out, nil
			}
		}
	}
	ad, err := ParseMetadataEA(existing)
	if err != nil {
		return nil, err
	}
	ad.SetDates(d)
	return ad.Encode(), nil
}

// hasLegacyPrivateIDs reports whether b is a metadata xattr written by an
// older ResFork, which used entry IDs 16-19 for the private entries.
func hasLegacyPrivateIDs(b []byte) bool {
	if len(b) < HeaderLen+2 {
		return false
	}
	n := int(binary.BigEndian.Uint16(b[24:26]))
	if HeaderLen+n*EntryLen > len(b) {
		return false
	}
	for i := 0; i < n; i++ {
		p := HeaderLen + i*EntryLen
		id := binary.BigEndian.Uint32(b[p : p+4])
		if id >= 16 && id <= 19 {
			return true
		}
	}
	return false
}

// rebuildLegacyMetadata converts an older ResFork metadata xattr to the
// layout Netatalk writes, keeping Finder info, comment, dates, and AFP info.
func rebuildLegacyMetadata(b []byte) []byte {
	ad, err := ParseMetadataEA(b)
	if err != nil {
		return b
	}
	var fi FinderInfo
	if f, ok := ad.FinderInfo(); ok {
		fi = f
	}
	out := NewNetatalkMetadata(fi)
	if c, ok := ad.Get(IDComment); ok && len(c) > 0 {
		if len(c) > eaCommentLen {
			c = c[:eaCommentLen]
		}
		copy(out[eaCommentOff:], c)
		n := int(binary.BigEndian.Uint16(out[24:26]))
		for i := 0; i < n; i++ {
			p := HeaderLen + i*EntryLen
			if binary.BigEndian.Uint32(out[p:p+4]) == IDComment {
				binary.BigEndian.PutUint32(out[p+8:p+12], uint32(len(c)))
			}
		}
	}
	if d, ok := ad.Get(IDFileDates); ok && len(d) >= 16 {
		copy(out[eaDatesOff:eaDatesOff+16], d[:16])
	}
	if d, ok := ad.Get(IDAFPFileInfo); ok && len(d) >= 4 {
		copy(out[eaAFPOff:eaAFPOff+4], d[:4])
	}
	return out
}
