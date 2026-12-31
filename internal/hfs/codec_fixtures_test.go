package hfs

import (
	"encoding/binary"
	"math/bits"
)

// Synthetic test encoders for Apple RLE (NDIF 0x81 / DART fast), Apple LZH
// (NDIF 0x82 / DART best), and ShrinkWrap SIT2 (NDIF 0xF0). Used only by unit
// tests to generate self-contained fixtures without third-party sample data.

// encodeAppleRLE encodes plain (must have even length) into an Apple RLE stream
// using both 2-byte repeating runs (s < 0) and literal runs (s > 0).
func encodeAppleRLE(plain []byte) []byte {
	if len(plain)%2 != 0 {
		plain = append(append([]byte(nil), plain...), 0)
	}
	var out []byte
	i := 0
	n := len(plain)
	for i < n {
		// Check for a 2-byte repeating run of at least 3 pairs.
		if i+6 <= n && plain[i] == plain[i+2] && plain[i+1] == plain[i+3] &&
			plain[i] == plain[i+4] && plain[i+1] == plain[i+5] {
			a, b := plain[i], plain[i+1]
			pairs := 0
			for i+2 <= n && plain[i] == a && plain[i+1] == b && pairs < appleRLEMaxRun-1 {
				i += 2
				pairs++
			}
			s := int16(-pairs)
			out = append(out, byte(uint16(s)>>8), byte(uint16(s)), a, b)
			continue
		}
		// Literal run until a 3-pair repeat starts or max run length is reached.
		start := i
		pairs := 0
		for i+2 <= n && pairs < appleRLEMaxRun-1 {
			if i+6 <= n && plain[i] == plain[i+2] && plain[i+1] == plain[i+3] &&
				plain[i] == plain[i+4] && plain[i+1] == plain[i+5] {
				break
			}
			i += 2
			pairs++
		}
		s := int16(pairs)
		out = append(out, byte(uint16(s)>>8), byte(uint16(s)))
		out = append(out, plain[start:start+pairs*2]...)
	}
	return out
}

// lzhBitWriter writes MSB-first bits for Apple LZH (-lh1- variant).
type lzhBitWriter struct {
	buf   []byte
	cur   byte
	nbits int
}

func (w *lzhBitWriter) writeBit(b uint32) {
	w.cur = (w.cur << 1) | byte(b&1)
	w.nbits++
	if w.nbits == 8 {
		w.buf = append(w.buf, w.cur)
		w.cur = 0
		w.nbits = 0
	}
}

func (w *lzhBitWriter) writeBits(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		w.writeBit((v >> uint(i)) & 1)
	}
}

func (w *lzhBitWriter) flush() []byte {
	if w.nbits > 0 {
		w.cur <<= uint(8 - w.nbits)
		w.buf = append(w.buf, w.cur)
		w.cur = 0
		w.nbits = 0
	}
	return w.buf
}

func (t *lzhTree) encodeSym(w *lzhBitWriter, sym int) {
	// Find leaf with value == sym.
	var leaf *lzhNode
	for i := 0; i < lzhNodes; i++ {
		n := t.nodes[i]
		if n.left == nil && n.right == nil && n.value == sym {
			leaf = n
			break
		}
	}
	// Walk from leaf to root; decoder goes left on bit 1, right on bit 0.
	var path [64]uint32
	plen := 0
	for cur := leaf; cur.parent != nil; cur = cur.parent {
		if cur.parent.left == cur {
			path[plen] = 1
		} else {
			path[plen] = 0
		}
		plen++
	}
	for i := plen - 1; i >= 0; i-- {
		w.writeBit(path[i])
	}
	t.update(leaf)
}

// encodeAppleLZH encodes plain into an Apple LZH stream matching decodeAppleLZH.
func encodeAppleLZH(plain []byte) []byte {
	var window [lzhWindow]byte
	for i := 0; i < 256; i++ {
		for j := 0; j < 13; j++ {
			window[i*13+18+j] = byte(i)
		}
	}
	for i := 0; i < 256; i++ {
		window[256*13+18+i] = byte(i)
	}
	for i := 0; i < 256; i++ {
		window[256*13+256+18+i] = byte(255 - i)
	}

	// Build inverse static distance code table.
	var distCode [64]uint32
	var distLen [64]int
	codeval := 0
	for length := 1; length <= 8; length++ {
		for i, l := range lzhDistLengths {
			if l != length {
				continue
			}
			distCode[i] = uint32(codeval)
			distLen[i] = length
			codeval++
		}
		codeval <<= 1
	}

	var tree lzhTree
	tree.init()
	var w lzhBitWriter
	wpos := 0
	maxMatch := lzhLeaves - 0x100 + 2 // 60

	for pos := 0; pos < len(plain); {
		// Search recent window for a match of length >= 3.
		bestLen := 0
		bestOff := 0
		searchLimit := 256
		if wpos < searchLimit {
			searchLimit = wpos
		}
		rem := len(plain) - pos
		if rem > maxMatch {
			rem = maxMatch
		}
		if rem >= 3 {
			for off := 1; off <= searchLimit; off++ {
				if window[(wpos-off)&(lzhWindow-1)] != plain[pos] {
					continue
				}
				ml := 0
				for ml < rem && plain[pos-off+ml] == plain[pos+ml] {
					ml++
				}
				if ml > bestLen {
					bestLen = ml
					bestOff = off
					if bestLen == rem {
						break
					}
				}
			}
		}

		if bestLen >= 3 {
			tree.encodeSym(&w, 0x100+bestLen-3)
			d := bestOff - 1
			high := d >> 6
			low := d & 0x3F
			w.writeBits(distCode[high], distLen[high])
			w.writeBits(uint32(low), 6)
			for i := 0; i < bestLen; i++ {
				window[(wpos+i)&(lzhWindow-1)] = plain[pos+i]
			}
			wpos += bestLen
			pos += bestLen
			continue
		}

		c := plain[pos]
		tree.encodeSym(&w, int(c))
		window[wpos&(lzhWindow-1)] = c
		wpos++
		pos++
	}
	return w.flush()
}

// swBitWriter writes LSB-first bits for ShrinkWrap SIT2.
type swBitWriter struct {
	buf   []byte
	cur   byte
	nbits uint
}

func (w *swBitWriter) writeBits(v uint32, n uint) {
	for i := uint(0); i < n; i++ {
		if (v>>i)&1 != 0 {
			w.cur |= 1 << w.nbits
		}
		w.nbits++
		if w.nbits == 8 {
			w.buf = append(w.buf, w.cur)
			w.cur = 0
			w.nbits = 0
		}
	}
}

func (w *swBitWriter) align() {
	if w.nbits > 0 {
		w.buf = append(w.buf, w.cur)
		w.cur = 0
		w.nbits = 0
	}
}

// swCanonicalCodes returns the LSB-first canonical bit pattern for each symbol,
// matching swBuildTree in shrinkwrap.go.
func swCanonicalCodes(code []byte) []uint64 {
	n := len(code)
	sorted := append([]byte(nil), code...)
	order := make([]uint16, n)
	for i := range order {
		order[i] = uint16(i)
	}
	swSortCodes(0, n, sorted, order)

	out := make([]uint64, n)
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
		var m, l uint64 = 0, j
		for k := byte(0); k < sorted[i]; k++ {
			m = (m << 1) | (l & 1)
			l >>= 1
		}
		out[order[i]] = m
		i++
		j++
	}
	return out
}

// swWriteCompleteTree writes a flat code-length table for a complete canonical
// Huffman tree over numSyms symbols: shortCount symbols of length baseLen,
// followed by (numSyms - shortCount) symbols of length baseLen+1.
func swWriteCompleteTree(w *swBitWriter, numSyms int, baseLen byte, shortCount int) ([]uint64, []byte) {
	// With zeroFlag=0, width=2 (bits=0), repeat=3, l in 0..2; offset = baseLen (1..8).
	offset := uint32(baseLen)
	w.writeBits(0, 1)        // zeroFlag = 0
	w.writeBits(0, 2)        // width = 2
	w.writeBits(offset-1, 3) // offset = baseLen
	w.writeBits(0, 2)        // nested = 0 (flat)

	lengths := make([]byte, numSyms)
	for i := 0; i < shortCount; i++ {
		lengths[i] = baseLen
	}
	for i := shortCount; i < numSyms; i++ {
		lengths[i] = baseLen + 1
	}

	// Emit code lengths using literal values (0 or 1) and repeat runs (3, n).
	for i := 0; i < numSyms; {
		l := uint32(lengths[i]) - offset
		w.writeBits(l, 2)
		i++
		for i < numSyms && lengths[i] == lengths[i-1] {
			run := 0
			for i+run < numSyms && lengths[i+run] == lengths[i-1] && run < 5 {
				run++
			}
			if run >= 3 {
				w.writeBits(3, 2) // repeat
				w.writeBits(uint32(run-3), 2)
				i += run
			} else {
				break
			}
		}
	}
	w.align()
	return swCanonicalCodes(lengths), lengths
}

// encodeShrinkWrap encodes plain into a valid ShrinkWrap SIT2 chunk (header +
// litlen/dist Huffman trees + LZSS stream) matching decodeShrinkWrap.
func encodeShrinkWrap(plain []byte) []byte {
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

	var w swBitWriter
	// Complete trees: 276 litlen = 236*8-bit + 40*9-bit (236/256 + 40/512 = 1);
	// 16 dist = 16*4-bit (16/16 = 1).
	litCodes, litLens := swWriteCompleteTree(&w, swLitLenSymbols, 8, 236)
	distCodes, distLens := swWriteCompleteTree(&w, swDistSymbols, 4, 16)

	for pos := 0; pos < len(plain); {
		// Look for a back-reference of length >= 4 within the last 1024 bytes.
		bestLen := 0
		bestDist := 0
		maxDist := pos
		if maxDist > 1024 {
			maxDist = 1024
		}
		rem := len(plain) - pos
		if rem > 64 {
			rem = 64
		}
		if rem >= 4 {
			for d := 1; d <= maxDist; d++ {
				if plain[pos-d] != plain[pos] {
					continue
				}
				ml := 0
				for ml < rem && plain[pos-d+ml] == plain[pos+ml] {
					ml++
				}
				if ml > bestLen {
					bestLen = ml
					bestDist = d
					if bestLen == rem {
						break
					}
				}
			}
		}

		if bestLen >= 4 {
			// Find length symbol li.
			li := 0
			for i := 19; i >= 0; i-- {
				if uint32(bestLen) >= lenBase[i] {
					li = i
					break
				}
			}
			w.writeBits(uint32(litCodes[256+li]), uint(litLens[256+li]))
			if lenExtra[li] > 0 {
				w.writeBits(uint32(bestLen)-lenBase[li], uint(lenExtra[li]))
			}
			// Find distance symbol di.
			di := bits.Len(uint(bestDist)) - 1
			if di >= 16 {
				di = 15
			}
			for di > 0 && uint32(bestDist) < distBase[di] {
				di--
			}
			w.writeBits(uint32(distCodes[di]), uint(distLens[di]))
			if di > 0 {
				w.writeBits(uint32(bestDist)-distBase[di], uint(di))
			}
			pos += bestLen
			continue
		}

		w.writeBits(uint32(litCodes[plain[pos]]), uint(litLens[plain[pos]]))
		pos++
	}
	w.align()

	hdr := make([]byte, swHeaderLen)
	binary.LittleEndian.PutUint32(hdr[0:4], uint32(swHeaderLen+len(w.buf)))
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(len(plain)))
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(plain)))
	binary.LittleEndian.PutUint32(hdr[12:16], 0xFFFFFFFF)
	return append(hdr, w.buf...)
}
