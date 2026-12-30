// Package codec encodes and decodes Classic Mac OS container formats:
// MacBinary I/II/III, BinHex 4.0, and AppleSingle.
package codec

import "errors"

// File is a decoded Classic Mac file.
type File struct {
	Name         string
	Type         string
	Creator      string
	Flags        uint16 // full 16-bit Finder flags
	FinderInfo   [32]byte
	HasFinder    bool
	DataFork     []byte
	ResourceFork []byte
	Created      uint32 // seconds since 1904-01-01
	Modified     uint32
	Comment      string
	Format       string // "macbinary", "binhex", "applesingle"
	Version      string // e.g. "MacBinary II"
	// ProDOS is AppleDouble/AppleSingle entry 11, when present.
	ProDOS    []byte
	HasProDOS bool
}

// Errors shared by codecs.
var (
	ErrFormat = errors.New("unrecognized or corrupt container")
	ErrCRC    = errors.New("CRC mismatch")
)

// CRC16 computes CRC-16/XMODEM (polynomial 0x1021, init 0), the checksum used
// by MacBinary and BinHex.
func CRC16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func pad128(n int) int {
	if r := n % 128; r != 0 {
		return 128 - r
	}
	return 0
}
