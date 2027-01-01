package fork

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

// ProDOSInfoLen is the size of AppleDouble entry 11 (ProDOS file info),
// as defined by RFC 1740: access (2), file type (2), aux type (4), big-endian.
const ProDOSInfoLen = 8

// XattrProDOS is the separate extended attribute ResFork uses for the exact
// 8-byte ProDOS record on xattr shares. It is never stored inside Netatalk's
// fixed 402-byte metadata xattr, which has no room for entry 11.
const XattrProDOS = "user.resfork.ProDOSInfo"

// ProDOSCreator is the Finder creator that marks a file as an Apple II file.
const ProDOSCreator = "pdos"

// DefaultProDOSAccess is the usual access word for an unlocked ProDOS file:
// destroy, rename, write, and read enabled (0xC3).
const DefaultProDOSAccess = 0x00C3

// ProDOSInfo is the ProDOS file information record (AppleDouble entry 11).
type ProDOSInfo struct {
	Access   uint16
	FileType uint16
	AuxType  uint32
}

// Encode returns the 8-byte big-endian record.
func (p ProDOSInfo) Encode() []byte {
	b := make([]byte, ProDOSInfoLen)
	binary.BigEndian.PutUint16(b[0:2], p.Access)
	binary.BigEndian.PutUint16(b[2:4], p.FileType)
	binary.BigEndian.PutUint32(b[4:8], p.AuxType)
	return b
}

// DecodeProDOSInfo parses an 8-byte ProDOS record.
func DecodeProDOSInfo(b []byte) (ProDOSInfo, error) {
	if len(b) != ProDOSInfoLen {
		return ProDOSInfo{}, fmt.Errorf("ProDOS info record is %d bytes, want %d", len(b), ProDOSInfoLen)
	}
	return ProDOSInfo{
		Access:   binary.BigEndian.Uint16(b[0:2]),
		FileType: binary.BigEndian.Uint16(b[2:4]),
		AuxType:  binary.BigEndian.Uint32(b[4:8]),
	}, nil
}

// String formats the record as hex.
func (p ProDOSInfo) String() string {
	return fmt.Sprintf("type $%02X aux $%04X access $%04X", p.FileType, p.AuxType, p.Access)
}

// FinderVisible reports whether Finder info can show this record without
// losing the file type or aux type. Finder info holds an 8-bit type and a
// 16-bit aux type.
func (p ProDOSInfo) FinderVisible() bool {
	return p.FileType <= 0xFF && p.AuxType <= 0xFFFF
}

// FinderTypeForProDOS returns the 4-character Finder type that Netatalk and
// AppleShare show to Apple II clients for this record, with creator "pdos".
// The short forms TEXT, PSYS, PS16, and BINA are used only when the aux type
// is zero, because they cannot carry an aux type. Everything else uses the
// generic form: 'p', the type byte, then the aux type with the high byte first.
func FinderTypeForProDOS(p ProDOSInfo) string {
	t := byte(p.FileType)
	aux := uint16(p.AuxType)
	if aux == 0 && p.FileType <= 0xFF {
		switch t {
		case 0x04:
			return "TEXT"
		case 0xFF:
			return "PSYS"
		case 0xB3:
			return "PS16"
		case 0x00:
			return "BINA"
		}
	}
	return string([]byte{'p', t, byte(aux >> 8), byte(aux)})
}

// ProDOSFromFinder decodes ProDOS type and aux type from Finder info, but only
// when the creator is "pdos". A Mac type that merely starts with 'p' is not
// treated as ProDOS. ok is false when the Finder info is not a pdos mapping.
func ProDOSFromFinder(fi FinderInfo) (fileType uint16, aux uint16, ok bool) {
	if fi.Creator() != ProDOSCreator {
		return 0, 0, false
	}
	t := fi.Type()
	switch t {
	case "TEXT":
		return 0x04, 0, true
	case "PSYS":
		return 0xFF, 0, true
	case "PS16":
		return 0xB3, 0, true
	case "BINA":
		return 0x00, 0, true
	}
	if len(t) == 4 && t[0] == 'p' {
		return uint16(t[1]), uint16(t[2])<<8 | uint16(t[3]), true
	}
	return 0, 0, false
}

// FinderMatchesProDOS reports whether fi is a pdos mapping of p's visible
// type and aux type. Different encodings of the same values match, for
// example TEXT/pdos and the generic form of $04/$0000.
func FinderMatchesProDOS(fi FinderInfo, p ProDOSInfo) bool {
	t, aux, ok := ProDOSFromFinder(fi)
	if !ok || !p.FinderVisible() {
		return false
	}
	return t == p.FileType && uint32(aux) == p.AuxType
}

// IsProDOSFinder reports whether fi marks an Apple II file (creator pdos
// with a recognized ProDOS type form).
func IsProDOSFinder(fi FinderInfo) bool {
	_, _, ok := ProDOSFromFinder(fi)
	return ok
}

// ApplyProDOSFinder sets the pdos Finder type and creator for p, keeping the
// Finder flags and the other Finder info bytes.
func ApplyProDOSFinder(fi FinderInfo, p ProDOSInfo) FinderInfo {
	_ = fi.SetType(FinderTypeForProDOS(p))
	_ = fi.SetCreator(ProDOSCreator)
	return fi
}

// ProDOSRecord is what ResFork found about a file's ProDOS metadata.
type ProDOSRecord struct {
	Info    ProDOSInfo
	Found   bool
	Invalid bool   // a record exists but is not 8 bytes
	Raw     []byte // the stored bytes, kept even when invalid
	Source  string // "xattr", "sidecar", or ""
}

// ReadProDOSRecord reads the ProDOS record for path. On xattr storage it
// reads user.resfork.ProDOSInfo. It also checks AppleDouble sidecars for
// entry 11, so a record survives when metadata is split across both.
func ReadProDOSRecord(path string) (ProDOSRecord, error) {
	var rec ProDOSRecord
	b, ok, err := getxattr(path, XattrProDOS)
	if err != nil && !errors.Is(err, ErrNoXattrSupport) {
		return rec, err
	}
	if ok && !(len(b) == ProDOSInfoLen && bytes.Equal(b, make([]byte, ProDOSInfoLen))) {
		rec.Raw = b
		rec.Source = "xattr"
		p, derr := DecodeProDOSInfo(b)
		if derr != nil {
			rec.Invalid = true
			return rec, nil
		}
		rec.Info = p
		rec.Found = true
		return rec, nil
	}
	for _, c := range SidecarCandidates(path) {
		st, serr := os.Lstat(c.Path)
		if serr != nil || !st.Mode().IsRegular() {
			continue
		}
		ad, rerr := ReadSidecar(c.Path)
		if rerr != nil {
			continue
		}
		d, has := ad.Get(IDProDOSInfo)
		if !has {
			continue
		}
		rec.Raw = d
		rec.Source = "sidecar"
		p, derr := DecodeProDOSInfo(d)
		if derr != nil {
			rec.Invalid = true
			return rec, nil
		}
		if p == (ProDOSInfo{}) {
			// Placeholder entry reserved by Netatalk, not a saved record.
			rec = ProDOSRecord{}
			continue
		}
		rec.Info = p
		rec.Found = true
		return rec, nil
	}
	return rec, nil
}

// WriteProDOSRecord stores the exact record for the chosen backend.
// xattr: separate user.resfork.ProDOSInfo. Sidecars: AppleDouble entry 11.
func WriteProDOSRecord(path, backend, style string, raw []byte) error {
	if backend == BackendXattr {
		if err := setxattr(path, XattrProDOS, raw); err != nil {
			return fmt.Errorf("%s: set %s: %w", path, XattrProDOS, err)
		}
		return nil
	}
	sp := SidecarPathFor(path, style)
	var ad *AppleDouble
	if b, err := ReadFileLimited(sp, MaxAppleDoubleSize); err == nil {
		if parsed, perr := ParseAppleDouble(b); perr == nil && parsed.Magic == MagicAppleDouble {
			ad = parsed
		}
	}
	if ad == nil {
		if other, _, ok := FindSidecar(path); ok && other != sp {
			if parsed, perr := ReadSidecar(other); perr == nil {
				ad = parsed
			}
		}
	}
	if ad == nil {
		ad = NewSidecar(FinderInfo{}, nil)
		ad.Remove(IDFinderInfo)
	}
	ad.Set(IDProDOSInfo, append([]byte(nil), raw...))
	if style == StyleAppleDouble {
		if err := os.MkdirAll(filepath.Dir(sp), 0o755); err != nil {
			return err
		}
	}
	return writeFileAtomic(sp, ad.Encode(), 0o644)
}

// IsAppleIIFile reports whether a live file is an Apple II file: creator
// pdos, or a saved ProDOS record. Automatic Mac Type/Creator fixes skip it.
func IsAppleIIFile(path string) bool {
	obj, err := Load(path)
	if err == nil && obj.Meta.HasFinder && IsProDOSFinder(obj.Meta.FinderInfo) {
		return true
	}
	rec, err := ReadProDOSRecord(path)
	if err == nil && (rec.Found || rec.Invalid) {
		return true
	}
	return false
}

// ReadProDOSXattr returns the raw separate ProDOS xattr, if present.
func ReadProDOSXattr(path string) ([]byte, bool, error) {
	b, ok, err := getxattr(path, XattrProDOS)
	if err != nil && errors.Is(err, ErrNoXattrSupport) {
		return nil, false, nil
	}
	return b, ok, err
}


// AppleDoubleEpoch is the RFC 1740 / AppleDouble v2 / Netatalk date epoch:
// 2000-01-01 00:00:00 UTC.
var AppleDoubleEpoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// NoAppleDoubleDate is the sentinel value (0x80000000) Netatalk uses in
// AppleDouble entry 8 when a timestamp is unset.
const NoAppleDoubleDate int32 = -0x80000000

// DecodeProDOSDate decodes a 4-byte packed ProDOS 8 date/time field
// (2-byte little-endian date, 2-byte little-endian time) per Apple II
// Technical Note #28 (years 0-39 map to 2000-2039, 40-99 map to 1940-1999).
// Returns the zero time if the date is unset or invalid.
func DecodeProDOSDate(raw []byte) time.Time {
	if len(raw) < 4 {
		return time.Time{}
	}
	d := binary.LittleEndian.Uint16(raw[0:2])
	t := binary.LittleEndian.Uint16(raw[2:4])
	if d == 0 {
		return time.Time{}
	}
	day := int(d & 0x1F)
	month := int((d >> 5) & 0x0F)
	year := int((d >> 9) & 0x7F)
	if month < 1 || month > 12 || day < 1 || day > 31 || year > 99 {
		return time.Time{}
	}
	if year < 40 {
		year += 2000
	} else {
		year += 1900
	}
	min := int(t & 0x3F)
	hour := int((t >> 8) & 0x1F)
	if hour > 23 || min > 59 {
		hour, min = 0, 0
	}
	return time.Date(year, time.Month(month), day, hour, min, 0, 0, time.UTC)
}

// EncodeProDOSDate encodes t into the 4-byte packed ProDOS 8 date/time
// format. Returns four zero bytes if t is zero or outside 1940-2039.
func EncodeProDOSDate(t time.Time) [4]byte {
	var out [4]byte
	if t.IsZero() {
		return out
	}
	u := t.UTC()
	y := u.Year()
	if y < 1940 || y > 2039 {
		return out
	}
	var py uint16
	if y >= 2000 {
		py = uint16(y - 2000)
	} else {
		py = uint16(y - 1900)
	}
	d := (py << 9) | (uint16(u.Month()) << 5) | uint16(u.Day())
	tm := (uint16(u.Hour()) << 8) | uint16(u.Minute())
	binary.LittleEndian.PutUint16(out[0:2], d)
	binary.LittleEndian.PutUint16(out[2:4], tm)
	return out
}

// ProDOSDatesToAD converts creation and modification timestamps to AppleDouble
// entry 8 Dates using the RFC 1740 / Netatalk 2000-01-01 UTC epoch.
func ProDOSDatesToAD(create, modify time.Time) Dates {
	toAD := func(t time.Time) int32 {
		if t.IsZero() {
			return NoAppleDoubleDate
		}
		sec := t.UTC().Unix() - AppleDoubleEpoch.Unix()
		if sec < -0x7FFFFFFF || sec > 0x7FFFFFFF {
			return NoAppleDoubleDate
		}
		return int32(sec)
	}
	return Dates{
		Create: toAD(create),
		Modify: toAD(modify),
		Backup: NoAppleDoubleDate,
		Access: toAD(modify),
	}
}

// ADDatesToTimes converts AppleDouble entry 8 Dates (RFC 1740 / Netatalk
// 2000-01-01 UTC epoch) back to creation and modification timestamps.
// Unset (NoAppleDoubleDate or zero) values return the zero time.
func ADDatesToTimes(d Dates) (create, modify time.Time) {
	fromAD := func(v int32) time.Time {
		if v == NoAppleDoubleDate || v == 0 {
			return time.Time{}
		}
		return time.Unix(AppleDoubleEpoch.Unix()+int64(v), 0).UTC()
	}
	return fromAD(d.Create), fromAD(d.Modify)
}

// ValidateProDOSName checks whether base is a valid ProDOS 8 file name
// (1-15 characters, starts with an ASCII letter, contains only A-Z, 0-9, and
// '.'). It returns human-readable warnings for anything old ProDOS clients
// cannot use directly. Lowercase letters trigger a compatibility warning
// because ProDOS 8 expects uppercase (GS/OS stores a separate case bitmask).
func ValidateProDOSName(name string) []string {
	base := filepath.Base(name)
	if base == "" || base == "." || base == "/" {
		return []string{"empty ProDOS file name"}
	}
	var warns []string
	if len(base) > 15 {
		warns = append(warns, fmt.Sprintf("ProDOS name %q is %d characters (ProDOS limit is 15)", base, len(base)))
	}
	first := base[0]
	if !((first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z')) {
		warns = append(warns, fmt.Sprintf("ProDOS name %q must start with a letter A-Z", base))
	}
	hasLower := false
	var bad []byte
	seenBad := map[byte]bool{}
	for i := 0; i < len(base); i++ {
		c := base[i]
		switch {
		case c >= 'A' && c <= 'Z':
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= '0' && c <= '9', c == '.':
		default:
			if !seenBad[c] {
				seenBad[c] = true
				bad = append(bad, c)
			}
		}
	}
	if len(bad) > 0 {
		var parts []string
		for _, c := range bad {
			if c >= 0x20 && c < 0x7F {
				parts = append(parts, fmt.Sprintf("%q", c))
			} else {
				parts = append(parts, fmt.Sprintf("0x%02X", c))
			}
		}
		warns = append(warns, fmt.Sprintf("ProDOS name %q contains characters ProDOS 8 rejects (%s)", base, strings.Join(parts, ", ")))
	}
	if hasLower {
		warns = append(warns, fmt.Sprintf("ProDOS name %q uses lowercase letters (ProDOS 8 clients require uppercase)", base))
	}
	return warns
}

// IsValidProDOSName reports whether name is strictly valid for ProDOS 8
// without any warnings.
func IsValidProDOSName(name string) bool {
	return len(ValidateProDOSName(name)) == 0
}
