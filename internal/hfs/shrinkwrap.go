package hfs

import (
	"encoding/binary"
	"fmt"
)

// ShrinkWrap "SIT2" decoding for NDIF chunks of type 0xF0.
//
// A chunk starts with a 16-byte header: compressed length, the uncompressed
// length twice (little-endian), and 0xFFFFFFFF. The rest is an LSB-first bit
// stream: a literal/length Huffman tree (276 symbols), a distance tree (16
// symbols), each followed by byte alignment, then the codes. This is a
// cut-down form of StuffIt method 14.

const (
	swLitLenSymbols = 276
	swDistSymbols   = 16
	swHeaderLen     = 16
	swMaxTreeDepth  = 4
)

type swBits struct {
	src    []byte
	bitpos int
}

func (b *swBits) bit() (uint32, error) {
	if b.bitpos >= len(b.src)*8 {
		return 0, fmt.Errorf("shrinkwrap: input exhausted")
	}
	v := (b.src[b.bitpos/8] >> uint(b.bitpos%8)) & 1
	b.bitpos++
	return uint32(v), nil
}

func (b *swBits) bits(n uint32) (uint32, error) {
	var v uint32
	for i := uint32(0); i < n; i++ {
		bit, err := b.bit()
		if err != nil {
			return 0, err
		}
		v |= bit << i
	}
	return v, nil
}

func (b *swBits) align() {
	if r := b.bitpos % 8; r != 0 {
		b.bitpos += 8 - r
	}
}

func (b *swBits) exhausted() bool {
	return b.bitpos >= len(b.src)*8
}

func swWalk(b *swBits, tree []uint16, symbols int) (int, error) {
	leaf := symbols * 2
	node := 0
	for i := 0; i <= 32; i++ {
		bit, err := b.bit()
		if err != nil {
			return 0, err
		}
		idx := node + int(bit)
		if idx >= len(tree) || tree[idx] == 0 {
			return 0, fmt.Errorf("shrinkwrap: invalid Huffman code")
		}
		node = int(tree[idx])
		if node >= leaf {
			return node - leaf, nil
		}
	}
	return 0, fmt.Errorf("shrinkwrap: Huffman code longer than 32 bits")
}

func swRepeatPrevious(code []byte, i, n int) (int, error) {
	if i == 0 {
		return 0, fmt.Errorf("shrinkwrap: code-length repeat with no previous length")
	}
	end := i + n
	if end > len(code) {
		end = len(code)
	}
	prev := code[i-1]
	for j := i; j < end; j++ {
		code[j] = prev
	}
	return end, nil
}

func swSortCodes(first, last int, code []byte, order []uint16) {
	for last-first > 1 {
		i, j := first, last
		for {
			i++
			for i < last && code[first] > code[i] {
				i++
			}
			j--
			for j > first && code[first] < code[j] {
				j--
			}
			if j > i {
				code[i], code[j] = code[j], code[i]
				order[i], order[j] = order[j], order[i]
			} else {
				break
			}
		}
		if first != j {
			code[first], code[j] = code[j], code[first]
			order[first], order[j] = order[j], order[first]
			ni := j + 1
			if last-ni <= j-first {
				swSortCodes(ni, last, code, order)
				last = j
			} else {
				swSortCodes(first, j, code, order)
				first = ni
			}
		} else {
			first++
		}
	}
}

func swBuildTree(code []byte) ([]uint16, error) {
	n := len(code)
	for _, c := range code {
		if c > 32 {
			return nil, fmt.Errorf("shrinkwrap: code length over 32 bits")
		}
	}
	sorted := append([]byte(nil), code...)
	order := make([]uint16, n)
	for i := range order {
		order[i] = uint16(i)
	}
	swSortCodes(0, n, sorted, order)

	bits := make([]uint64, n)
	i := n
	for k, c := range sorted {
		if c != 0 {
			i = k
			break
		}
	}
	var j uint64
	for i < n {
		if i > 0 {
			j <<= sorted[i] - sorted[i-1]
		}
		var m, l = uint64(0), j
		for k := byte(0); k < sorted[i]; k++ {
			m = (m << 1) | (l & 1)
			l >>= 1
		}
		bits[order[i]] = m
		i++
		j++
	}

	tree := make([]uint16, n*2)
	next := 2
	for sym, length := range code {
		node := 0
		m := bits[sym]
		for k := byte(0); k < length; k++ {
			node += int(m & 1)
			if node >= len(tree) {
				return nil, fmt.Errorf("shrinkwrap: over-subscribed Huffman code")
			}
			if int(k)+1 == int(length) {
				tree[node] = uint16(n*2 + sym)
			} else {
				if tree[node] == 0 {
					if next >= n*2 {
						return nil, fmt.Errorf("shrinkwrap: Huffman code needs more nodes than it has symbols")
					}
					tree[node] = uint16(next)
					next += 2
				}
				node = int(tree[node])
			}
			m >>= 1
		}
	}
	return tree, nil
}

func swReadTree(b *swBits, codesize int, depth int) ([]uint16, error) {
	zeroFlag, err := b.bits(1)
	if err != nil {
		return nil, err
	}
	width, err := b.bits(2)
	if err != nil {
		return nil, err
	}
	width += 2
	offset, err := b.bits(3)
	if err != nil {
		return nil, err
	}
	offset++
	size := 1 << width
	repeat := size - 1
	absent := -1
	if zeroFlag != 0 {
		absent = repeat - 1
	}
	code := make([]byte, codesize)
	i := 0
	nested, err := b.bits(2)
	if err != nil {
		return nil, err
	}
	if nested&1 != 0 {
		if depth >= swMaxTreeDepth {
			return nil, fmt.Errorf("shrinkwrap: code-length trees nested too deeply")
		}
		sub, err := swReadTree(b, size, depth+1)
		if err != nil {
			return nil, err
		}
		for i < codesize {
			l, err := swWalk(b, sub, size)
			if err != nil {
				return nil, err
			}
			switch {
			case l == absent:
				code[i] = 0
				i++
			case l == repeat:
				n, err := swWalk(b, sub, size)
				if err != nil {
					return nil, err
				}
				i, err = swRepeatPrevious(code, i, n+3)
				if err != nil {
					return nil, err
				}
			default:
				v := uint32(l) + offset
				if v > 255 {
					return nil, fmt.Errorf("shrinkwrap: code length out of range")
				}
				code[i] = byte(v)
				i++
			}
		}
	} else {
		for i < codesize {
			l, err := b.bits(width)
			if err != nil {
				return nil, err
			}
			li := int(l)
			switch {
			case li == absent:
				code[i] = 0
				i++
			case li == repeat:
				n, err := b.bits(width)
				if err != nil {
					return nil, err
				}
				i, err = swRepeatPrevious(code, i, int(n)+3)
				if err != nil {
					return nil, err
				}
			default:
				v := l + offset
				if v > 255 {
					return nil, fmt.Errorf("shrinkwrap: code length out of range")
				}
				code[i] = byte(v)
				i++
			}
		}
	}
	tree, err := swBuildTree(code)
	if err != nil {
		return nil, err
	}
	b.align()
	return tree, nil
}

func decodeShrinkWrapBlock(src []byte, wantLen int, lenBase *[20]uint32, lenExtra *[20]uint32, distBase *[16]uint32) ([]byte, error) {
	br := &swBits{src: src}
	litlen, err := swReadTree(br, swLitLenSymbols, 0)
	if err != nil {
		return nil, err
	}
	dist, err := swReadTree(br, swDistSymbols, 0)
	if err != nil {
		return nil, err
	}

	out := make([]byte, 0, wantLen)
	for len(out) < wantLen {
		if br.exhausted() {
			return nil, fmt.Errorf("shrinkwrap: stream ends before %d bytes", wantLen)
		}
		sym, err := swWalk(br, litlen, swLitLenSymbols)
		if err != nil {
			return nil, err
		}
		if sym < 256 {
			out = append(out, byte(sym))
			continue
		}
		li := sym - 256
		if li >= 20 {
			return nil, fmt.Errorf("shrinkwrap: length symbol %d out of range", li)
		}
		extra, err := br.bits(lenExtra[li])
		if err != nil {
			return nil, err
		}
		length := int(lenBase[li] + extra)
		di, err := swWalk(br, dist, swDistSymbols)
		if err != nil {
			return nil, err
		}
		if di >= 16 {
			return nil, fmt.Errorf("shrinkwrap: distance symbol %d out of range", di)
		}
		dextra, err := br.bits(uint32(di))
		if err != nil {
			return nil, err
		}
		distance := int(distBase[di] + dextra)
		if distance <= 0 || distance > len(out) {
			return nil, fmt.Errorf("shrinkwrap: back-reference %d before start of output", distance)
		}
		for length > 0 && len(out) < wantLen {
			out = append(out, out[len(out)-distance])
			length--
		}
	}
	return out, nil
}

// decodeShrinkWrap decodes one or more concatenated ShrinkWrap SIT2 sub-blocks
// (each with a 16-byte header: total sub-block byte length including header,
// uncompressed length twice, and 0xFFFFFFFF) into wantLen bytes.
func decodeShrinkWrap(src []byte, wantLen int) ([]byte, error) {
	if wantLen < 0 || wantLen > maxChunkDecompBytes {
		return nil, fmt.Errorf("shrinkwrap: invalid output size %d", wantLen)
	}
	if len(src) < swHeaderLen {
		return nil, fmt.Errorf("shrinkwrap: chunk shorter than its 16-byte header")
	}

	var lenBase [20]uint32
	var lenExtra [20]uint32
	var k uint32
	for i := 0; i < 20; i++ {
		if i >= 2 {
			lenExtra[i] = uint32(i-2) >> 1
		}
		lenBase[i] = k + 4
		k += 1 << lenExtra[i]
	}
	var distBase [16]uint32
	k = 1
	for i := 0; i < 16; i++ {
		distBase[i] = k
		k += 1 << uint(i)
	}

	out := make([]byte, 0, wantLen)
	pos := 0
	for pos < len(src) && len(out) < wantLen {
		if pos+swHeaderLen > len(src) {
			return nil, fmt.Errorf("shrinkwrap: truncated sub-block header at offset %d", pos)
		}
		subCompLen := int(binary.LittleEndian.Uint32(src[pos : pos+4]))
		subWant := int(binary.LittleEndian.Uint32(src[pos+4 : pos+8]))
		if subWant <= 0 || len(out)+subWant > wantLen {
			return nil, fmt.Errorf("shrinkwrap: sub-block declares %d bytes (have %d, want %d)", subWant, len(out), wantLen)
		}
		// Real ShrinkWrap sub-blocks store total length including the 16-byte header.
		// For a single-block chunk whose header omits the 16 bytes, fall back to len(src).
		end := pos + subCompLen
		if pos == 0 && subWant == wantLen && subCompLen+swHeaderLen == len(src) {
			end = len(src)
		}
		if subCompLen < swHeaderLen || end > len(src) {
			return nil, fmt.Errorf("shrinkwrap: sub-block length %d at offset %d exceeds chunk size %d", subCompLen, pos, len(src))
		}
		blk, err := decodeShrinkWrapBlock(src[pos+swHeaderLen:end], subWant, &lenBase, &lenExtra, &distBase)
		if err != nil {
			return nil, err
		}
		out = append(out, blk...)
		pos = end
	}
	if len(out) != wantLen {
		return nil, fmt.Errorf("shrinkwrap: decoded %d bytes, expected %d", len(out), wantLen)
	}
	return out, nil
}
