package codec

import (
	"encoding/binary"
	"fmt"
)

// MacBinary header layout (128 bytes):
//
//	  0      old version, must be 0
//	  1      filename length (1..63)
//	  2..64  filename
//	 65..68  type
//	 69..72  creator
//	 73      Finder flags, high byte
//	 74      zero
//	 75..80  position in window
//	 81      protected flag
//	 82      zero
//	 83..86  data fork length
//	 87..90  resource fork length
//	 91..94  creation date
//	 95..98  modification date
//	 99..100 Get Info comment length (MacBinary I)
//	101      Finder flags, low byte (MacBinary II)
//	102..105 "mBIN" signature (MacBinary III)
//	116..119 uncompressed length (MacBinary III)
//	122      version of MacBinary that wrote the file (129 = II, 130 = III)
//	123      minimum version needed to read (129)
//	124..125 CRC-16 of bytes 0..123
const macBinaryHeaderLen = 128

// IsMacBinary reports whether b starts with a valid MacBinary I/II/III header.
// Unlike DecodeMacBinary it does not need the whole file, so b may be just the
// first few KB of a larger file.
func IsMacBinary(b []byte) bool {
	if len(b) < macBinaryHeaderLen {
		return false
	}
	h := b[:macBinaryHeaderLen]
	if h[0] != 0 || h[1] < 1 || h[1] > 63 || h[74] != 0 || h[82] != 0 {
		return false
	}
	stored := binary.BigEndian.Uint16(h[124:126])
	if stored != 0 {
		return stored == CRC16(h[:124])
	}
	return h[122] == 0 && h[123] == 0
}

// DecodeMacBinary decodes a MacBinary I, II, or III file.
func DecodeMacBinary(b []byte) (*File, error) {
	if len(b) < macBinaryHeaderLen {
		return nil, fmt.Errorf("%w: MacBinary header too short", ErrFormat)
	}
	h := b[:macBinaryHeaderLen]
	if h[0] != 0 {
		return nil, fmt.Errorf("%w: MacBinary byte 0 is not zero", ErrFormat)
	}
	nameLen := int(h[1])
	if nameLen < 1 || nameLen > 63 {
		return nil, fmt.Errorf("%w: MacBinary filename length %d out of range", ErrFormat, nameLen)
	}
	if h[74] != 0 || h[82] != 0 {
		return nil, fmt.Errorf("%w: MacBinary reserved bytes are not zero", ErrFormat)
	}
	storedCRC := binary.BigEndian.Uint16(h[124:126])
	calcCRC := CRC16(h[:124])
	version := "MacBinary I"
	switch {
	case storedCRC != 0 && storedCRC == calcCRC:
		switch h[122] {
		case 130:
			version = "MacBinary III"
		case 129:
			version = "MacBinary II"
		default:
			version = "MacBinary II"
		}
		if string(h[102:106]) == "mBIN" {
			version = "MacBinary III"
		}
	case storedCRC == 0 && h[122] == 0 && h[123] == 0:
		version = "MacBinary I"
	case storedCRC != 0 && storedCRC != calcCRC:
		return nil, fmt.Errorf("%w: MacBinary header CRC stored 0x%04x, computed 0x%04x", ErrCRC, storedCRC, calcCRC)
	default:
		return nil, fmt.Errorf("%w: MacBinary header has inconsistent version fields", ErrFormat)
	}

	dlen := uint64(binary.BigEndian.Uint32(h[83:87]))
	rlen := uint64(binary.BigEndian.Uint32(h[87:91]))
	dataStart := uint64(macBinaryHeaderLen)
	// MacBinary II secondary header.
	if version != "MacBinary I" {
		if sec := uint64(binary.BigEndian.Uint16(h[120:122])); sec != 0 {
			dataStart += sec + uint64(pad128(int(sec)))
		}
	}
	resStart := dataStart + dlen + uint64(pad128(int(dlen)))
	end := resStart + rlen
	if dlen > uint64(len(b)) || rlen > uint64(len(b)) || end > uint64(len(b)) || resStart > uint64(len(b)) {
		return nil, fmt.Errorf("%w: MacBinary fork lengths exceed file size", ErrFormat)
	}

	f := &File{
		Name:         string(h[2 : 2+nameLen]),
		Type:         string(h[65:69]),
		Creator:      string(h[69:73]),
		DataFork:     append([]byte(nil), b[dataStart:dataStart+dlen]...),
		ResourceFork: append([]byte(nil), b[resStart:resStart+rlen]...),
		Created:      binary.BigEndian.Uint32(h[91:95]),
		Modified:     binary.BigEndian.Uint32(h[95:99]),
		Format:       "macbinary",
		Version:      version,
	}
	f.Flags = uint16(h[73]) << 8
	if version != "MacBinary I" {
		f.Flags |= uint16(h[101])
	}
	copy(f.FinderInfo[0:4], h[65:69])
	copy(f.FinderInfo[4:8], h[69:73])
	f.FinderInfo[8] = h[73]
	copy(f.FinderInfo[10:16], h[75:81])
	if version != "MacBinary I" {
		f.FinderInfo[9] = h[101]
	}
	f.HasFinder = true
	return f, nil
}

// EncodeMacBinary encodes f as MacBinary III.
func EncodeMacBinary(f *File) []byte {
	h := make([]byte, macBinaryHeaderLen)
	name := f.Name
	if len(name) > 63 {
		name = name[:63]
	}
	if name == "" {
		name = "untitled"
	}
	h[1] = byte(len(name))
	copy(h[2:65], name)
	typ, cre := f.Type, f.Creator
	if f.HasFinder {
		typ, cre = string(f.FinderInfo[0:4]), string(f.FinderInfo[4:8])
	}
	copy(h[65:69], fit4(typ))
	copy(h[69:73], fit4(cre))
	flags := f.Flags
	if f.HasFinder {
		flags = binary.BigEndian.Uint16(f.FinderInfo[8:10])
		copy(h[75:81], f.FinderInfo[10:16])
	}
	h[73] = byte(flags >> 8)
	h[101] = byte(flags)
	binary.BigEndian.PutUint32(h[83:87], uint32(len(f.DataFork)))
	binary.BigEndian.PutUint32(h[87:91], uint32(len(f.ResourceFork)))
	binary.BigEndian.PutUint32(h[91:95], f.Created)
	binary.BigEndian.PutUint32(h[95:99], f.Modified)
	copy(h[102:106], "mBIN")
	binary.BigEndian.PutUint32(h[116:120], uint32(macBinaryHeaderLen+len(f.DataFork)+pad128(len(f.DataFork))+len(f.ResourceFork)+pad128(len(f.ResourceFork))))
	h[122] = 130
	h[123] = 129
	binary.BigEndian.PutUint16(h[124:126], CRC16(h[:124]))

	out := make([]byte, 0, macBinaryHeaderLen+len(f.DataFork)+len(f.ResourceFork)+256)
	out = append(out, h...)
	out = append(out, f.DataFork...)
	out = append(out, make([]byte, pad128(len(f.DataFork)))...)
	out = append(out, f.ResourceFork...)
	out = append(out, make([]byte, pad128(len(f.ResourceFork)))...)
	return out
}

func fit4(s string) string {
	b := []byte("    ")
	copy(b, s)
	return string(b)
}
