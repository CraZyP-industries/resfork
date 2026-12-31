package hfs

import "fmt"

// Apple RLE decoding for NDIF chunks of type 0x81 (also used by DART images).
//
// The stream is a sequence of runs. Each run starts with a big-endian signed
// 16-bit count s; zero counts and counts outside (-20960, 20960) are skipped.
// A positive s introduces 2*s literal bytes. A negative s introduces two bytes
// A and B that alternate A, B, A, B... for -2*s bytes.
const appleRLEMaxRun = 20960

func decodeAppleRLE(src []byte, wantLen int) ([]byte, error) {
	if wantLen < 0 || wantLen > maxChunkDecompBytes {
		return nil, fmt.Errorf("rle: invalid output size %d", wantLen)
	}
	out := make([]byte, 0, wantLen)
	pos := 0
	for pos < len(src) && len(out) < wantLen {
		if pos+2 > len(src) {
			return nil, fmt.Errorf("rle: truncated run header")
		}
		s := int(int16(uint16(src[pos])<<8 | uint16(src[pos+1])))
		pos += 2
		if s == 0 || s >= appleRLEMaxRun || s <= -appleRLEMaxRun {
			continue
		}
		if s > 0 {
			n := s * 2
			if pos+n > len(src) {
				return nil, fmt.Errorf("rle: truncated literal run")
			}
			if len(out)+n > wantLen {
				return nil, fmt.Errorf("rle: output exceeds declared size %d", wantLen)
			}
			out = append(out, src[pos:pos+n]...)
			pos += n
			continue
		}
		if pos+2 > len(src) {
			return nil, fmt.Errorf("rle: truncated repeat run")
		}
		a, b := src[pos], src[pos+1]
		pos += 2
		n := -s * 2
		if len(out)+n > wantLen {
			return nil, fmt.Errorf("rle: output exceeds declared size %d", wantLen)
		}
		for i := 0; i < n; i++ {
			if i%2 == 0 {
				out = append(out, a)
			} else {
				out = append(out, b)
			}
		}
	}
	// A chunk's declared size is a whole number of sectors, but the encoded
	// data may stop short of that; the caller pads the rest with zeros.
	if len(out) > wantLen {
		return nil, fmt.Errorf("rle: decoded %d bytes, expected at most %d", len(out), wantLen)
	}
	return out, nil
}
