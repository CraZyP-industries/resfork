package hotline

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// ErrTooLarge is returned when a downloaded file exceeds the configured limit.
var ErrTooLarge = errors.New("hotline file exceeds maximum allowed size")

// FlatFile holds the decoded contents of a Hotline FILP flattened file object.
type FlatFile struct {
	Platform     string
	Type         [4]byte
	Creator      [4]byte
	FinderFlags  uint16
	Name         string
	Comment      string
	DataFork     []byte
	ResourceFork []byte
}

// ParseFILP reads a Hotline FILP flattened file object from r, enforcing maxBytes
// across the combined fork payloads.
func ParseFILP(r io.Reader, maxBytes int64) (*FlatFile, error) {
	var hdr [24]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, fmt.Errorf("reading FILP header: %w", err)
	}
	if string(hdr[0:4]) != magicFILP {
		return nil, fmt.Errorf("unexpected file transfer header %q (want FILP)", string(hdr[0:4]))
	}
	ver := binary.BigEndian.Uint16(hdr[4:6])
	if ver != 1 {
		return nil, fmt.Errorf("unsupported FILP version %d", ver)
	}
	forkCount := int(binary.BigEndian.Uint16(hdr[22:24]))
	if forkCount < 1 || forkCount > 16 {
		return nil, fmt.Errorf("unexpected FILP fork count %d", forkCount)
	}

	out := &FlatFile{}
	var totalRead int64
	for i := 0; i < forkCount; i++ {
		var fhdr [16]byte
		if _, err := io.ReadFull(r, fhdr[:]); err != nil {
			return nil, fmt.Errorf("reading FILP fork %d header: %w", i, err)
		}
		forkType := string(fhdr[0:4])
		comp := binary.BigEndian.Uint32(fhdr[4:8])
		if comp != 0 {
			return nil, fmt.Errorf("unsupported FILP compression %d in fork %q", comp, forkType)
		}
		size := int64(binary.BigEndian.Uint32(fhdr[12:16]))
		if maxBytes > 0 && totalRead+size > maxBytes {
			return nil, fmt.Errorf("%w (limit %d bytes)", ErrTooLarge, maxBytes)
		}
		data := make([]byte, size)
		if size > 0 {
			if _, err := io.ReadFull(r, data); err != nil {
				return nil, fmt.Errorf("reading FILP fork %q (%d bytes): %w", forkType, size, err)
			}
		}
		totalRead += size
		switch forkType {
		case "INFO":
			parseFILPInfo(data, out)
		case "DATA":
			out.DataFork = data
		case "MACR":
			out.ResourceFork = data
		}
	}
	return out, nil
}

func parseFILPInfo(b []byte, out *FlatFile) {
	// INFO layout (72 fixed bytes before NameSize):
	// 0..3 Platform, 4..7 Type, 8..11 Creator, 12..15 Flags,
	// 16..19 PlatformFlags, 20..51 RSVD (32), 52..59 CreateDate,
	// 60..67 ModifyDate, 68..69 NameScript, 70..71 NameSize
	if len(b) < 72 {
		return
	}
	out.Platform = string(b[0:4])
	copy(out.Type[:], b[4:8])
	copy(out.Creator[:], b[8:12])
	// Finder flags sit in the low 16 bits of the 32-bit Flags field (or high/low depending on server).
	flags32 := binary.BigEndian.Uint32(b[12:16])
	out.FinderFlags = uint16(flags32 & 0xffff)
	nameSize := int(binary.BigEndian.Uint16(b[70:72]))
	off := 72
	if off+nameSize <= len(b) {
		out.Name = string(b[off : off+nameSize])
		off += nameSize
	}
	if off+2 <= len(b) {
		commentSize := int(binary.BigEndian.Uint16(b[off : off+2]))
		off += 2
		if commentSize > 0 && off+commentSize <= len(b) {
			out.Comment = string(b[off : off+commentSize])
		}
	}
}
