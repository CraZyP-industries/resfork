package codec

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// BinHexAlphabet is the 64-character BinHex 4.0 encoding alphabet.
const BinHexAlphabet = "!\"#$%&'()*+,-012345689@ABCDEFGHIJKLMNPQRSTUVXYZ[`abcdefhijklmpqr"

// BinHexBanner is the text line that starts a BinHex 4.0 file.
const BinHexBanner = "(This file must be converted with BinHex 4.0)"

var binhexRev = func() [256]int8 {
	var t [256]int8
	for i := range t {
		t[i] = -1
	}
	for i := 0; i < len(BinHexAlphabet); i++ {
		t[BinHexAlphabet[i]] = int8(i)
	}
	return t
}()

// IsBinHex reports whether b looks like a BinHex 4.0 file.
func IsBinHex(b []byte) bool {
	head := b
	if len(head) > 4096 {
		head = head[:4096]
	}
	return bytes.Contains(head, []byte("converted with BinHex")) || (len(b) > 0 && b[0] == ':' && bytes.Contains(head, []byte("\n:")))
}

func binhexDecodeChars(b []byte) ([]byte, error) {
	// Find the start colon: after the banner line if present, else the first colon.
	start := -1
	if i := bytes.Index(b, []byte("BinHex")); i >= 0 {
		if j := bytes.IndexByte(b[i:], ':'); j >= 0 {
			start = i + j
		}
	} else {
		start = bytes.IndexByte(b, ':')
	}
	if start < 0 {
		return nil, fmt.Errorf("%w: BinHex start ':' not found", ErrFormat)
	}
	var vals []byte
	closed := false
	for _, c := range b[start+1:] {
		if c == ':' {
			closed = true
			break
		}
		if c == '\r' || c == '\n' || c == ' ' || c == '\t' {
			continue
		}
		v := binhexRev[c]
		if v < 0 {
			return nil, fmt.Errorf("%w: invalid BinHex character %q", ErrFormat, c)
		}
		vals = append(vals, byte(v))
	}
	if !closed {
		return nil, fmt.Errorf("%w: BinHex end ':' not found", ErrFormat)
	}
	out := make([]byte, 0, len(vals)*3/4)
	var acc uint32
	var bits uint
	for _, v := range vals {
		acc = acc<<6 | uint32(v)
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>bits))
		}
	}
	return out, nil
}

// rleDecode expands BinHex run-length encoding. 0x90 0x00 is a literal 0x90;
// 0x90 n repeats the previous byte so it appears n times in total.
func rleDecode(in []byte) ([]byte, error) {
	out := make([]byte, 0, len(in))
	for i := 0; i < len(in); i++ {
		c := in[i]
		if c != 0x90 {
			out = append(out, c)
			continue
		}
		if i+1 >= len(in) {
			return nil, fmt.Errorf("%w: truncated BinHex RLE marker", ErrFormat)
		}
		n := in[i+1]
		i++
		if n == 0 {
			out = append(out, 0x90)
			continue
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("%w: BinHex RLE repeat with no previous byte", ErrFormat)
		}
		if n == 1 {
			// A repeat count of 1 means no extra copies.
			continue
		}
		prev := out[len(out)-1]
		for k := 1; k < int(n); k++ {
			out = append(out, prev)
		}
	}
	return out, nil
}

func rleEncode(in []byte) []byte {
	out := make([]byte, 0, len(in))
	i := 0
	for i < len(in) {
		c := in[i]
		j := i + 1
		for j < len(in) && in[j] == c && j-i < 255 {
			j++
		}
		run := j - i
		emit := func(b byte) {
			out = append(out, b)
			if b == 0x90 {
				out = append(out, 0)
			}
		}
		if c == 0x90 {
			for k := 0; k < run; k++ {
				emit(0x90)
			}
		} else if run >= 4 {
			out = append(out, c, 0x90, byte(run))
		} else {
			for k := 0; k < run; k++ {
				out = append(out, c)
			}
		}
		i = j
	}
	return out
}

func checkCRC(data []byte, stored uint16, what string) error {
	if calc := CRC16(data); calc != stored {
		return fmt.Errorf("%w: BinHex %s CRC stored 0x%04x, computed 0x%04x", ErrCRC, what, stored, calc)
	}
	return nil
}

// DecodeBinHex decodes a BinHex 4.0 file.
func DecodeBinHex(b []byte) (*File, error) {
	packed, err := binhexDecodeChars(b)
	if err != nil {
		return nil, err
	}
	d, err := rleDecode(packed)
	if err != nil {
		return nil, err
	}
	if len(d) < 1 {
		return nil, fmt.Errorf("%w: empty BinHex data", ErrFormat)
	}
	nameLen := int(d[0])
	if nameLen < 1 || nameLen > 63 {
		return nil, fmt.Errorf("%w: BinHex filename length %d out of range", ErrFormat, nameLen)
	}
	hdrLen := 1 + nameLen + 1 + 4 + 4 + 2 + 4 + 4
	if len(d) < hdrLen+2 {
		return nil, fmt.Errorf("%w: truncated BinHex header", ErrFormat)
	}
	p := 1
	name := string(d[p : p+nameLen])
	p += nameLen
	p++ // version byte
	f := &File{Name: name, Format: "binhex", Version: "BinHex 4.0"}
	f.Type = string(d[p : p+4])
	p += 4
	f.Creator = string(d[p : p+4])
	p += 4
	f.Flags = binary.BigEndian.Uint16(d[p : p+2])
	p += 2
	dlen := uint64(binary.BigEndian.Uint32(d[p : p+4]))
	p += 4
	rlen := uint64(binary.BigEndian.Uint32(d[p : p+4]))
	p += 4
	if err := checkCRC(d[:p], binary.BigEndian.Uint16(d[p:p+2]), "header"); err != nil {
		return nil, err
	}
	p += 2
	if dlen+rlen+4 > uint64(len(d)-p) {
		return nil, fmt.Errorf("%w: BinHex fork lengths exceed data", ErrFormat)
	}
	f.DataFork = append([]byte(nil), d[p:p+int(dlen)]...)
	p += int(dlen)
	if err := checkCRC(f.DataFork, binary.BigEndian.Uint16(d[p:p+2]), "data fork"); err != nil {
		return nil, err
	}
	p += 2
	f.ResourceFork = append([]byte(nil), d[p:p+int(rlen)]...)
	p += int(rlen)
	if p+2 > len(d) {
		return nil, fmt.Errorf("%w: missing BinHex resource fork CRC", ErrFormat)
	}
	if err := checkCRC(f.ResourceFork, binary.BigEndian.Uint16(d[p:p+2]), "resource fork"); err != nil {
		return nil, err
	}
	copy(f.FinderInfo[0:4], f.Type)
	copy(f.FinderInfo[4:8], f.Creator)
	binary.BigEndian.PutUint16(f.FinderInfo[8:10], f.Flags)
	f.HasFinder = true
	return f, nil
}

func appendCRC(b []byte) []byte {
	var c [2]byte
	binary.BigEndian.PutUint16(c[:], CRC16(b))
	return append(b, c[:]...)
}

// EncodeBinHex encodes f as BinHex 4.0.
func EncodeBinHex(f *File) []byte {
	name := f.Name
	if len(name) > 63 {
		name = name[:63]
	}
	if name == "" {
		name = "untitled"
	}
	typ, cre, flags := f.Type, f.Creator, f.Flags
	if f.HasFinder {
		typ, cre = string(f.FinderInfo[0:4]), string(f.FinderInfo[4:8])
		flags = binary.BigEndian.Uint16(f.FinderInfo[8:10])
	}
	var h []byte
	h = append(h, byte(len(name)))
	h = append(h, name...)
	h = append(h, 0)
	h = append(h, fit4(typ)...)
	h = append(h, fit4(cre)...)
	h = binary.BigEndian.AppendUint16(h, flags)
	h = binary.BigEndian.AppendUint32(h, uint32(len(f.DataFork)))
	h = binary.BigEndian.AppendUint32(h, uint32(len(f.ResourceFork)))
	raw := appendCRC(h)
	raw = append(raw, f.DataFork...)
	raw = appendCRC(raw)
	raw = append(raw, f.ResourceFork...)
	raw = appendCRC(raw)

	packed := rleEncode(raw)
	var enc strings.Builder
	var acc uint32
	var bits uint
	for _, b := range packed {
		acc = acc<<8 | uint32(b)
		bits += 8
		for bits >= 6 {
			bits -= 6
			enc.WriteByte(BinHexAlphabet[(acc>>bits)&0x3f])
		}
	}
	if bits > 0 {
		enc.WriteByte(BinHexAlphabet[(acc<<(6-bits))&0x3f])
	}
	s := enc.String()
	var out strings.Builder
	out.WriteString(BinHexBanner)
	out.WriteString("\r")
	out.WriteString(":")
	col := 1
	for i := 0; i < len(s); i++ {
		if col == 64 {
			out.WriteString("\r")
			col = 0
		}
		out.WriteByte(s[i])
		col++
	}
	out.WriteString(":")
	out.WriteString("\r")
	return []byte(out.String())
}
