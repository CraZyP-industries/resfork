package hfs

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

// LZFSE decoding for UDIF chunks of type 0x80000007.
// Written from Apple's BSD-licensed LZFSE reference implementation
// (github.com/lzfse/lzfse), reimplemented in Go.

const (
	lzfseMagicEOS    = 0x24787662 // "bvx$"
	lzfseMagicRaw    = 0x2d787662 // "bvx-"
	lzfseMagicV1     = 0x31787662 // "bvx1"
	lzfseMagicV2     = 0x32787662 // "bvx2"
	lzfseMagicLZVN   = 0x6e787662 // "bvxn"
	lzfseLSymbols    = 20
	lzfseMSymbols    = 20
	lzfseDSymbols    = 64
	lzfseLitSymbols  = 256
	lzfseLStates     = 64
	lzfseMStates     = 64
	lzfseDStates     = 256
	lzfseLitStates   = 1024
	lzfseMaxMatches  = 10000
	lzfseMaxLiterals = 4 * lzfseMaxMatches
)

var (
	lzfseLExtra = [lzfseLSymbols]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 3, 5, 8}
	lzfseLBase  = [lzfseLSymbols]int32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 20, 28, 60}
	lzfseMExtra = [lzfseMSymbols]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 5, 8, 11}
	lzfseMBase  = [lzfseMSymbols]int32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 24, 56, 312}
	lzfseDExtra = [lzfseDSymbols]uint8{
		0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3,
		4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 6, 6, 7, 7, 7, 7,
		8, 8, 8, 8, 9, 9, 9, 9, 10, 10, 10, 10, 11, 11, 11, 11,
		12, 12, 12, 12, 13, 13, 13, 13, 14, 14, 14, 14, 15, 15, 15, 15,
	}
	lzfseDBase = [lzfseDSymbols]int32{
		0, 1, 2, 3, 4, 6, 8, 10, 12, 16,
		20, 24, 28, 36, 44, 52, 60, 76, 92, 108,
		124, 156, 188, 220, 252, 316, 380, 444, 508, 636,
		764, 892, 1020, 1276, 1532, 1788, 2044, 2556, 3068, 3580,
		4092, 5116, 6140, 7164, 8188, 10236, 12284, 14332, 16380, 20476,
		24572, 28668, 32764, 40956, 49148, 57340, 65532, 81916, 98300, 114684,
		131068, 163836, 196604, 229372,
	}
	lzfseFreqNBits = [32]int8{2, 3, 2, 5, 2, 3, 2, 8, 2, 3, 2, 5, 2, 3, 2, 14, 2, 3, 2, 5, 2, 3, 2, 8, 2, 3, 2, 5, 2, 3, 2, 14}
	lzfseFreqValue = [32]int8{0, 2, 1, 4, 0, 3, 1, -1, 0, 2, 1, 5, 0, 3, 1, -1, 0, 2, 1, 6, 0, 3, 1, -1, 0, 2, 1, 7, 0, 3, 1, -1}
)

// fseIn is a backwards-reading FSE bit stream (64-bit accumulator).
type fseIn struct {
	accum uint64
	nbits int32
	buf   []byte // whole payload region; reads move backwards
	pos   int    // current read position
}

func maskLSB64(v uint64, n int32) uint64 {
	if n <= 0 {
		return 0
	}
	if n >= 64 {
		return v
	}
	return v & (1<<uint(n) - 1)
}

func (s *fseIn) init(n int32, pos int) error {
	s.pos = pos
	if n != 0 {
		if s.pos < 8 {
			return fmt.Errorf("lzfse: bit stream starts too early")
		}
		s.pos -= 8
		s.accum = binary.LittleEndian.Uint64(s.buf[s.pos : s.pos+8])
		s.nbits = n + 64
	} else {
		if s.pos < 7 {
			return fmt.Errorf("lzfse: bit stream starts too early")
		}
		s.pos -= 7
		var tmp [8]byte
		copy(tmp[:7], s.buf[s.pos:s.pos+7])
		s.accum = binary.LittleEndian.Uint64(tmp[:]) & 0xffffffffffffff
		s.nbits = n + 56
	}
	if s.nbits < 56 || s.nbits >= 64 || s.accum>>uint(s.nbits) != 0 {
		return fmt.Errorf("lzfse: invalid bit stream start")
	}
	return nil
}

func (s *fseIn) flush() error {
	nbits := (63 - s.nbits) &^ 7
	if nbits == 0 {
		return nil
	}
	nb := int(nbits >> 3)
	if s.pos-nb < 0 {
		return fmt.Errorf("lzfse: bit stream underrun")
	}
	s.pos -= nb
	var tmp [8]byte
	copy(tmp[:], s.buf[s.pos:min(len(s.buf), s.pos+8)])
	incoming := binary.LittleEndian.Uint64(tmp[:])
	s.accum = s.accum<<uint(nbits) | maskLSB64(incoming, nbits)
	s.nbits += nbits
	return nil
}

func (s *fseIn) pull(n int32) uint64 {
	if n <= 0 {
		return 0
	}
	if n > s.nbits {
		// Hostile stream: avoid shifting by negative amounts.
		n = s.nbits
		if n < 0 {
			return 0
		}
	}
	s.nbits -= n
	res := s.accum >> uint(s.nbits)
	s.accum = maskLSB64(s.accum, s.nbits)
	return res
}

type fseLitEntry struct {
	k      int32
	symbol uint8
	delta  int16
}

type fseValEntry struct {
	totalBits uint8
	valueBits uint8
	delta     int16
	vbase     int32
}

func clz32(x int) int { return bits.LeadingZeros32(uint32(x)) }

func fseInitLitTable(nstates, nsymbols int, freq []uint16, t []fseLitEntry) error {
	sum := 0
	nclz := clz32(nstates)
	idx := 0
	for i := 0; i < nsymbols; i++ {
		f := int(freq[i])
		if f == 0 {
			continue
		}
		sum += f
		if sum > nstates {
			return fmt.Errorf("lzfse: frequency table exceeds state count")
		}
		k := clz32(f) - nclz
		j0 := ((2 * nstates) >> uint(k)) - f
		for j := 0; j < f; j++ {
			var e fseLitEntry
			e.symbol = uint8(i)
			if j < j0 {
				e.k = int32(k)
				e.delta = int16(((f + j) << uint(k)) - nstates)
			} else {
				e.k = int32(k - 1)
				e.delta = int16((j - j0) << uint(k-1))
			}
			if idx >= len(t) {
				return fmt.Errorf("lzfse: decoder table overflow")
			}
			t[idx] = e
			idx++
		}
	}
	return nil
}

func fseInitValTable(nstates, nsymbols int, freq []uint16, vbits []uint8, vbase []int32, t []fseValEntry) error {
	sum := 0
	nclz := clz32(nstates)
	idx := 0
	for i := 0; i < nsymbols; i++ {
		f := int(freq[i])
		if f == 0 {
			continue
		}
		sum += f
		if sum > nstates {
			return fmt.Errorf("lzfse: frequency table exceeds state count")
		}
		k := clz32(f) - nclz
		j0 := ((2 * nstates) >> uint(k)) - f
		for j := 0; j < f; j++ {
			e := fseValEntry{valueBits: vbits[i], vbase: vbase[i]}
			if j < j0 {
				e.totalBits = uint8(k) + e.valueBits
				e.delta = int16(((f + j) << uint(k)) - nstates)
			} else {
				e.totalBits = uint8(k-1) + e.valueBits
				e.delta = int16((j - j0) << uint(k-1))
			}
			if idx >= len(t) {
				return fmt.Errorf("lzfse: decoder table overflow")
			}
			t[idx] = e
			idx++
		}
	}
	return nil
}

type lzfseHeader struct {
	nRawBytes       uint32
	nLiterals       uint32
	nLiteralPayload uint32
	nMatches        uint32
	nLMDPayload     uint32
	literalBits     int32
	literalState    [4]uint16
	lmdBits         int32
	lState, mState  uint16
	dState          uint16
	lFreq           [lzfseLSymbols]uint16
	mFreq           [lzfseMSymbols]uint16
	dFreq           [lzfseDSymbols]uint16
	litFreq         [lzfseLitSymbols]uint16
	headerSize      int
}

func le64(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }
func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

func field(v uint64, off, n uint) uint32 {
	if n == 32 {
		return uint32(v >> off)
	}
	return uint32((v >> off) & (1<<n - 1))
}

func decodeV2Header(src []byte, h *lzfseHeader) error {
	if len(src) < 32 {
		return fmt.Errorf("lzfse: truncated bvx2 header")
	}
	v2 := le64(src[24:32])
	hs := field(v2, 0, 32)
	if hs < 32 || uint64(hs) > uint64(len(src)) {
		return fmt.Errorf("lzfse: invalid bvx2 header size %d", hs)
	}
	v0 := le64(src[8:16])
	v1 := le64(src[16:24])
	h.nRawBytes = le32(src[4:8])
	h.nLiterals = field(v0, 0, 20)
	h.nLiteralPayload = field(v0, 20, 20)
	h.literalBits = int32(field(v0, 60, 3)) - 7
	h.literalState[0] = uint16(field(v1, 0, 10))
	h.literalState[1] = uint16(field(v1, 10, 10))
	h.literalState[2] = uint16(field(v1, 20, 10))
	h.literalState[3] = uint16(field(v1, 30, 10))
	h.nMatches = field(v0, 40, 20)
	h.nLMDPayload = field(v1, 40, 20)
	h.lmdBits = int32(field(v1, 60, 3)) - 7
	h.lState = uint16(field(v2, 32, 10))
	h.mState = uint16(field(v2, 42, 10))
	h.dState = uint16(field(v2, 52, 10))
	h.headerSize = int(hs)

	var dst [lzfseLSymbols + lzfseMSymbols + lzfseDSymbols + lzfseLitSymbols]uint16
	pos := 32
	end := int(hs)
	if pos != end {
		var accum uint32
		var accumN int
		for i := range dst {
			for pos < end && accumN+8 <= 32 {
				accum |= uint32(src[pos]) << uint(accumN)
				accumN += 8
				pos++
			}
			b := accum & 31
			n := int(lzfseFreqNBits[b])
			var val int
			switch n {
			case 8:
				val = 8 + int((accum>>4)&0xf)
			case 14:
				val = 24 + int((accum>>4)&0x3ff)
			default:
				val = int(lzfseFreqValue[b])
			}
			if n > accumN || val < 0 {
				return fmt.Errorf("lzfse: bad compressed frequency table")
			}
			dst[i] = uint16(val)
			accum >>= uint(n)
			accumN -= n
		}
		if accumN >= 8 || pos != end {
			return fmt.Errorf("lzfse: bad compressed frequency table length")
		}
	}
	copy(h.lFreq[:], dst[0:])
	copy(h.mFreq[:], dst[lzfseLSymbols:])
	copy(h.dFreq[:], dst[lzfseLSymbols+lzfseMSymbols:])
	copy(h.litFreq[:], dst[lzfseLSymbols+lzfseMSymbols+lzfseDSymbols:])
	return nil
}

func decodeV1Header(src []byte, h *lzfseHeader) error {
	const size = 4 + 4 + 4 + 4 + 4 + 4 + 4 + 4 + 8 + 4 + 6 + 2*(lzfseLSymbols+lzfseMSymbols+lzfseDSymbols+lzfseLitSymbols)
	if len(src) < size {
		return fmt.Errorf("lzfse: truncated bvx1 header")
	}
	h.headerSize = size
	h.nRawBytes = le32(src[4:8])
	// layout: magic, n_raw, n_payload, n_literals, n_matches, n_literal_payload, n_lmd_payload,
	// literal_bits(4), literal_state[4](8), lmd_bits(4), l,m,d state (6)
	h.nLiterals = le32(src[12:16])
	h.nMatches = le32(src[16:20])
	h.nLiteralPayload = le32(src[20:24])
	h.nLMDPayload = le32(src[24:28])
	h.literalBits = int32(le32(src[28:32]))
	for i := 0; i < 4; i++ {
		h.literalState[i] = binary.LittleEndian.Uint16(src[32+2*i : 34+2*i])
	}
	h.lmdBits = int32(le32(src[40:44]))
	h.lState = binary.LittleEndian.Uint16(src[44:46])
	h.mState = binary.LittleEndian.Uint16(src[46:48])
	h.dState = binary.LittleEndian.Uint16(src[48:50])
	off := 50
	rd := func(dst []uint16) {
		for i := range dst {
			dst[i] = binary.LittleEndian.Uint16(src[off+2*i : off+2*i+2])
		}
		off += 2 * len(dst)
	}
	rd(h.lFreq[:])
	rd(h.mFreq[:])
	rd(h.dFreq[:])
	rd(h.litFreq[:])
	return nil
}

// decodeLZFSE decodes an LZFSE stream (bvx blocks) to at most wantLen bytes.
func decodeLZFSE(src []byte, wantLen int) ([]byte, error) {
	out := make([]byte, 0, wantLen)
	pos := 0
	for {
		if pos+4 > len(src) {
			return nil, fmt.Errorf("lzfse: truncated stream (no end block)")
		}
		magic := le32(src[pos : pos+4])
		switch magic {
		case lzfseMagicEOS:
			return out, nil
		case lzfseMagicRaw:
			if pos+8 > len(src) {
				return nil, fmt.Errorf("lzfse: truncated uncompressed block header")
			}
			n := int(le32(src[pos+4 : pos+8]))
			pos += 8
			if n > len(src)-pos {
				return nil, fmt.Errorf("lzfse: truncated uncompressed block")
			}
			if len(out)+n > wantLen {
				return nil, fmt.Errorf("lzfse: output exceeds declared size %d", wantLen)
			}
			out = append(out, src[pos:pos+n]...)
			pos += n
		case lzfseMagicLZVN:
			if pos+12 > len(src) {
				return nil, fmt.Errorf("lzfse: truncated lzvn block header")
			}
			nraw := int(le32(src[pos+4 : pos+8]))
			npay := int(le32(src[pos+8 : pos+12]))
			pos += 12
			if npay > len(src)-pos {
				return nil, fmt.Errorf("lzfse: truncated lzvn block")
			}
			if len(out)+nraw > wantLen {
				return nil, fmt.Errorf("lzfse: output exceeds declared size %d", wantLen)
			}
			dec, err := decodeLZVN(src[pos:pos+npay], nraw)
			if err != nil {
				return nil, err
			}
			out = append(out, dec...)
			pos += npay
		case lzfseMagicV1, lzfseMagicV2:
			var h lzfseHeader
			var err error
			if magic == lzfseMagicV2 {
				err = decodeV2Header(src[pos:], &h)
			} else {
				err = decodeV1Header(src[pos:], &h)
			}
			if err != nil {
				return nil, err
			}
			blk, err := decodeLZFSEBlock(src, pos, &h, wantLen-len(out))
			if err != nil {
				return nil, err
			}
			out = append(out, blk...)
			pos += h.headerSize + int(h.nLiteralPayload) + int(h.nLMDPayload)
		default:
			return nil, fmt.Errorf("lzfse: unknown block magic 0x%08x", magic)
		}
		if len(out) > wantLen {
			return nil, fmt.Errorf("lzfse: output exceeds declared size %d", wantLen)
		}
	}
}

func decodeLZFSEBlock(src []byte, pos int, h *lzfseHeader, limit int) ([]byte, error) {
	if h.nLiterals > lzfseMaxLiterals || h.nMatches > lzfseMaxMatches {
		return nil, fmt.Errorf("lzfse: block literal/match count out of range")
	}
	if h.nLiterals%4 != 0 {
		return nil, fmt.Errorf("lzfse: literal count is not a multiple of 4")
	}
	for _, s := range h.literalState {
		if s >= lzfseLitStates {
			return nil, fmt.Errorf("lzfse: literal state out of range")
		}
	}
	if h.lState >= lzfseLStates || h.mState >= lzfseMStates || h.dState >= lzfseDStates {
		return nil, fmt.Errorf("lzfse: L/M/D state out of range")
	}
	if int(h.nRawBytes) > limit {
		return nil, fmt.Errorf("lzfse: block output exceeds declared size")
	}
	payloadStart := pos + h.headerSize
	litEnd := payloadStart + int(h.nLiteralPayload)
	lmdEnd := litEnd + int(h.nLMDPayload)
	if payloadStart < pos || litEnd < payloadStart || lmdEnd < litEnd || lmdEnd > len(src) {
		return nil, fmt.Errorf("lzfse: block payload out of range")
	}

	litTable := make([]fseLitEntry, lzfseLitStates)
	if err := fseInitLitTable(lzfseLitStates, lzfseLitSymbols, h.litFreq[:], litTable); err != nil {
		return nil, err
	}
	lits := make([]byte, h.nLiterals)
	{
		in := fseIn{buf: src[:litEnd]}
		if err := in.init(h.literalBits, litEnd); err != nil {
			return nil, err
		}
		if in.pos < payloadStart {
			return nil, fmt.Errorf("lzfse: literal stream underrun")
		}
		st := h.literalState
		for i := 0; i < int(h.nLiterals); i += 4 {
			if err := in.flush(); err != nil {
				return nil, err
			}
			for k := 0; k < 4; k++ {
				if st[k] >= lzfseLitStates {
					return nil, fmt.Errorf("lzfse: literal state out of range")
				}
				e := litTable[st[k]]
				st[k] = uint16(int32(e.delta) + int32(in.pull(e.k)))
				lits[i+k] = e.symbol
			}
		}
	}

	lt := make([]fseValEntry, lzfseLStates)
	mt := make([]fseValEntry, lzfseMStates)
	dt := make([]fseValEntry, lzfseDStates)
	if err := fseInitValTable(lzfseLStates, lzfseLSymbols, h.lFreq[:], lzfseLExtra[:], lzfseLBase[:], lt); err != nil {
		return nil, err
	}
	if err := fseInitValTable(lzfseMStates, lzfseMSymbols, h.mFreq[:], lzfseMExtra[:], lzfseMBase[:], mt); err != nil {
		return nil, err
	}
	if err := fseInitValTable(lzfseDStates, lzfseDSymbols, h.dFreq[:], lzfseDExtra[:], lzfseDBase[:], dt); err != nil {
		return nil, err
	}
	in := fseIn{buf: src[:lmdEnd]}
	if err := in.init(h.lmdBits, lmdEnd); err != nil {
		return nil, err
	}
	if in.pos < litEnd {
		return nil, fmt.Errorf("lzfse: LMD stream underrun")
	}
	ls, ms, ds := h.lState, h.mState, h.dState
	out := make([]byte, 0, h.nRawBytes)
	litPos := 0
	d := int32(-1)
	decodeVal := func(state *uint16, table []fseValEntry, nstates int) (int32, error) {
		if int(*state) >= nstates {
			return 0, fmt.Errorf("lzfse: state out of range")
		}
		e := table[*state]
		v := uint32(in.pull(int32(e.totalBits)))
		*state = uint16(int32(e.delta) + int32(v>>e.valueBits))
		return e.vbase + int32(v&((1<<e.valueBits)-1)), nil
	}
	for i := uint32(0); i < h.nMatches; i++ {
		if err := in.flush(); err != nil {
			return nil, err
		}
		l, err := decodeVal(&ls, lt, lzfseLStates)
		if err != nil {
			return nil, err
		}
		m, err := decodeVal(&ms, mt, lzfseMStates)
		if err != nil {
			return nil, err
		}
		nd, err := decodeVal(&ds, dt, lzfseDStates)
		if err != nil {
			return nil, err
		}
		if nd != 0 {
			d = nd
		}
		if l < 0 || m < 0 || d <= 0 {
			return nil, fmt.Errorf("lzfse: invalid L/M/D value")
		}
		if litPos+int(l) > len(lits) {
			return nil, fmt.Errorf("lzfse: literal run exceeds literal buffer")
		}
		if len(out)+int(l)+int(m) > int(h.nRawBytes) {
			return nil, fmt.Errorf("lzfse: block output exceeds declared size")
		}
		out = append(out, lits[litPos:litPos+int(l)]...)
		litPos += int(l)
		if int(d) > len(out) {
			return nil, fmt.Errorf("lzfse: match distance beyond start of output")
		}
		for j := int32(0); j < m; j++ {
			out = append(out, out[len(out)-int(d)])
		}
	}
	// Trailing literals after the last match, if any.
	if litPos < len(lits) && len(out) == int(h.nRawBytes) && len(lits)-litPos < 4 {
		// n_literals is rounded up to a multiple of 4; up to 3 padding literals
		// may remain after the last match.
		litPos = len(lits)
	}
	if litPos < len(lits) {
		if len(out)+len(lits)-litPos > int(h.nRawBytes) {
			return nil, fmt.Errorf("lzfse: trailing literal output exceeds declared size")
		}
		out = append(out, lits[litPos:]...)
	}
	if len(out) != int(h.nRawBytes) {
		return nil, fmt.Errorf("lzfse: block produced %d bytes, expected %d", len(out), h.nRawBytes)
	}
	return out, nil
}

// decodeLZVN decodes an LZVN payload to exactly nraw bytes.
func decodeLZVN(src []byte, nraw int) ([]byte, error) {
	out := make([]byte, 0, nraw)
	pos := 0
	d := 0
	need := func(n int) bool { return pos+n <= len(src) }
	for {
		if pos >= len(src) {
			return nil, fmt.Errorf("lzvn: truncated stream")
		}
		opc := src[pos]
		var L, M, D int
		opcLen := 0
		kind := lzvnKind(opc)
		switch kind {
		case lzvnSmlD:
			opcLen = 2
			if !need(opcLen) {
				return nil, fmt.Errorf("lzvn: truncated opcode")
			}
			L = int(opc>>6) & 3
			M = int(opc>>3)&7 + 3
			D = int(opc&7)<<8 | int(src[pos+1])
		case lzvnMedD:
			opcLen = 3
			if !need(opcLen) {
				return nil, fmt.Errorf("lzvn: truncated opcode")
			}
			opc23 := int(src[pos+1]) | int(src[pos+2])<<8
			L = int(opc>>3) & 3
			M = (int(opc&7)<<2 | opc23&3) + 3
			D = opc23 >> 2
		case lzvnLrgD:
			opcLen = 3
			if !need(opcLen) {
				return nil, fmt.Errorf("lzvn: truncated opcode")
			}
			L = int(opc>>6) & 3
			M = int(opc>>3)&7 + 3
			D = int(src[pos+1]) | int(src[pos+2])<<8
		case lzvnPreD:
			opcLen = 1
			L = int(opc>>6) & 3
			M = int(opc>>3)&7 + 3
			D = d
		case lzvnSmlM:
			opcLen = 1
			M = int(opc & 15)
			D = d
		case lzvnLrgM:
			opcLen = 2
			if !need(opcLen) {
				return nil, fmt.Errorf("lzvn: truncated opcode")
			}
			M = int(src[pos+1]) + 16
			D = d
		case lzvnSmlL:
			opcLen = 1
			L = int(opc & 15)
		case lzvnLrgL:
			opcLen = 2
			if !need(opcLen) {
				return nil, fmt.Errorf("lzvn: truncated opcode")
			}
			L = int(src[pos+1]) + 16
		case lzvnNop:
			pos++
			continue
		case lzvnEOS:
			if !need(8) {
				return nil, fmt.Errorf("lzvn: truncated end marker")
			}
			if len(out) != nraw {
				return nil, fmt.Errorf("lzvn: produced %d bytes, expected %d", len(out), nraw)
			}
			return out, nil
		default:
			return nil, fmt.Errorf("lzvn: invalid opcode 0x%02x", opc)
		}
		pos += opcLen
		if kind <= lzvnPreD || kind == lzvnSmlL || kind == lzvnLrgL {
			if pos+L > len(src) {
				return nil, fmt.Errorf("lzvn: truncated literal")
			}
			if len(out)+L > nraw {
				return nil, fmt.Errorf("lzvn: output exceeds declared size %d", nraw)
			}
			out = append(out, src[pos:pos+L]...)
			pos += L
		}
		if kind <= lzvnPreD || kind == lzvnSmlM || kind == lzvnLrgM {
			if D <= 0 || D > len(out) {
				return nil, fmt.Errorf("lzvn: invalid match distance")
			}
			if len(out)+M > nraw {
				return nil, fmt.Errorf("lzvn: output exceeds declared size %d", nraw)
			}
			for i := 0; i < M; i++ {
				out = append(out, out[len(out)-D])
			}
			d = D
		}
	}
}

const (
	lzvnSmlD = iota
	lzvnMedD
	lzvnLrgD
	lzvnPreD
	lzvnSmlM
	lzvnLrgM
	lzvnSmlL
	lzvnLrgL
	lzvnNop
	lzvnEOS
	lzvnInvalid
)

func lzvnKind(opc byte) int {
	switch {
	case opc >= 160 && opc <= 191:
		return lzvnMedD
	case opc >= 241:
		return lzvnSmlM
	case opc == 240:
		return lzvnLrgM
	case opc >= 225 && opc <= 239:
		return lzvnSmlL
	case opc == 224:
		return lzvnLrgL
	case opc == 6:
		return lzvnEOS
	case opc == 14 || opc == 22:
		return lzvnNop
	}
	low := opc & 7
	hi := opc >> 3
	// sml_d / lrg_d / pre_d share the pattern where bits 3..5 vary; classify by low bits.
	switch low {
	case 7:
		if opc <= 111 || (opc >= 135 && opc <= 159) || opc == 199 || opc == 207 {
			return lzvnLrgD
		}
	case 6:
		if (opc >= 70 && opc <= 110) || (opc >= 134 && opc <= 158) || opc == 198 || opc == 206 {
			return lzvnPreD
		}
	}
	_ = hi
	// Remaining opcodes in the sml_d set.
	switch opc {
	case 0, 1, 2, 3, 4, 5, 8, 9, 10, 11, 12, 13, 16, 17, 18, 19, 20, 21, 24, 25, 26, 27, 28, 29,
		32, 33, 34, 35, 36, 37, 40, 41, 42, 43, 44, 45, 48, 49, 50, 51, 52, 53, 56, 57, 58, 59, 60, 61,
		64, 65, 66, 67, 68, 69, 72, 73, 74, 75, 76, 77, 80, 81, 82, 83, 84, 85, 88, 89, 90, 91, 92, 93,
		96, 97, 98, 99, 100, 101, 104, 105, 106, 107, 108, 109,
		128, 129, 130, 131, 132, 133, 136, 137, 138, 139, 140, 141, 144, 145, 146, 147, 148, 149,
		152, 153, 154, 155, 156, 157,
		192, 193, 194, 195, 196, 197, 200, 201, 202, 203, 204, 205:
		return lzvnSmlD
	}
	return lzvnInvalid
}
