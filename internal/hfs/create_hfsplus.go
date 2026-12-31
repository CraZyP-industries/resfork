package hfs

import (
	"encoding/binary"
	"fmt"
	"sort"
	"unicode"
	"unicode/utf16"
)

const (
	// Filesystem option values for CreateOptions.Filesystem.
	CreateFSHFS     = "hfs"
	CreateFSHFSPlus = "hfs+"

	hfspNodeSize         = 4096
	hfspCatMaxKeyLen     = 516 // parentID(4) + nameLen(2) + 255*2
	hfspExtMaxKeyLen     = 10  // forkType(1) + pad(1) + fileID(4) + startBlock(4)
	hfspDefaultBlockSize = 4096

	btAttrVariableIndexKeys = 0x0004
	hfspKeyCompareCaseFold  = 0xCF
	hfspVolAttrUnmounted    = 0x00000100
	hfspFileThreadExists    = 0x0002
)

func normalizeCreateFS(fs string) (string, error) {
	switch fs {
	case "", "hfs", "classic", "standard":
		return CreateFSHFS, nil
	case "hfs+", "hfsplus", "extended":
		return CreateFSHFSPlus, nil
	default:
		return "", fmt.Errorf("unknown filesystem %q (want hfs or hfs+)", fs)
	}
}

func sanitizeHFSPlusName(name string) []uint16 {
	var runes []rune
	for _, r := range name {
		if r == 0 {
			continue
		}
		if r == ':' || r == '/' {
			r = '-'
		}
		runes = append(runes, r)
	}
	u := utf16.Encode(runes)
	if len(u) > 255 {
		u = u[:255]
	}
	return u
}

func foldUTF16(u []uint16) []uint16 {
	out := make([]uint16, len(u))
	for i, c := range u {
		if c >= 'A' && c <= 'Z' {
			out[i] = c + ('a' - 'A')
		} else if c < 0xD800 || c > 0xDFFF {
			lr := unicode.ToLower(rune(c))
			if lr <= 0xFFFF {
				out[i] = uint16(lr)
			} else {
				out[i] = c
			}
		} else {
			out[i] = c
		}
	}
	return out
}

func foldedUTF16Key(u []uint16) string {
	f := foldUTF16(u)
	b := make([]byte, len(f)*2)
	for i, c := range f {
		binary.BigEndian.PutUint16(b[i*2:i*2+2], c)
	}
	return string(b)
}

func uniqueHFSPlusName(raw string, used map[string]bool) []uint16 {
	base := sanitizeHFSPlusName(raw)
	if len(base) == 0 {
		base = utf16.Encode([]rune("_"))
	}
	if !used[foldedUTF16Key(base)] {
		used[foldedUTF16Key(base)] = true
		return base
	}
	for n := 2; n < 10000; n++ {
		suf := utf16.Encode([]rune(fmt.Sprintf("_%d", n)))
		keep := 255 - len(suf)
		if keep > len(base) {
			keep = len(base)
		}
		cand := make([]uint16, 0, keep+len(suf))
		cand = append(cand, base[:keep]...)
		cand = append(cand, suf...)
		k := foldedUTF16Key(cand)
		if !used[k] {
			used[k] = true
			return cand
		}
	}
	return base
}

func encodeUTF16BEUnits(u []uint16) []byte {
	b := make([]byte, len(u)*2)
	for i, c := range u {
		binary.BigEndian.PutUint16(b[i*2:i*2+2], c)
	}
	return b
}

func compareHFSPlusCatalogKeys(a, b []byte) int {
	// Key format: keyLen(2) parentID(4) nameLen(2) utf16be...
	pa := be32(a[2:6])
	pb := be32(b[2:6])
	if pa < pb {
		return -1
	}
	if pa > pb {
		return 1
	}
	na := int(be16(a[6:8]))
	nb := int(be16(b[6:8]))
	minN := na
	if nb < minN {
		minN = nb
	}
	for i := 0; i < minN; i++ {
		ca := be16(a[8+i*2 : 10+i*2])
		cb := be16(b[8+i*2 : 10+i*2])
		fa := foldSingleUTF16(ca)
		fb := foldSingleUTF16(cb)
		if fa < fb {
			return -1
		}
		if fa > fb {
			return 1
		}
	}
	if na < nb {
		return -1
	}
	if na > nb {
		return 1
	}
	return 0
}

func foldSingleUTF16(c uint16) uint16 {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	if c < 0xD800 || c > 0xDFFF {
		lr := unicode.ToLower(rune(c))
		if lr <= 0xFFFF {
			return uint16(lr)
		}
	}
	return c
}

func makeHFSPlusCatalogKey(parent uint32, name []uint16) []byte {
	keyLen := 6 + len(name)*2
	k := make([]byte, 2+keyLen)
	put16(k[0:2], uint16(keyLen))
	put32(k[2:6], parent)
	put16(k[6:8], uint16(len(name)))
	copy(k[8:], encodeUTF16BEUnits(name))
	return k
}

func makeHFSPlusFolderRecord(it *srcItem) []byte {
	b := make([]byte, 88)
	put16(b[0:2], hfspRecFolder)
	put16(b[2:4], 0)
	put32(b[4:8], uint32(it.valence))
	put32(b[8:12], it.cnid)
	put32(b[12:16], it.created)
	put32(b[16:20], it.modified)
	put32(b[20:24], it.modified) // attributeModDate
	put32(b[24:28], it.modified) // accessDate
	put32(b[28:32], it.backup)
	// permissions (32..48) zeroed
	copy(b[48:64], it.finderInfo[0:16])  // FolderInfo
	copy(b[64:80], it.finderInfo[16:32]) // ExtendedFolderInfo
	put32(b[80:84], 0)                   // textEncoding = MacRoman
	return b
}

func writeHFSPlusForkData(dst []byte, logical int64, clumpSize uint32, totalBlocks uint32, startBlock uint32) {
	binary.BigEndian.PutUint64(dst[0:8], uint64(logical))
	put32(dst[8:12], clumpSize)
	put32(dst[12:16], totalBlocks)
	if totalBlocks > 0 {
		put32(dst[16:20], startBlock)
		put32(dst[20:24], totalBlocks)
	}
}

func makeHFSPlusFileRecord(it *srcItem, blockSize uint32) []byte {
	b := make([]byte, 248)
	put16(b[0:2], hfspRecFile)
	put16(b[2:4], hfspFileThreadExists)
	put32(b[8:12], it.cnid)
	put32(b[12:16], it.created)
	put32(b[16:20], it.modified)
	put32(b[20:24], it.modified)
	put32(b[24:28], it.modified)
	put32(b[28:32], it.backup)
	// permissions (32..48) zeroed
	copy(b[48:64], it.finderInfo[0:16])  // FileInfo
	copy(b[64:80], it.finderInfo[16:32]) // ExtendedFileInfo
	put32(b[80:84], 0)                   // textEncoding = MacRoman
	writeHFSPlusForkData(b[88:168], int64(len(it.data)), 0, it.dataBlocks, it.dataStart)
	writeHFSPlusForkData(b[168:248], int64(len(it.rsrc)), 0, it.rsrcBlocks, it.rsrcStart)
	return b
}

func makeHFSPlusThreadRecord(it *srcItem) []byte {
	b := make([]byte, 10+len(it.uniName)*2)
	if it.isDir {
		put16(b[0:2], hfspRecFolderThread)
	} else {
		put16(b[0:2], hfspRecFileThread)
	}
	put32(b[4:8], it.parentCNID)
	put16(b[8:10], uint16(len(it.uniName)))
	copy(b[10:], encodeUTF16BEUnits(it.uniName))
	return b
}

func buildHFSPlusCatalogBTree(items []*srcItem, blockSize uint32) ([]byte, error) {
	recs := make([]btEntry, 0, len(items)*2)
	for _, it := range items {
		if it.isDir {
			recs = append(recs, btEntry{
				key:  makeHFSPlusCatalogKey(it.parentCNID, it.uniName),
				data: makeHFSPlusFolderRecord(it),
			})
			recs = append(recs, btEntry{
				key:  makeHFSPlusCatalogKey(it.cnid, nil),
				data: makeHFSPlusThreadRecord(it),
			})
		} else {
			recs = append(recs, btEntry{
				key:  makeHFSPlusCatalogKey(it.parentCNID, it.uniName),
				data: makeHFSPlusFileRecord(it, blockSize),
			})
			recs = append(recs, btEntry{
				key:  makeHFSPlusCatalogKey(it.cnid, nil),
				data: makeHFSPlusThreadRecord(it),
			})
		}
	}
	sort.Slice(recs, func(i, j int) bool {
		return compareHFSPlusCatalogKeys(recs[i].key, recs[j].key) < 0
	})
	return packHFSPlusBTree(recs, hfspNodeSize, hfspCatMaxKeyLen, btAttrBigKeys|btAttrVariableIndexKeys, hfspKeyCompareCaseFold)
}

func buildHFSPlusExtentsBTree() ([]byte, error) {
	return packHFSPlusBTree(nil, hfspNodeSize, hfspExtMaxKeyLen, btAttrBigKeys, 0)
}

func encodeHFSPlusNode(nodeSize int, nodeType, height byte, fLink, bLink uint32, rawRecs [][]byte) []byte {
	node := make([]byte, nodeSize)
	put32(node[0:4], fLink)
	put32(node[4:8], bLink)
	node[8] = nodeType
	node[9] = height
	put16(node[10:12], uint16(len(rawRecs)))
	off := 14
	for i, r := range rawRecs {
		put16(node[nodeSize-2*(i+1):nodeSize-2*i], uint16(off))
		copy(node[off:], r)
		off += len(r)
	}
	put16(node[nodeSize-2*(len(rawRecs)+1):nodeSize-2*len(rawRecs)], uint16(off))
	return node
}

func encodeHFSPlusLeafRecord(key, data []byte) []byte {
	// Key already starts with 2-byte big-endian keyLength; length is always even for HFS+.
	out := make([]byte, len(key)+len(data))
	copy(out, key)
	copy(out[len(key):], data)
	return out
}

func encodeHFSPlusIndexRecord(firstKey []byte, childNode uint32) []byte {
	// Variable-length index key (kBTVariableIndexKeysMask): key bytes + 4-byte child node ID.
	out := make([]byte, len(firstKey)+4)
	copy(out, firstKey)
	put32(out[len(firstKey):], childNode)
	return out
}

func packHFSPlusBTree(recs []btEntry, nodeSize int, maxKeyLen uint16, attrs uint32, keyCompareType byte) ([]byte, error) {
	mapSize := nodeSize - 14 - 106 - 128 - 8
	if len(recs) == 0 {
		hdr := make([]byte, 106)
		put16(hdr[18:20], uint16(nodeSize))
		put16(hdr[20:22], maxKeyLen)
		put32(hdr[22:26], 1) // totalNodes
		put32(hdr[32:36], uint32(nodeSize*4))
		hdr[36] = 0 // kHFSBTreeType
		hdr[37] = keyCompareType
		put32(hdr[38:42], attrs)
		user := make([]byte, 128)
		mp := make([]byte, mapSize)
		mp[0] = 0x80
		return encodeHFSPlusNode(nodeSize, nodeHeader, 0, 0, 0, [][]byte{hdr, user, mp}), nil
	}

	type builtNode struct {
		nodeType byte
		height   byte
		firstKey []byte
		rawRecs  [][]byte
		id       uint32
		fLink    uint32
		bLink    uint32
	}

	// Pack leaf nodes.
	var leaves []*builtNode
	var cur [][]byte
	var curFirst []byte
	curUsed := 14 + 2
	for _, r := range recs {
		raw := encodeHFSPlusLeafRecord(r.key, r.data)
		if curUsed+len(raw)+2 > nodeSize && len(cur) > 0 {
			leaves = append(leaves, &builtNode{
				nodeType: nodeLeaf,
				height:   1,
				firstKey: curFirst,
				rawRecs:  cur,
			})
			cur = nil
			curFirst = nil
			curUsed = 14 + 2
		}
		if len(cur) == 0 {
			curFirst = r.key
		}
		cur = append(cur, raw)
		curUsed += len(raw) + 2
	}
	if len(cur) > 0 {
		leaves = append(leaves, &builtNode{
			nodeType: nodeLeaf,
			height:   1,
			firstKey: curFirst,
			rawRecs:  cur,
		})
	}

	levels := [][]*builtNode{leaves}
	nextID := uint32(1)
	for _, n := range leaves {
		n.id = nextID
		nextID++
	}
	for i, n := range leaves {
		if i > 0 {
			n.bLink = leaves[i-1].id
		}
		if i+1 < len(leaves) {
			n.fLink = leaves[i+1].id
		}
	}

	height := byte(2)
	for len(levels[len(levels)-1]) > 1 {
		children := levels[len(levels)-1]
		var parents []*builtNode
		var pRecs [][]byte
		var pFirst []byte
		pUsed := 14 + 2
		for _, ch := range children {
			raw := encodeHFSPlusIndexRecord(ch.firstKey, ch.id)
			if pUsed+len(raw)+2 > nodeSize && len(pRecs) > 0 {
				parents = append(parents, &builtNode{
					nodeType: nodeIndex,
					height:   height,
					firstKey: pFirst,
					rawRecs:  pRecs,
				})
				pRecs = nil
				pFirst = nil
				pUsed = 14 + 2
			}
			if len(pRecs) == 0 {
				pFirst = ch.firstKey
			}
			pRecs = append(pRecs, raw)
			pUsed += len(raw) + 2
		}
		if len(pRecs) > 0 {
			parents = append(parents, &builtNode{
				nodeType: nodeIndex,
				height:   height,
				firstKey: pFirst,
				rawRecs:  pRecs,
			})
		}
		for _, p := range parents {
			p.id = nextID
			nextID++
		}
		for i, p := range parents {
			if i > 0 {
				p.bLink = parents[i-1].id
			}
			if i+1 < len(parents) {
				p.fLink = parents[i+1].id
			}
		}
		levels = append(levels, parents)
		height++
	}

	totalNodes := nextID
	if int(totalNodes) > mapSize*8 {
		return nil, fmt.Errorf("HFS+ B-tree has %d nodes, exceeding single header map node capacity (%d)", totalNodes, mapSize*8)
	}
	root := levels[len(levels)-1][0]

	hdr := make([]byte, 106)
	put16(hdr[0:2], uint16(len(levels)))
	put32(hdr[2:6], root.id)
	put32(hdr[6:10], uint32(len(recs)))
	put32(hdr[10:14], leaves[0].id)
	put32(hdr[14:18], leaves[len(leaves)-1].id)
	put16(hdr[18:20], uint16(nodeSize))
	put16(hdr[20:22], maxKeyLen)
	put32(hdr[22:26], totalNodes)
	put32(hdr[26:30], 0) // freeNodes
	put32(hdr[32:36], uint32(nodeSize*4))
	hdr[36] = 0
	hdr[37] = keyCompareType
	put32(hdr[38:42], attrs)

	user := make([]byte, 128)
	mp := make([]byte, mapSize)
	for i := uint32(0); i < totalNodes; i++ {
		mp[i/8] |= 1 << (7 - (i % 8))
	}

	out := make([]byte, int(totalNodes)*nodeSize)
	copy(out[0:nodeSize], encodeHFSPlusNode(nodeSize, nodeHeader, 0, 0, 0, [][]byte{hdr, user, mp}))
	for _, lvl := range levels {
		for _, n := range lvl {
			off := int(n.id) * nodeSize
			copy(out[off:off+nodeSize], encodeHFSPlusNode(nodeSize, n.nodeType, n.height, n.fLink, n.bLink, n.rawRecs))
		}
	}
	return out, nil
}

// buildHFSPlus lays out a Mac OS Extended (HFS+) volume:
// Block 0 (boot blocks + primary volume header), Allocation File, Extents Overflow B-tree,
// Catalog B-tree, file forks, and last block (alternate volume header + reserved sector).
func buildHFSPlus(
	items []*srcItem,
	volNameDisplay string,
	nextCNID uint32,
	totalFiles, totalDirs int,
	reqSize int64,
	nowMac uint32,
	blessedCNID uint32,
	blessedTBXI uint32,
) ([]byte, CreateResult, error) {
	// Choose allocation block size: 4096 bytes standard, or 512 bytes if explicit size
	// is not a multiple of 4096.
	var blockSize uint32 = hfspDefaultBlockSize
	if reqSize > 0 && reqSize%int64(blockSize) != 0 {
		blockSize = sectorSize
	}

	// First pass: measure exact Catalog and Extents B-tree sizes (independent of extent start blocks).
	catDraft, err := buildHFSPlusCatalogBTree(items, blockSize)
	if err != nil {
		return nil, CreateResult{}, err
	}
	extTree, err := buildHFSPlusExtentsBTree()
	if err != nil {
		return nil, CreateResult{}, err
	}
	catBlocks := uint32((int64(len(catDraft)) + int64(blockSize) - 1) / int64(blockSize))
	extBlocks := uint32((int64(len(extTree)) + int64(blockSize) - 1) / int64(blockSize))

	var fileBlocks uint32
	for _, it := range items {
		if it.isDir {
			continue
		}
		if len(it.data) > 0 {
			fileBlocks += uint32((int64(len(it.data)) + int64(blockSize) - 1) / int64(blockSize))
		}
		if len(it.rsrc) > 0 {
			fileBlocks += uint32((int64(len(it.rsrc)) + int64(blockSize) - 1) / int64(blockSize))
		}
	}

	// Header blocks: block 0 (primary volume header + boot blocks) and last block (alt volume header).
	// When blockSize == 512, primary header is in block 2 (blocks 0..2 reserved) and alt header is in last 2 blocks.
	var headReserve uint32 = 1
	var tailReserve uint32 = 1
	if blockSize < 2048 {
		headReserve = uint32((2048 + blockSize - 1) / blockSize)
		tailReserve = uint32((1024 + blockSize - 1) / blockSize)
	}

	var totalBlocks uint32
	var allocFileBlocks uint32
	if reqSize == 0 {
		// Auto-size with comfortable headroom (at least 512 KiB).
		baseUsed := headReserve + tailReserve + 1 + extBlocks + catBlocks + fileBlocks
		headroom := baseUsed / 8
		minHead := uint32(64 * 1024 / blockSize)
		if headroom < minHead {
			headroom = minHead
		}
		want := baseUsed + headroom
		minTotal := uint32(512 * 1024 / blockSize)
		if want < minTotal {
			want = minTotal
		}
		// Converge allocation bitmap file size.
		for i := 0; i < 4; i++ {
			bmBytes := (int64(want) + 7) / 8
			allocFileBlocks = uint32((bmBytes + int64(blockSize) - 1) / int64(blockSize))
			need := headReserve + tailReserve + allocFileBlocks + extBlocks + catBlocks + fileBlocks + headroom
			if need <= want {
				break
			}
			want = need
		}
		totalBlocks = want
	} else {
		totalBlocks = uint32(reqSize / int64(blockSize))
		bmBytes := (int64(totalBlocks) + 7) / 8
		allocFileBlocks = uint32((bmBytes + int64(blockSize) - 1) / int64(blockSize))
		need := headReserve + tailReserve + allocFileBlocks + extBlocks + catBlocks + fileBlocks
		if need > totalBlocks {
			return nil, CreateResult{}, fmt.Errorf("contents require %d bytes, which does not fit in requested %d-byte HFS+ image",
				int64(need)*int64(blockSize), reqSize)
		}
	}

	imgSize := int64(totalBlocks) * int64(blockSize)
	img := make([]byte, imgSize)

	// Allocate blocks contiguously starting at headReserve.
	nextBlk := headReserve
	allocStart := nextBlk
	nextBlk += allocFileBlocks

	extStart := nextBlk
	nextBlk += extBlocks

	catStart := nextBlk
	nextBlk += catBlocks

	for _, it := range items {
		if it.isDir {
			continue
		}
		if len(it.data) > 0 {
			blks := uint32((int64(len(it.data)) + int64(blockSize) - 1) / int64(blockSize))
			it.dataStart = nextBlk
			it.dataBlocks = blks
			copy(img[int64(nextBlk)*int64(blockSize):], it.data)
			nextBlk += blks
		}
		if len(it.rsrc) > 0 {
			blks := uint32((int64(len(it.rsrc)) + int64(blockSize) - 1) / int64(blockSize))
			it.rsrcStart = nextBlk
			it.rsrcBlocks = blks
			copy(img[int64(nextBlk)*int64(blockSize):], it.rsrc)
			nextBlk += blks
		}
	}
	if nextBlk > totalBlocks-tailReserve {
		return nil, CreateResult{}, fmt.Errorf("internal error: HFS+ allocation overflow (%d > %d)", nextBlk, totalBlocks-tailReserve)
	}

	// Rebuild Catalog B-tree with final fork extents.
	catTree, err := buildHFSPlusCatalogBTree(items, blockSize)
	if err != nil {
		return nil, CreateResult{}, err
	}
	if len(catTree) != len(catDraft) {
		return nil, CreateResult{}, fmt.Errorf("internal error: HFS+ catalog size changed (%d -> %d)", len(catDraft), len(catTree))
	}

	// Write Extents Overflow and Catalog B-trees.
	copy(img[int64(extStart)*int64(blockSize):], extTree)
	copy(img[int64(catStart)*int64(blockSize):], catTree)

	// Build Allocation File bitmap (CNID 6).
	allocBytes := int64(allocFileBlocks) * int64(blockSize)
	bm := img[int64(allocStart)*int64(blockSize) : int64(allocStart)*int64(blockSize)+allocBytes]
	setBit := func(b uint32) {
		bm[b/8] |= 1 << (7 - (b % 8))
	}
	for b := uint32(0); b < nextBlk; b++ {
		setBit(b)
	}
	for b := totalBlocks - tailReserve; b < totalBlocks; b++ {
		setBit(b)
	}
	usedBlocks := nextBlk + tailReserve
	freeBlocks := totalBlocks - usedBlocks

	// Build 512-byte HFSPlusVolumeHeader.
	hdr := make([]byte, sectorSize)
	put16(hdr[0:2], sigHFSP)
	put16(hdr[2:4], 4) // version 4
	put32(hdr[4:8], hfspVolAttrUnmounted)
	copy(hdr[8:12], "8.10")
	put32(hdr[12:16], 0) // journalInfoBlock
	put32(hdr[16:20], nowMac)
	put32(hdr[20:24], nowMac)
	put32(hdr[24:28], 0)      // backupDate
	put32(hdr[28:32], nowMac) // checkedDate
	put32(hdr[32:36], uint32(totalFiles))
	put32(hdr[36:40], uint32(totalDirs))
	put32(hdr[40:44], blockSize)
	put32(hdr[44:48], totalBlocks)
	put32(hdr[48:52], freeBlocks)
	put32(hdr[52:56], nextBlk)       // nextAllocation
	put32(hdr[56:60], blockSize*4)   // rsrcClumpSize
	put32(hdr[60:64], blockSize*4)   // dataClumpSize
	put32(hdr[64:68], nextCNID)      // nextCatalogID
	put32(hdr[68:72], 1)             // writeCount
	binary.BigEndian.PutUint64(hdr[72:80], 1) // encodingsBitmap: MacRoman

	// finderInfo[0..7] at bytes 80..112 (Apple TN1150)
	if blessedCNID != 0 {
		put32(hdr[80:84], blessedCNID) // finderInfo[0]: blessed System Folder CNID (Open Firmware / Classic)
		if blessedTBXI != 0 {
			put32(hdr[84:88], blessedTBXI) // finderInfo[1]: 'tbxi' bootfile (Mac OS ROM) CNID
		}
		put32(hdr[92:96], blessedCNID) // finderInfo[3]: Mac OS 8/9 System Folder CNID
	}
	put32(hdr[104:108], nowMac)     // unique volume ID high
	put32(hdr[108:112], 0x52464850) // unique volume ID low ("RFHP")

	// Special files: allocationFile (112..192), extentsFile (192..272), catalogFile (272..352).
	writeHFSPlusForkData(hdr[112:192], allocBytes, blockSize*4, allocFileBlocks, allocStart)
	writeHFSPlusForkData(hdr[192:272], int64(len(extTree)), hfspNodeSize*4, extBlocks, extStart)
	writeHFSPlusForkData(hdr[272:352], int64(len(catTree)), hfspNodeSize*4, catBlocks, catStart)

	// Primary Volume Header at offset 1024; Alternate Volume Header at imgSize - 1024.
	copy(img[mdbOffset:mdbOffset+sectorSize], hdr)
	copy(img[imgSize-1024:imgSize-512], hdr)

	return img, CreateResult{
		VolumeName:          volNameDisplay,
		Filesystem:          FilesystemHFSPlus,
		ImageSize:           imgSize,
		AllocationBlockSize: blockSize,
		AllocationBlocks:    totalBlocks,
		FreeBlocks:          freeBlocks,
		Files:               totalFiles,
		Folders:             totalDirs,
		BlessedCNID:         blessedCNID,
	}, nil
}
