package hfs

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

// XZ / LZMA2 decoding for UDIF chunks of type 0x80000008.
// Written from the public .xz file format specification (tukaani.org) and the
// LZMA/LZMA2 format description.

const (
	lzmaNumStates      = 12
	lzmaNumLitStates   = 7
	lzmaNumPosBitsMax  = 4
	lzmaNumLenToPos    = 4
	lzmaMatchMinLen    = 2
	lzmaEndMarker      = 0xFFFFFFFF
	lzmaStartPosModel  = 4
	lzmaEndPosModel    = 14
	lzmaNumFullDist    = 1 << (lzmaEndPosModel / 2)
	lzmaNumAlignBits   = 4
	lzmaAlignTableSize = 1 << lzmaNumAlignBits
	lzmaProbInit       = 1024
)

type lzmaProbs struct {
	lc, lp, pb uint32

	isMatch     []uint16
	isRep       [lzmaNumStates]uint16
	isRepG0     [lzmaNumStates]uint16
	isRepG1     [lzmaNumStates]uint16
	isRepG2     [lzmaNumStates]uint16
	isRep0Long  []uint16
	posSlot     [lzmaNumLenToPos][1 << 6]uint16
	posDecoders [1 + lzmaNumFullDist - lzmaEndPosModel]uint16
	align       [lzmaAlignTableSize]uint16

	lenChoice, lenChoice2  uint16
	lenLow, lenMid         [1 << lzmaNumPosBitsMax][8]uint16
	lenHigh                [256]uint16
	repChoice, repChoice2  uint16
	repLow, repMid         [1 << lzmaNumPosBitsMax][8]uint16
	repHigh                [256]uint16
	literal                []uint16
	literalMask, posStMask uint32
}

func newLZMAProbs(props byte) (*lzmaProbs, error) {
	if props >= 9*5*5 {
		return nil, fmt.Errorf("lzma: invalid properties byte 0x%02x", props)
	}
	p := &lzmaProbs{}
	p.lc = uint32(props % 9)
	rest := uint32(props / 9)
	p.lp = rest % 5
	p.pb = rest / 5
	p.posStMask = 1<<p.pb - 1
	p.literalMask = 1<<p.lp - 1
	p.isMatch = make([]uint16, lzmaNumStates<<lzmaNumPosBitsMax)
	p.isRep0Long = make([]uint16, lzmaNumStates<<lzmaNumPosBitsMax)
	p.literal = make([]uint16, 0x300<<min(p.lc+p.lp, 12))
	if p.lc+p.lp > 12 {
		return nil, fmt.Errorf("lzma: lc+lp too large")
	}
	p.reset()
	return p, nil
}

func fillProbs(s []uint16) {
	for i := range s {
		s[i] = lzmaProbInit
	}
}

func (p *lzmaProbs) reset() {
	fillProbs(p.isMatch)
	fillProbs(p.isRep[:])
	fillProbs(p.isRepG0[:])
	fillProbs(p.isRepG1[:])
	fillProbs(p.isRepG2[:])
	fillProbs(p.isRep0Long)
	for i := range p.posSlot {
		fillProbs(p.posSlot[i][:])
	}
	fillProbs(p.posDecoders[:])
	fillProbs(p.align[:])
	p.lenChoice, p.lenChoice2 = lzmaProbInit, lzmaProbInit
	p.repChoice, p.repChoice2 = lzmaProbInit, lzmaProbInit
	for i := range p.lenLow {
		fillProbs(p.lenLow[i][:])
		fillProbs(p.lenMid[i][:])
		fillProbs(p.repLow[i][:])
		fillProbs(p.repMid[i][:])
	}
	fillProbs(p.lenHigh[:])
	fillProbs(p.repHigh[:])
	fillProbs(p.literal)
}

type lzmaRange struct {
	in   []byte
	pos  int
	rng  uint32
	code uint32
	bad  bool
}

func (r *lzmaRange) init() error {
	if len(r.in)-r.pos < 5 {
		return fmt.Errorf("lzma: truncated range coder stream")
	}
	if r.in[r.pos] != 0 {
		return fmt.Errorf("lzma: range coder stream does not start with 0")
	}
	r.code = binary.BigEndian.Uint32(r.in[r.pos+1 : r.pos+5])
	r.rng = 0xFFFFFFFF
	r.pos += 5
	return nil
}

func (r *lzmaRange) normalize() {
	if r.rng < 1<<24 {
		r.rng <<= 8
		var b byte
		if r.pos < len(r.in) {
			b = r.in[r.pos]
			r.pos++
		} else {
			// Allow a few reads past the end (LZMA streams may omit trailing zeros).
			r.pos++
			if r.pos > len(r.in)+5 {
				r.bad = true
			}
		}
		r.code = r.code<<8 | uint32(b)
	}
}

func (r *lzmaRange) bit(prob *uint16) uint32 {
	r.normalize()
	bound := (r.rng >> 11) * uint32(*prob)
	if r.code < bound {
		r.rng = bound
		*prob += (2048 - *prob) >> 5
		return 0
	}
	r.rng -= bound
	r.code -= bound
	*prob -= *prob >> 5
	return 1
}

func (r *lzmaRange) direct(n uint32) uint32 {
	var res uint32
	for ; n > 0; n-- {
		r.normalize()
		r.rng >>= 1
		r.code -= r.rng
		t := 0 - (r.code >> 31)
		r.code += r.rng & t
		res = res<<1 + t + 1
	}
	return res
}

func (r *lzmaRange) bitTree(probs []uint16, n uint32) uint32 {
	m := uint32(1)
	for i := uint32(0); i < n; i++ {
		m = m<<1 | r.bit(&probs[m])
	}
	return m - 1<<n
}

func (r *lzmaRange) bitTreeReverse(probs []uint16, n uint32) uint32 {
	m := uint32(1)
	var sym uint32
	for i := uint32(0); i < n; i++ {
		b := r.bit(&probs[m])
		m = m<<1 | b
		sym |= b << i
	}
	return sym
}

func (r *lzmaRange) lenDecode(choice, choice2 *uint16, low, mid *[1 << lzmaNumPosBitsMax][8]uint16, high *[256]uint16, posState uint32) uint32 {
	if r.bit(choice) == 0 {
		return r.bitTree(low[posState][:], 3)
	}
	if r.bit(choice2) == 0 {
		return 8 + r.bitTree(mid[posState][:], 3)
	}
	return 16 + r.bitTree(high[:], 8)
}

// lzmaDecodeStream decodes one LZMA chunk into out, appending to it, until
// out reaches limit bytes or the end marker is seen. It returns the updated
// output and whether an end marker was found.
type lzmaState struct {
	state                  uint32
	rep0, rep1, rep2, rep3 uint32
}

func lzmaDecodeChunk(rc *lzmaRange, p *lzmaProbs, st *lzmaState, out []byte, limit int, dictStart int) ([]byte, error) {
	for len(out) < limit {
		posState := uint32(len(out)-dictStart) & p.posStMask
		if rc.bad {
			return out, fmt.Errorf("lzma: input exhausted")
		}
		if rc.bit(&p.isMatch[(st.state<<lzmaNumPosBitsMax)+posState]) == 0 {
			// Literal.
			prev := byte(0)
			if len(out) > dictStart {
				prev = out[len(out)-1]
			}
			litState := ((uint32(len(out)-dictStart) & p.literalMask) << p.lc) | uint32(prev>>(8-p.lc))
			probs := p.literal[0x300*litState:]
			sym := uint32(1)
			if st.state >= lzmaNumLitStates {
				if uint64(st.rep0) >= uint64(len(out)-dictStart) {
					return out, fmt.Errorf("lzma: match distance beyond start of output")
				}
				matchByte := out[len(out)-int(st.rep0)-1]
				for sym < 0x100 {
					matchBit := uint32(matchByte>>7) & 1
					matchByte <<= 1
					b := rc.bit(&probs[((1+matchBit)<<8)+sym])
					sym = sym<<1 | b
					if matchBit != b {
						break
					}
				}
			}
			for sym < 0x100 {
				sym = sym<<1 | rc.bit(&probs[sym])
			}
			out = append(out, byte(sym))
			if st.state < 4 {
				st.state = 0
			} else if st.state < 10 {
				st.state -= 3
			} else {
				st.state -= 6
			}
			continue
		}
		var length uint32
		if rc.bit(&p.isRep[st.state]) == 0 {
			st.rep3, st.rep2, st.rep1 = st.rep2, st.rep1, st.rep0
			length = rc.lenDecode(&p.lenChoice, &p.lenChoice2, &p.lenLow, &p.lenMid, &p.lenHigh, posState)
			if st.state < lzmaNumLitStates {
				st.state = 7
			} else {
				st.state = 10
			}
			lenState := length
			if lenState >= lzmaNumLenToPos {
				lenState = lzmaNumLenToPos - 1
			}
			posSlot := rc.bitTree(p.posSlot[lenState][:], 6)
			if posSlot < lzmaStartPosModel {
				st.rep0 = posSlot
			} else {
				numDirect := posSlot>>1 - 1
				dist := (2 | posSlot&1) << numDirect
				if posSlot < lzmaEndPosModel {
					dist += rc.bitTreeReverse(p.posDecoders[dist-posSlot:], numDirect)
				} else {
					dist += rc.direct(numDirect-lzmaNumAlignBits) << lzmaNumAlignBits
					dist += rc.bitTreeReverse(p.align[:], lzmaNumAlignBits)
				}
				st.rep0 = dist
			}
			if st.rep0 == lzmaEndMarker {
				return out, nil // end marker
			}
		} else {
			if len(out) == dictStart {
				return out, fmt.Errorf("lzma: repeated match at start of output")
			}
			if rc.bit(&p.isRepG0[st.state]) == 0 {
				if rc.bit(&p.isRep0Long[(st.state<<lzmaNumPosBitsMax)+posState]) == 0 {
					if st.state < lzmaNumLitStates {
						st.state = 9
					} else {
						st.state = 11
					}
					if uint64(st.rep0) >= uint64(len(out)-dictStart) {
						return out, fmt.Errorf("lzma: match distance beyond start of output")
					}
					out = append(out, out[len(out)-int(st.rep0)-1])
					continue
				}
			} else {
				var dist uint32
				if rc.bit(&p.isRepG1[st.state]) == 0 {
					dist = st.rep1
				} else {
					if rc.bit(&p.isRepG2[st.state]) == 0 {
						dist = st.rep2
					} else {
						dist = st.rep3
						st.rep3 = st.rep2
					}
					st.rep2 = st.rep1
				}
				st.rep1 = st.rep0
				st.rep0 = dist
			}
			length = rc.lenDecode(&p.repChoice, &p.repChoice2, &p.repLow, &p.repMid, &p.repHigh, posState)
			if st.state < lzmaNumLitStates {
				st.state = 8
			} else {
				st.state = 11
			}
		}
		length += lzmaMatchMinLen
		if uint64(st.rep0) >= uint64(len(out)-dictStart) {
			return out, fmt.Errorf("lzma: match distance beyond start of output")
		}
		if len(out)+int(length) > limit {
			return out, fmt.Errorf("lzma: output exceeds declared size")
		}
		for i := uint32(0); i < length; i++ {
			out = append(out, out[len(out)-int(st.rep0)-1])
		}
	}
	return out, nil
}

// decodeLZMA2 decodes an LZMA2 stream into at most wantLen bytes.
func decodeLZMA2(src []byte, wantLen int) ([]byte, error) {
	out, _, err := decodeLZMA2Consumed(src, wantLen)
	return out, err
}

// decodeLZMA2Consumed also returns the number of input bytes used, up to and
// including the LZMA2 end marker.
func decodeLZMA2Consumed(src []byte, wantLen int) ([]byte, int, error) {
	out := make([]byte, 0, wantLen)
	var p *lzmaProbs
	st := &lzmaState{}
	dictStart := 0
	needDictReset := true
	pos := 0
	for {
		if pos >= len(src) {
			return nil, 0, fmt.Errorf("lzma2: missing end marker")
		}
		ctrl := src[pos]
		pos++
		if ctrl == 0 {
			return out, pos, nil
		}
		if ctrl == 1 || ctrl == 2 {
			if pos+2 > len(src) {
				return nil, 0, fmt.Errorf("lzma2: truncated uncompressed chunk header")
			}
			size := int(binary.BigEndian.Uint16(src[pos:pos+2])) + 1
			pos += 2
			if pos+size > len(src) {
				return nil, 0, fmt.Errorf("lzma2: truncated uncompressed chunk")
			}
			if ctrl == 1 {
				dictStart = len(out)
			} else if needDictReset {
				return nil, 0, fmt.Errorf("lzma2: first chunk does not reset the dictionary")
			}
			needDictReset = false
			if len(out)+size > wantLen {
				return nil, 0, fmt.Errorf("lzma2: output exceeds declared size %d", wantLen)
			}
			out = append(out, src[pos:pos+size]...)
			pos += size
			st = &lzmaState{}
			continue
		}
		if ctrl < 0x80 {
			return nil, 0, fmt.Errorf("lzma2: invalid control byte 0x%02x", ctrl)
		}
		if pos+4 > len(src) {
			return nil, 0, fmt.Errorf("lzma2: truncated chunk header")
		}
		unpackSize := (int(ctrl&0x1F) << 16) | int(binary.BigEndian.Uint16(src[pos:pos+2]))
		unpackSize++
		packSize := int(binary.BigEndian.Uint16(src[pos+2:pos+4])) + 1
		pos += 4
		reset := (ctrl >> 5) & 3
		if reset >= 2 {
			if pos >= len(src) {
				return nil, 0, fmt.Errorf("lzma2: missing properties byte")
			}
			np, err := newLZMAProbs(src[pos])
			if err != nil {
				return nil, 0, err
			}
			p = np
			pos++
		} else if p != nil && reset == 1 {
			p.reset()
		}
		if p == nil {
			return nil, 0, fmt.Errorf("lzma2: compressed chunk before properties")
		}
		if reset == 3 {
			dictStart = len(out)
		} else if needDictReset {
			return nil, 0, fmt.Errorf("lzma2: first chunk does not reset the dictionary")
		}
		needDictReset = false
		if reset >= 1 {
			st = &lzmaState{}
		}
		if pos+packSize > len(src) {
			return nil, 0, fmt.Errorf("lzma2: truncated compressed chunk")
		}
		if len(out)+unpackSize > wantLen {
			return nil, 0, fmt.Errorf("lzma2: output exceeds declared size %d", wantLen)
		}
		rc := &lzmaRange{in: src[pos : pos+packSize]}
		if err := rc.init(); err != nil {
			return nil, 0, err
		}
		before := len(out)
		var err error
		out, err = lzmaDecodeChunk(rc, p, st, out, before+unpackSize, dictStart)
		if err != nil {
			return nil, 0, err
		}
		if len(out) != before+unpackSize {
			return nil, 0, fmt.Errorf("lzma2: chunk produced %d bytes, expected %d", len(out)-before, unpackSize)
		}
		pos += packSize
	}
}

func xzVarint(b []byte, pos int, limit int) (uint64, int, error) {
	var v uint64
	for i := 0; i < 9; i++ {
		if pos >= limit {
			return 0, pos, fmt.Errorf("xz: truncated variable-length integer")
		}
		c := b[pos]
		pos++
		if i > 0 && c == 0 {
			return 0, pos, fmt.Errorf("xz: non-canonical variable-length integer")
		}
		v |= uint64(c&0x7F) << (7 * i)
		if c&0x80 == 0 {
			return v, pos, nil
		}
	}
	return 0, pos, fmt.Errorf("xz: variable-length integer too long")
}

// decodeXZ decodes a single-stream .xz container holding LZMA2 data, as used
// by UDIF LZMA chunks. Output is limited to wantLen bytes.
func decodeXZ(src []byte, wantLen int) ([]byte, error) {
	if len(src) < 12+8 || string(src[:6]) != "\xfd7zXZ\x00" {
		return nil, fmt.Errorf("xz: missing stream header")
	}
	if src[6] != 0 || src[7]&0xF0 != 0 {
		return nil, fmt.Errorf("xz: unsupported stream flags")
	}
	if crc32.ChecksumIEEE(src[6:8]) != binary.LittleEndian.Uint32(src[8:12]) {
		return nil, fmt.Errorf("xz: stream header CRC mismatch")
	}
	checkID := src[7] & 0x0F
	checkSize := 0
	switch checkID {
	case 0:
	case 1, 2, 3:
		checkSize = 4
	case 4, 5, 6:
		checkSize = 8
	case 7, 8, 9:
		checkSize = 16
	default:
		checkSize = 32
	}
	pos := 12
	var out []byte
	for {
		if pos >= len(src) {
			return nil, fmt.Errorf("xz: missing index")
		}
		if src[pos] == 0 {
			// Index indicator: done with blocks.
			break
		}
		hdrSize := (int(src[pos]) + 1) * 4
		if pos+hdrSize > len(src) {
			return nil, fmt.Errorf("xz: truncated block header")
		}
		hdr := src[pos : pos+hdrSize]
		if crc32.ChecksumIEEE(hdr[:hdrSize-4]) != binary.LittleEndian.Uint32(hdr[hdrSize-4:]) {
			return nil, fmt.Errorf("xz: block header CRC mismatch")
		}
		flags := hdr[1]
		if flags&0x3C != 0 {
			return nil, fmt.Errorf("xz: reserved block flags set")
		}
		nfilters := int(flags&3) + 1
		hp := 2
		limit := hdrSize - 4
		var compSize, uncompSize uint64 = 0, 0
		haveComp, haveUncomp := false, false
		var err error
		if flags&0x40 != 0 {
			compSize, hp, err = xzVarint(hdr, hp, limit)
			if err != nil {
				return nil, err
			}
			haveComp = true
		}
		if flags&0x80 != 0 {
			uncompSize, hp, err = xzVarint(hdr, hp, limit)
			if err != nil {
				return nil, err
			}
			haveUncomp = true
		}
		for i := 0; i < nfilters; i++ {
			var id, psz uint64
			id, hp, err = xzVarint(hdr, hp, limit)
			if err != nil {
				return nil, err
			}
			psz, hp, err = xzVarint(hdr, hp, limit)
			if err != nil {
				return nil, err
			}
			if psz > uint64(limit-hp) {
				return nil, fmt.Errorf("xz: filter properties out of range")
			}
			if i != nfilters-1 || id != 0x21 {
				return nil, fmt.Errorf("xz: unsupported filter 0x%x in disk image chunk", id)
			}
			if psz != 1 {
				return nil, fmt.Errorf("xz: invalid LZMA2 properties")
			}
			hp += int(psz)
		}
		for ; hp < limit; hp++ {
			if hdr[hp] != 0 {
				return nil, fmt.Errorf("xz: non-zero block header padding")
			}
		}
		dataStart := pos + hdrSize
		dataLen := len(src) - dataStart
		if haveComp {
			if compSize > uint64(dataLen) {
				return nil, fmt.Errorf("xz: compressed size out of range")
			}
			dataLen = int(compSize)
		}
		blockLimit := wantLen - len(out)
		if haveUncomp && uncompSize < uint64(blockLimit) {
			blockLimit = int(uncompSize)
		}
		if blockLimit < 0 {
			return nil, fmt.Errorf("xz: output exceeds declared size %d", wantLen)
		}
		blk, err := decodeLZMA2(src[dataStart:dataStart+dataLen], blockLimit)
		if err != nil {
			return nil, err
		}
		if haveUncomp && uint64(len(blk)) != uncompSize {
			return nil, fmt.Errorf("xz: block produced %d bytes, expected %d", len(blk), uncompSize)
		}
		if haveComp {
			end := dataStart + dataLen
			pad := (4 - dataLen%4) % 4
			end += pad
			if end+checkSize > len(src) {
				return nil, fmt.Errorf("xz: truncated block")
			}
			if checkID == 1 && crc32.ChecksumIEEE(blk) != binary.LittleEndian.Uint32(src[end:end+4]) {
				return nil, fmt.Errorf("xz: block CRC32 mismatch")
			}
			pos = end + checkSize
		} else {
			// Some writers (for example Python's lzma module) omit the sizes
			// from the block header; the LZMA2 end marker gives the length.
			blk, used, err := decodeLZMA2Consumed(src[dataStart:dataStart+dataLen], blockLimit)
			if err != nil {
				return nil, err
			}
			if haveUncomp && uint64(len(blk)) != uncompSize {
				return nil, fmt.Errorf("xz: block produced %d bytes, expected %d", len(blk), uncompSize)
			}
			end := dataStart + used
			end += (4 - used%4) % 4
			if end+checkSize > len(src) {
				return nil, fmt.Errorf("xz: truncated block")
			}
			if checkID == 1 && crc32.ChecksumIEEE(blk) != binary.LittleEndian.Uint32(src[end:end+4]) {
				return nil, fmt.Errorf("xz: block CRC32 mismatch")
			}
			pos = end + checkSize
			out = append(out, blk...)
			if len(out) > wantLen {
				return nil, fmt.Errorf("xz: output exceeds declared size %d", wantLen)
			}
			continue
		}
		out = append(out, blk...)
		if len(out) > wantLen {
			return nil, fmt.Errorf("xz: output exceeds declared size %d", wantLen)
		}
	}
	return out, nil
}
