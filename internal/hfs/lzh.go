package hfs

import "fmt"

// Apple LZH decoding for NDIF chunks of type 0x82.
//
// Apple's LZH is LHA's -lh1- method (adaptive Huffman coding over LZSS with a
// 4 KiB window), except that the window's last bytes are pre-filled with zeros
// instead of spaces. Bits are read most significant bit first.

const (
	lzhLeaves = 314
	lzhNodes  = lzhLeaves*2 - 1
	lzhWindow = 4096
)

type lzhNode struct {
	parent, left, right *lzhNode
	index, freq, value  int
}

type lzhTree struct {
	storage [lzhNodes]lzhNode
	nodes   [lzhNodes]*lzhNode
}

func (t *lzhTree) init() {
	for i := range t.nodes {
		t.nodes[i] = &t.storage[i]
	}
	for i := 0; i < lzhLeaves; i++ {
		n := t.nodes[lzhNodes-1-i]
		n.index = lzhNodes - 1 - i
		n.freq = 1
		n.value = i
		n.left, n.right = nil, nil
	}
	for i := lzhLeaves - 2; i >= 0; i-- {
		n := t.nodes[i]
		n.index = i
		n.left = t.nodes[2*i+1]
		n.right = t.nodes[2*i+2]
		n.left.parent = n
		n.right.parent = n
		n.freq = n.left.freq + n.right.freq
	}
	t.nodes[0].parent = nil
}

func isRightChild(n *lzhNode) bool {
	return n.parent != nil && n.parent.right == n
}

func setChild(parent *lzhNode, right bool, child *lzhNode) {
	if right {
		parent.right = child
	} else {
		parent.left = child
	}
}

func (t *lzhTree) rearrange(node *lzhNode) {
	p := node.index
	q := p
	for q > 0 && t.nodes[q-1].freq < node.freq {
		q--
	}
	if q >= p {
		return
	}
	other := t.nodes[q]
	nodeParent, otherParent := node.parent, other.parent
	nodeRight, otherRight := isRightChild(node), isRightChild(other)
	if node.parent != nil {
		setChild(node.parent, nodeRight, other)
	}
	if other.parent != nil {
		setChild(other.parent, otherRight, node)
	}
	node.parent, other.parent = otherParent, nodeParent
	t.nodes[p] = other
	other.index = p
	t.nodes[q] = node
	node.index = q
}

func (t *lzhTree) reconstruct() {
	var leaves [lzhLeaves]*lzhNode
	n := 0
	for i := 0; i < lzhNodes; i++ {
		nd := t.nodes[i]
		if nd.left == nil && nd.right == nil {
			nd.freq = (nd.freq + 1) / 2
			leaves[n] = nd
			n++
		}
	}
	leafIndex := lzhLeaves - 1
	branchIndex := lzhLeaves - 2
	nodeIndex := lzhNodes - 1
	pairIndex := lzhNodes - 2
	for nodeIndex >= 0 {
		for nodeIndex >= pairIndex {
			t.nodes[nodeIndex] = leaves[leafIndex]
			t.nodes[nodeIndex].index = nodeIndex
			nodeIndex--
			leafIndex--
		}
		branch := &t.storage[branchIndex]
		branchIndex--
		branch.left = t.nodes[pairIndex]
		branch.right = t.nodes[pairIndex+1]
		branch.left.parent = branch
		branch.right.parent = branch
		branch.freq = t.nodes[pairIndex].freq + t.nodes[pairIndex+1].freq
		for leafIndex >= 0 && leaves[leafIndex].freq <= branch.freq {
			t.nodes[nodeIndex] = leaves[leafIndex]
			t.nodes[nodeIndex].index = nodeIndex
			nodeIndex--
			leafIndex--
		}
		t.nodes[nodeIndex] = branch
		branch.index = nodeIndex
		nodeIndex--
		pairIndex -= 2
	}
	t.nodes[0].parent = nil
}

func (t *lzhTree) update(node *lzhNode) {
	if t.nodes[0].freq == 0x8000 {
		t.reconstruct()
	}
	for {
		node.freq++
		if node.parent == nil {
			break
		}
		t.rearrange(node)
		node = node.parent
	}
}

type lzhBits struct {
	src   []byte
	pos   int
	bits  uint32
	nbits int
	over  bool
}

func (b *lzhBits) fill() {
	for b.nbits <= 24 && b.pos < len(b.src) {
		b.bits |= uint32(b.src[b.pos]) << uint(24-b.nbits)
		b.pos++
		b.nbits += 8
	}
}

func (b *lzhBits) bit() uint32 {
	if b.nbits == 0 {
		b.fill()
	}
	if b.nbits == 0 {
		b.over = true
		return 0
	}
	v := (b.bits >> 31) & 1
	b.bits <<= 1
	b.nbits--
	return v
}

func (b *lzhBits) read(n int) uint32 {
	if n == 0 {
		return 0
	}
	if b.nbits < n {
		b.fill()
	}
	if b.nbits < n {
		b.over = true
	}
	v := b.bits >> uint(32-n)
	b.bits <<= uint(n)
	b.nbits -= n
	return v
}

func (b *lzhBits) eof() bool {
	return b.pos >= len(b.src) && b.nbits == 0
}

// Static distance code lengths for lh1 (64 symbols).
var lzhDistLengths = [64]int{
	3, 4, 4, 4, 5, 5, 5, 5, 5, 5, 5, 5, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
	6, 6, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8,
}

type lzhPrefix struct {
	// map from (length, code) to symbol
	codes map[[2]int]int
	max   int
}

func buildLZHDistCode() *lzhPrefix {
	p := &lzhPrefix{codes: map[[2]int]int{}}
	codeval := 0
	left := len(lzhDistLengths)
	for length := 1; length <= 8; length++ {
		for i, l := range lzhDistLengths {
			if l != length {
				continue
			}
			p.codes[[2]int{length, codeval}] = i
			if length > p.max {
				p.max = length
			}
			codeval++
			left--
			if left == 0 {
				return p
			}
		}
		codeval <<= 1
	}
	return p
}

func (p *lzhPrefix) decode(b *lzhBits) (int, error) {
	code := 0
	for length := 1; length <= p.max; length++ {
		code = code<<1 | int(b.bit())
		if sym, ok := p.codes[[2]int{length, code}]; ok {
			return sym, nil
		}
	}
	return 0, fmt.Errorf("lzh: invalid distance code")
}

func decodeAppleLZH(src []byte, wantLen int) ([]byte, error) {
	if wantLen < 0 || wantLen > maxChunkDecompBytes {
		return nil, fmt.Errorf("lzh: invalid output size %d", wantLen)
	}
	if len(src) == 0 && wantLen > 0 {
		return nil, fmt.Errorf("lzh: empty chunk")
	}
	var window [lzhWindow]byte
	// Pre-fill the window the way lh1 does, with zeros in the tail.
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
	// Remaining bytes stay zero (Apple variant).

	dist := buildLZHDistCode()
	var tree lzhTree
	tree.init()
	bits := &lzhBits{src: src}
	out := make([]byte, 0, wantLen)
	wpos := 0

	emit := func(c byte) {
		window[wpos&(lzhWindow-1)] = c
		wpos++
		out = append(out, c)
	}

	for len(out) < wantLen && !bits.eof() {
		node := tree.nodes[0]
		for node.left != nil || node.right != nil {
			if bits.bit() == 1 {
				node = node.left
			} else {
				node = node.right
			}
			if node == nil {
				return nil, fmt.Errorf("lzh: broken Huffman tree")
			}
		}
		tree.update(node)
		if node.value < 0x100 {
			emit(byte(node.value))
			continue
		}
		length := node.value - 0x100 + 3
		high, err := dist.decode(bits)
		if err != nil {
			return nil, err
		}
		low := int(bits.read(6))
		offset := (high << 6) + low + 1
		base := wpos & (lzhWindow - 1)
		for i := 0; i < length && len(out) < wantLen; i++ {
			c := window[(base+i-offset)&(lzhWindow-1)]
			window[(base+i)&(lzhWindow-1)] = c
			out = append(out, c)
		}
		wpos += length
	}
	// A chunk's declared size is a whole number of sectors, but the encoded
	// data may stop short of that; the caller pads the rest with zeros.
	if len(out) > wantLen {
		return nil, fmt.Errorf("lzh: decoded %d bytes, expected at most %d", len(out), wantLen)
	}
	return out, nil
}
