package hfs

import "fmt"

// KenCode decoding for Disk Copy 6 NDIF chunks of type 0x80.
//
// KenCode is an LZ77-style bit stream. The decoder below was written from the
// BSD-3-Clause ndif2raw decoder by mhjacobson and contributors
// (github.com/mhjacobson/ndif2raw), reimplemented in Go with bounds checks.
// KenCode stops when the declared output size is reached, so callers must pass
// the exact decompressed chunk size.

type kenBits struct {
	src    []byte
	bitpos int
	bitlen int
}

// bits reads n bits (n <= 24), most significant bit first.
func (k *kenBits) bits(n int) (uint32, error) {
	if n == 0 {
		return 0, nil
	}
	if k.bitpos+n > k.bitlen {
		return 0, fmt.Errorf("kencode: input exhausted")
	}
	var v uint32
	for i := 0; i < n; i++ {
		p := k.bitpos + i
		b := (k.src[p/8] >> uint(7-(p&7))) & 1
		v = v<<1 | uint32(b)
	}
	k.bitpos += n
	return v, nil
}

func (k *kenBits) copyLen() (int, error) {
	idx := 0
	for idx < 10 {
		b, err := k.bits(1)
		if err != nil {
			return 0, err
		}
		if b == 0 {
			break
		}
		idx++
	}
	rd := func(n int) (int, error) { v, err := k.bits(n); return int(v), err }
	switch idx {
	case 0:
		return rd(1)
	case 1:
		b, err := rd(1)
		if err != nil || b == 0 {
			return 2, err
		}
		v, err := rd(1)
		return v + 3, err
	case 2:
		b, err := rd(1)
		if err != nil {
			return 0, err
		}
		if b != 0 {
			v, err := rd(2)
			return v + 7, err
		}
		v, err := rd(1)
		return v + 5, err
	case 3:
		v, err := rd(3)
		return v + 11, err
	case 4:
		v, err := rd(3)
		return v + 19, err
	case 5:
		v, err := rd(5)
		return v + 27, err
	case 6:
		v, err := rd(6)
		return v + 59, err
	case 7:
		v, err := rd(7)
		return v + 123, err
	case 8:
		v, err := rd(8)
		return v + 251, err
	case 9:
		v, err := rd(9)
		return v + 507, err
	default:
		v, err := rd(10)
		return v + 1019, err
	}
}

func (k *kenBits) litLen() (int, error) {
	b, err := k.bits(1)
	if err != nil {
		return 0, err
	}
	if b == 0 {
		return 1, nil
	}
	c, err := k.bits(2)
	if err != nil {
		return 0, err
	}
	switch c {
	case 0:
		return 2, nil
	case 1:
		return 3, nil
	case 2:
		v, err := k.bits(2)
		return int(v) + 4, err
	}
	rb, err := k.bits(4)
	if err != nil {
		return 0, err
	}
	switch {
	case rb < 8:
		return int(rb) + 8, nil
	case rb < 12:
		v, err := k.bits(2)
		return int(v) + int(rb)*4 - 16, err
	default:
		v, err := k.bits(3)
		return int(v) + int(rb)*8 - 64, err
	}
}

const kenNodeCount = 10240 // fixed for NDIF images

func (k *kenBits) copyOffset(dstPos int) (int, error) {
	bitLen := 0
	switch {
	case dstPos > 172032 && kenNodeCount > 131072:
		bitLen = 14
	case dstPos > 70000 && kenNodeCount > 65536:
		bitLen = 13
	case dstPos > 43008 && kenNodeCount > 32768:
		bitLen = 12
	case dstPos > 21504 && kenNodeCount > 16384:
		bitLen = 11
	case dstPos > 10752 && kenNodeCount > 8192:
		bitLen = 10
	case dstPos > 5376 && kenNodeCount > 4096:
		bitLen = 9
	case dstPos > 2688 && kenNodeCount > 2048:
		bitLen = 8
	case dstPos > 1000:
		bitLen = 7
	case dstPos > 672:
		bitLen = 6
	case dstPos > 160:
		bitLen = 5
	case dstPos > 80:
		bitLen = 4
	case dstPos > 40:
		bitLen = 3
	case dstPos > 20:
		bitLen = 2
	case dstPos > 10:
		bitLen = 1
	}
	b, err := k.bits(1)
	if err != nil {
		return 0, err
	}
	if b == 0 {
		v, err := k.bits(bitLen)
		return int(v) + 1, err
	}
	base := 1 << uint(bitLen)
	b, err = k.bits(1)
	if err != nil {
		return 0, err
	}
	if b != 0 {
		base = 5*base + 1
		if base+1 >= dstPos {
			v, err := k.bits(1)
			return base + int(v), err
		}
		if base+3 >= dstPos {
			v, err := k.bits(2)
			return base + int(v), err
		}
		j := base + 3
		for i := 3; i <= bitLen+4; i++ {
			j += 1 << uint(i-1)
			kk := j
			if j == 1664 {
				kk = 1644
			}
			if kk >= dstPos || i == bitLen+4 {
				v, err := k.bits(i)
				return base + int(v), err
			}
		}
	}
	v, err := k.bits(bitLen + 2)
	return base + int(v) + 1, err
}

// decodeKenCode decodes a KenCode chunk to exactly wantLen bytes.
func decodeKenCode(src []byte, wantLen int) ([]byte, error) {
	if wantLen < 0 || wantLen > maxChunkDecompBytes {
		return nil, fmt.Errorf("kencode: invalid output size %d", wantLen)
	}
	k := &kenBits{src: src, bitlen: len(src) * 8}
	out := make([]byte, 0, wantLen)
	allowLit := true
	for len(out) < wantLen {
		if k.bitpos >= k.bitlen {
			return nil, fmt.Errorf("kencode: input exhausted after %d of %d bytes", len(out), wantLen)
		}
		cl, err := k.copyLen()
		if err != nil {
			return nil, err
		}
		if cl == 0 && allowLit {
			ll, err := k.litLen()
			if err != nil {
				return nil, err
			}
			if ll > wantLen-len(out) {
				return nil, fmt.Errorf("kencode: literal run exceeds chunk size")
			}
			for i := 0; i < ll; i++ {
				v, err := k.bits(8)
				if err != nil {
					return nil, err
				}
				out = append(out, byte(v))
			}
			allowLit = ll > 62
			continue
		}
		if allowLit {
			cl += 2
		} else {
			cl += 3
		}
		off, err := k.copyOffset(len(out))
		if err != nil {
			return nil, err
		}
		if off <= 0 || off > len(out) {
			return nil, fmt.Errorf("kencode: match distance %d beyond start of output", off)
		}
		if cl > wantLen-len(out) {
			return nil, fmt.Errorf("kencode: match exceeds chunk size")
		}
		for i := 0; i < cl; i++ {
			out = append(out, out[len(out)-off])
		}
		allowLit = true
	}
	return out, nil
}
