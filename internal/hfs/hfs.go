package hfs

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Container kinds reported by Volume.Info.
const (
	ContainerRaw      = "raw"
	ContainerDiskCopy = "diskcopy42"
	ContainerAPM      = "apm"
)

const (
	sectorSize = 512
	mdbOffset  = 1024

	sigHFS   = 0x4244 // "BD"
	sigMFS   = 0xD2D7
	sigHFSX  = 0x4858 // "HX"
	sigHFSP  = 0x482B // "H+"
	sigDD    = 0x4552 // "ER"
	sigPM    = 0x504D // "PM"
	sigOldPM = 0x5453 // "TS"

	cdrDir    = 1
	cdrFile   = 2
	cdrThread = 3
	cdrFThrd  = 4

	forkData = 0x00
	forkRsrc = 0xFF

	rootCNID = 2

	nodeIndex  = 0x00
	nodeHeader = 0x01
	nodeMap    = 0x02
	nodeLeaf   = 0xFF

	maxForkBytes = 2 << 30
)

// ErrHFSPlus is returned when the image holds an HFS+ (or HFSX) volume.
var ErrHFSPlus = errors.New("HFS+ volume detected; only Classic HFS (Mac OS Standard) is supported")

// ErrNotHFS is returned when no HFS volume can be found in the image.
var ErrNotHFS = errors.New("not an HFS disk image")

// hfsEpoch is 1904-01-01 00:00:00 UTC. HFS dates are local time on the Mac
// that wrote them; ResFork reports them as if they were UTC.
var hfsEpoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)

func hfsTime(sec uint32) time.Time {
	if sec == 0 {
		return time.Time{}
	}
	return hfsEpoch.Add(time.Duration(sec) * time.Second)
}

type extent struct {
	start uint16
	count uint16
}

// Volume is an opened Classic HFS volume.
type Volume struct {
	r      io.ReaderAt
	size   int64
	closer io.Closer

	container string
	partStart int64 // byte offset of the HFS volume within the image
	partSize  int64

	name       string
	created    time.Time
	modified   time.Time
	attributes uint16
	allocSize  uint32
	allocStart uint32 // 512-byte blocks from volume start
	numAlloc   uint16
	freeAlloc  uint16
	fileCount  uint32
	dirCount   uint32

	// Counts recorded in the Master Directory Block. Some image builders
	// leave these at zero, so the reported counts come from the catalog.
	mdbFileCount uint32 // drFilCnt
	mdbDirCount  uint32 // drDirCnt (folders, excluding the root folder)
	mdbRootFiles uint16 // drNmFls (files in the root folder)
	mdbRootDirs  uint16 // drNmRtDirs (folders in the root folder)

	extSize    uint32
	extExtents [3]extent
	catSize    uint32
	catExtents [3]extent

	extents *btree
	catalog *btree

	entries []Entry
	byCNID  map[uint32]int
}

// Info describes the volume.
type Info struct {
	Container           string    `json:"container"`
	VolumeName          string    `json:"volume_name"`
	Created             time.Time `json:"created"`
	Modified            time.Time `json:"modified"`
	AllocationBlockSize uint32    `json:"allocation_block_size"`
	AllocationBlocks    uint16    `json:"allocation_blocks"`
	FreeBlocks          uint16    `json:"free_blocks"`
	FileCount           uint32    `json:"file_count"`
	FolderCount         uint32    `json:"folder_count"`
	PartitionOffset     int64     `json:"partition_offset"`
}

// Entry is one folder or file in the catalog.
type Entry struct {
	Path       string    `json:"path"`
	Name       string    `json:"name"`
	IsDir      bool      `json:"is_dir"`
	CNID       uint32    `json:"cnid"`
	ParentCNID uint32    `json:"parent_cnid"`
	Type       string    `json:"type,omitempty"`
	Creator    string    `json:"creator,omitempty"`
	Flags      uint16    `json:"-"`
	FinderInfo [32]byte  `json:"-"`
	DataSize   int64     `json:"data_fork_size"`
	RsrcSize   int64     `json:"resource_fork_size"`
	Created    time.Time `json:"created"`
	Modified   time.Time `json:"modified"`
	Backup     time.Time `json:"-"`

	dataExt  [3]extent
	rsrcExt  [3]extent
	comps    []string // raw path components (names may contain '/')
	dataPhys int64
	rsrcPhys int64
}

// Open opens an HFS disk image file.
func Open(path string) (*Volume, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	v, err := OpenReader(f, st.Size())
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	v.closer = f
	return v, nil
}

// Close releases the image file, if Open opened one.
func (v *Volume) Close() error {
	if v.closer != nil {
		err := v.closer.Close()
		v.closer = nil
		return err
	}
	return nil
}

func (v *Volume) readAt(off int64, n int) ([]byte, error) {
	if off < 0 || n < 0 || off+int64(n) > v.size || off+int64(n) < off {
		return nil, fmt.Errorf("read of %d bytes at offset %d is outside the image (%d bytes)", n, off, v.size)
	}
	buf := make([]byte, n)
	m, err := v.r.ReadAt(buf, off)
	if err != nil && !(err == io.EOF && m == n) {
		return nil, err
	}
	if m != n {
		return nil, io.ErrUnexpectedEOF
	}
	return buf, nil
}

// OpenReader opens an HFS disk image from a random-access reader.
func OpenReader(r io.ReaderAt, size int64) (*Volume, error) {
	v := &Volume{r: r, size: size}
	if size < mdbOffset+sectorSize {
		return nil, fmt.Errorf("%w: image is too small (%d bytes)", ErrNotHFS, size)
	}
	start, length, container, err := v.locate()
	if err != nil {
		return nil, err
	}
	v.partStart, v.partSize, v.container = start, length, container
	if err := v.readMDB(); err != nil {
		return nil, err
	}
	if err := v.loadTrees(); err != nil {
		return nil, err
	}
	if err := v.loadCatalog(); err != nil {
		return nil, err
	}
	return v, nil
}

func be16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

// locate finds the HFS volume inside the container.
func (v *Volume) locate() (start, length int64, container string, err error) {
	container = ContainerRaw
	base := int64(0)

	// Disk Copy 4.2: 84-byte header, magic 0x0100 at offset 82.
	if v.size >= 84+mdbOffset+sectorSize {
		h, rerr := v.readAt(0, 84)
		if rerr != nil {
			return 0, 0, "", rerr
		}
		if be16(h[82:84]) == 0x0100 && h[0] <= 63 {
			dataSize := int64(be32(h[64:68]))
			tagSize := int64(be32(h[68:72]))
			if dataSize >= mdbOffset+sectorSize && dataSize%sectorSize == 0 && 84+dataSize <= v.size && 84+dataSize+tagSize <= v.size+sectorSize {
				base = 84
				container = ContainerDiskCopy
				v.size = 84 + dataSize // ignore trailing tags
			}
		}
	}

	// Apple Partition Map: block 0 is the Driver Descriptor Map "ER".
	if v.size >= base+2*sectorSize {
		b0, rerr := v.readAt(base, sectorSize)
		if rerr != nil {
			return 0, 0, "", rerr
		}
		if be16(b0[0:2]) == sigDD {
			blkSize := int64(be16(b0[2:4]))
			if blkSize < sectorSize || blkSize > 65536 || blkSize&(blkSize-1) != 0 {
				blkSize = sectorSize
			}
			ps, pl, perr := v.findAPM(base, blkSize)
			if perr != nil {
				return 0, 0, "", perr
			}
			return ps, pl, ContainerAPM, nil
		}
	}
	return base, v.size - base, container, nil
}

func (v *Volume) findAPM(base, blkSize int64) (int64, int64, error) {
	first, err := v.readAt(base+blkSize, sectorSize)
	if err != nil {
		return 0, 0, err
	}
	switch be16(first[0:2]) {
	case sigOldPM:
		return 0, 0, fmt.Errorf("%w: old-style partition map is not supported", ErrNotHFS)
	case sigPM:
	default:
		return 0, 0, fmt.Errorf("%w: driver descriptor map found but no partition map", ErrNotHFS)
	}
	count := int(be32(first[4:8]))
	if count <= 0 || count > 256 {
		count = 256
	}
	sawHFSPlus := false
	for i := 0; i < count; i++ {
		var pm []byte
		if i == 0 {
			pm = first
		} else {
			off := base + blkSize*int64(1+i)
			if off+sectorSize > v.size {
				break
			}
			pm, err = v.readAt(off, sectorSize)
			if err != nil {
				return 0, 0, err
			}
			if be16(pm[0:2]) != sigPM {
				break
			}
		}
		ptype := strings.TrimRight(string(pm[48:80]), "\x00 ")
		switch ptype {
		case "Apple_HFS":
			pstart := int64(be32(pm[8:12]))
			pcount := int64(be32(pm[12:16]))
			start := base + pstart*blkSize
			length := pcount * blkSize
			if pstart <= 0 || start+mdbOffset+sectorSize > v.size {
				return 0, 0, fmt.Errorf("Apple_HFS partition %d is outside the image", i)
			}
			if start+length > v.size {
				length = v.size - start
			}
			// Check the signature so an HFS+ partition mislabeled Apple_HFS is reported clearly.
			sig, serr := v.readAt(start+mdbOffset, 2)
			if serr != nil {
				return 0, 0, serr
			}
			if s := be16(sig); s == sigHFSP || s == sigHFSX {
				sawHFSPlus = true
				continue
			}
			return start, length, nil
		case "Apple_HFSX":
			sawHFSPlus = true
		}
	}
	if sawHFSPlus {
		return 0, 0, ErrHFSPlus
	}
	return 0, 0, fmt.Errorf("%w: no Apple_HFS partition in the Apple Partition Map", ErrNotHFS)
}

func parseExtents(b []byte) [3]extent {
	var e [3]extent
	for i := 0; i < 3; i++ {
		e[i] = extent{start: be16(b[i*4 : i*4+2]), count: be16(b[i*4+2 : i*4+4])}
	}
	return e
}

func (v *Volume) readMDB() error {
	mdb, err := v.readAt(v.partStart+mdbOffset, sectorSize)
	if err != nil {
		return err
	}
	sig := be16(mdb[0:2])
	switch sig {
	case sigHFSP, sigHFSX:
		return ErrHFSPlus
	case sigHFS:
	case sigMFS:
		return fmt.Errorf("%w: MFS volume detected; only Classic HFS (Mac OS Standard) is supported", ErrNotHFS)
	default:
		return fmt.Errorf("%w: no HFS signature at offset %d (found 0x%04x)", ErrNotHFS, v.partStart+mdbOffset, sig)
	}
	if emb := be16(mdb[124:126]); emb == sigHFSP || emb == sigHFSX {
		return fmt.Errorf("%w (wrapped in an HFS volume)", ErrHFSPlus)
	}
	v.created = hfsTime(be32(mdb[2:6]))
	v.modified = hfsTime(be32(mdb[6:10]))
	v.attributes = be16(mdb[10:12])
	v.numAlloc = be16(mdb[18:20])
	v.allocSize = be32(mdb[20:24])
	v.allocStart = uint32(be16(mdb[28:30]))
	v.freeAlloc = be16(mdb[34:36])
	nl := int(mdb[36])
	if nl > 27 {
		return fmt.Errorf("corrupt HFS volume name length %d", nl)
	}
	v.name = DecodeMacRoman(mdb[37 : 37+nl])
	// Classic HFS MDB offsets: drNmFls at 12, drNmRtDirs at 82,
	// drFilCnt at 84, drDirCnt at 88.
	v.mdbRootFiles = be16(mdb[12:14])
	v.mdbRootDirs = be16(mdb[82:84])
	v.mdbFileCount = be32(mdb[84:88])
	v.mdbDirCount = be32(mdb[88:92])
	v.fileCount = v.mdbFileCount
	v.dirCount = v.mdbDirCount
	v.extSize = be32(mdb[130:134])
	v.extExtents = parseExtents(mdb[134:146])
	v.catSize = be32(mdb[146:150])
	v.catExtents = parseExtents(mdb[150:162])

	if v.allocSize < sectorSize || v.allocSize%sectorSize != 0 || v.allocSize > 1<<30 {
		return fmt.Errorf("corrupt HFS allocation block size %d", v.allocSize)
	}
	if v.allocStart < 3 {
		return fmt.Errorf("corrupt HFS first allocation block %d", v.allocStart)
	}
	return nil
}

// Info returns volume metadata.
func (v *Volume) Info() Info {
	return Info{
		Container:           v.container,
		VolumeName:          v.name,
		Created:             v.created,
		Modified:            v.modified,
		AllocationBlockSize: v.allocSize,
		AllocationBlocks:    v.numAlloc,
		FreeBlocks:          v.freeAlloc,
		FileCount:           v.fileCount,
		FolderCount:         v.dirCount,
		PartitionOffset:     v.partStart,
	}
}

// allocOffset returns the image byte offset of an allocation block.
func (v *Volume) allocOffset(ab uint32) (int64, error) {
	if v.numAlloc != 0 && ab >= uint32(v.numAlloc) {
		return 0, fmt.Errorf("allocation block %d is beyond the volume (%d blocks)", ab, v.numAlloc)
	}
	off := v.partStart + int64(v.allocStart)*sectorSize + int64(ab)*int64(v.allocSize)
	if off < v.partStart || off >= v.partStart+v.partSize && v.partSize > 0 {
		return 0, fmt.Errorf("allocation block %d is outside the volume", ab)
	}
	return off, nil
}

// readExtents reads logical length bytes from a fork described by extents.
func (v *Volume) readForkExtents(exts []extent, logical int64) ([]byte, error) {
	if logical < 0 || logical > maxForkBytes {
		return nil, fmt.Errorf("fork length %d is out of range", logical)
	}
	out := make([]byte, 0, logical)
	for _, e := range exts {
		if int64(len(out)) >= logical {
			break
		}
		if e.count == 0 {
			continue
		}
		off, err := v.allocOffset(uint32(e.start))
		if err != nil {
			return nil, err
		}
		n := int64(e.count) * int64(v.allocSize)
		if int64(len(out))+n > logical {
			n = logical - int64(len(out))
		}
		// The extent must lie inside the volume.
		if off+int64(e.count)*int64(v.allocSize) > v.partStart+v.partSize {
			return nil, fmt.Errorf("extent (block %d, count %d) is outside the volume", e.start, e.count)
		}
		b, err := v.readAt(off, int(n))
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
	}
	if int64(len(out)) < logical {
		return nil, fmt.Errorf("fork extents cover %d bytes but logical length is %d", len(out), logical)
	}
	return out, nil
}

func extentBlocks(exts []extent) uint32 {
	var n uint32
	for _, e := range exts {
		n += uint32(e.count)
	}
	return n
}

// ---------- B-tree ----------

type btree struct {
	data     []byte
	nodeSize int
	root     uint32
	leafHead uint32
	nodes    uint32
	depth    uint16
}

type record struct {
	key  []byte // key bytes including the key length byte
	data []byte
}

func (v *Volume) loadTrees() error {
	// Extents overflow file first, since the catalog may itself be fragmented.
	extData, err := v.readSystemFork(v.extExtents[:], int64(v.extSize), 0, false)
	if err != nil {
		return fmt.Errorf("extents overflow file: %w", err)
	}
	if len(extData) > 0 {
		v.extents, err = parseBTree(extData)
		if err != nil {
			return fmt.Errorf("extents overflow B-tree: %w", err)
		}
	}
	catData, err := v.readSystemFork(v.catExtents[:], int64(v.catSize), 0, true)
	if err != nil {
		return fmt.Errorf("catalog file: %w", err)
	}
	v.catalog, err = parseBTree(catData)
	if err != nil {
		return fmt.Errorf("catalog B-tree: %w", err)
	}
	return nil
}

// readSystemFork reads the extents or catalog file. cnid 0 means the extents
// file itself cannot be looked up in the overflow tree... it can, CNID 3.
func (v *Volume) readSystemFork(first []extent, size int64, cnid uint32, useOverflow bool) ([]byte, error) {
	exts := append([]extent(nil), first...)
	need := uint32((size + int64(v.allocSize) - 1) / int64(v.allocSize))
	if extentBlocks(exts) < need {
		if !useOverflow || v.extents == nil {
			if cnid == 0 && !useOverflow {
				// Extents overflow file fragmented beyond 3 extents: look in itself.
				more, err := v.overflowExtents(3, forkData, extentBlocks(exts))
				if err != nil {
					return nil, err
				}
				exts = append(exts, more...)
			}
			if extentBlocks(exts) < need {
				return nil, fmt.Errorf("extents cover %d blocks, need %d", extentBlocks(exts), need)
			}
		} else {
			more, err := v.overflowExtents(4, forkData, extentBlocks(exts))
			if err != nil {
				return nil, err
			}
			exts = append(exts, more...)
		}
	}
	return v.readForkExtents(exts, size)
}

func parseBTree(data []byte) (*btree, error) {
	if len(data) < sectorSize {
		return nil, fmt.Errorf("B-tree is too small (%d bytes)", len(data))
	}
	hdr := data
	if hdr[8] != nodeHeader {
		return nil, fmt.Errorf("node 0 is not a header node (type %d)", hdr[8])
	}
	recs, err := nodeRecords(hdr[:min(len(hdr), 512)], 0)
	if err != nil {
		// node size unknown yet; header node is at least 512 and node size is stored inside.
		return nil, err
	}
	if len(recs) < 1 || len(recs[0]) < 106-0 {
		// header record is 106 bytes
	}
	if len(recs) < 1 {
		return nil, errors.New("header node has no records")
	}
	h := recs[0]
	if len(h) < 46 {
		return nil, fmt.Errorf("header record too short (%d bytes)", len(h))
	}
	bt := &btree{
		depth:    be16(h[0:2]),
		root:     be32(h[2:6]),
		leafHead: be32(h[10:14]),
		nodeSize: int(be16(h[18:20])),
		nodes:    be32(h[22:26]),
	}
	if bt.nodeSize < 512 || bt.nodeSize > 32768 || bt.nodeSize&(bt.nodeSize-1) != 0 {
		return nil, fmt.Errorf("bad B-tree node size %d", bt.nodeSize)
	}
	if len(data) < bt.nodeSize {
		return nil, errors.New("B-tree shorter than one node")
	}
	// Re-read header records with the real node size.
	recs, err = nodeRecords(data[:bt.nodeSize], bt.nodeSize)
	if err != nil {
		return nil, err
	}
	if len(recs) < 1 || len(recs[0]) < 46 {
		return nil, errors.New("bad header record")
	}
	h = recs[0]
	bt.depth = be16(h[0:2])
	bt.root = be32(h[2:6])
	bt.leafHead = be32(h[10:14])
	bt.nodes = be32(h[22:26])
	maxNodes := uint32(len(data) / bt.nodeSize)
	if bt.nodes == 0 || bt.nodes > maxNodes {
		bt.nodes = maxNodes
	}
	bt.data = data
	return bt, nil
}

func (bt *btree) node(n uint32) ([]byte, error) {
	if n >= bt.nodes || int64(n+1)*int64(bt.nodeSize) > int64(len(bt.data)) {
		return nil, fmt.Errorf("B-tree node %d is out of range (%d nodes)", n, bt.nodes)
	}
	off := int(n) * bt.nodeSize
	return bt.data[off : off+bt.nodeSize], nil
}

// nodeRecords splits a node into its records using the offset table at the end.
func nodeRecords(node []byte, nodeSize int) ([][]byte, error) {
	if nodeSize == 0 {
		nodeSize = len(node)
	}
	if len(node) < 14+2 {
		return nil, errors.New("short B-tree node")
	}
	n := int(be16(node[10:12]))
	if n > nodeSize/2 {
		return nil, fmt.Errorf("B-tree node claims %d records", n)
	}
	offs := make([]int, n+1)
	for i := 0; i <= n; i++ {
		p := nodeSize - 2*(i+1)
		if p < 14 {
			return nil, errors.New("B-tree offset table overlaps node descriptor")
		}
		offs[i] = int(be16(node[p : p+2]))
	}
	var out [][]byte
	for i := 0; i < n; i++ {
		s, e := offs[i], offs[i+1]
		if s < 14 || e < s || e > nodeSize-2*(n+1) {
			return nil, fmt.Errorf("B-tree record %d has bad offsets %d..%d", i, s, e)
		}
		out = append(out, node[s:e])
	}
	return out, nil
}

// splitRecord separates an HFS (8-bit key length) record into key and data.
// Index records end with a 4-byte child node number; leaf records carry the catalog/extent data.
func splitRecord(rec []byte) (key, data []byte, err error) {
	if len(rec) < 1 {
		return nil, nil, errors.New("empty B-tree record")
	}
	kl := int(rec[0])
	keyLen := 1 + kl
	if keyLen > len(rec) {
		return nil, nil, fmt.Errorf("B-tree key length %d exceeds record (%d bytes)", kl, len(rec))
	}
	dataOff := keyLen
	if dataOff%2 == 1 {
		dataOff++
	}
	if dataOff > len(rec) {
		return nil, nil, errors.New("B-tree record key padding exceeds record")
	}
	return rec[:keyLen], rec[dataOff:], nil
}

// leaves walks every leaf record. It follows the leaf chain from the first
// leaf, and also descends the index tree, merging both so a broken forward
// link does not hide records. Loops and out-of-range links are rejected.
func (bt *btree) leaves(fn func(key, data []byte) error) error {
	seen := map[uint32]bool{}
	order := []uint32{}

	visitLeaf := func(n uint32) error {
		if seen[n] {
			return nil
		}
		// follow chain
		steps := 0
		for n != 0 {
			if steps > int(bt.nodes)+1 {
				return errors.New("B-tree leaf chain is too long (loop?)")
			}
			steps++
			if seen[n] {
				return nil
			}
			node, err := bt.node(n)
			if err != nil {
				return err
			}
			if node[8] != nodeLeaf {
				return fmt.Errorf("B-tree node %d in leaf chain is not a leaf (type 0x%02x)", n, node[8])
			}
			seen[n] = true
			order = append(order, n)
			next := be32(node[0:4])
			if next == n {
				return fmt.Errorf("B-tree leaf %d links to itself", n)
			}
			n = next
		}
		return nil
	}

	if bt.leafHead != 0 {
		if err := visitLeaf(bt.leafHead); err != nil {
			return err
		}
	}

	// Index traversal from the root, to catch leaves missing from a broken chain.
	if bt.root != 0 {
		type frame struct{ n uint32 }
		stack := []frame{{bt.root}}
		visited := map[uint32]bool{}
		steps := 0
		for len(stack) > 0 {
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if visited[f.n] {
				continue
			}
			visited[f.n] = true
			steps++
			if steps > int(bt.nodes)+1 {
				return errors.New("B-tree index traversal exceeded node count (loop?)")
			}
			node, err := bt.node(f.n)
			if err != nil {
				return err
			}
			switch node[8] {
			case nodeLeaf:
				if err := visitLeaf(f.n); err != nil {
					return err
				}
			case nodeIndex:
				recs, err := nodeRecords(node, bt.nodeSize)
				if err != nil {
					return err
				}
				for i := len(recs) - 1; i >= 0; i-- {
					_, data, err := splitRecord(recs[i])
					if err != nil {
						return err
					}
					if len(data) < 4 {
						return fmt.Errorf("index record in node %d has no child pointer", f.n)
					}
					child := be32(data[len(data)-4:])
					if child == 0 {
						continue
					}
					stack = append(stack, frame{child})
				}
			default:
				return fmt.Errorf("unexpected B-tree node type 0x%02x at node %d", node[8], f.n)
			}
		}
	}

	for _, n := range order {
		node, err := bt.node(n)
		if err != nil {
			return err
		}
		recs, err := nodeRecords(node, bt.nodeSize)
		if err != nil {
			return fmt.Errorf("leaf node %d: %w", n, err)
		}
		for _, rec := range recs {
			key, data, err := splitRecord(rec)
			if err != nil {
				return fmt.Errorf("leaf node %d: %w", n, err)
			}
			if err := fn(key, data); err != nil {
				return err
			}
		}
	}
	return nil
}

// overflowExtents returns extents for a fork from the extents overflow tree,
// starting at logical allocation block fabn.
func (v *Volume) overflowExtents(cnid uint32, forkType byte, fabn uint32) ([]extent, error) {
	if v.extents == nil {
		return nil, errors.New("file needs the extents overflow file, but it is missing")
	}
	type rec struct {
		fabn uint16
		ext  [3]extent
	}
	var found []rec
	err := v.extents.leaves(func(key, data []byte) error {
		// key: len(1) forkType(1) fileID(4) FABN(2) = 8 bytes
		if len(key) < 8 {
			return nil
		}
		if key[1] != forkType || be32(key[2:6]) != cnid {
			return nil
		}
		if len(data) < 12 {
			return fmt.Errorf("extents overflow record for file %d is short", cnid)
		}
		found = append(found, rec{fabn: be16(key[6:8]), ext: parseExtents(data)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(found, func(i, j int) bool { return found[i].fabn < found[j].fabn })
	var out []extent
	next := fabn
	for _, r := range found {
		if uint32(r.fabn) < next {
			continue
		}
		if uint32(r.fabn) != next {
			return nil, fmt.Errorf("extents overflow for file %d is missing block %d", cnid, next)
		}
		for _, e := range r.ext {
			if e.count == 0 {
				continue
			}
			out = append(out, e)
			next += uint32(e.count)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no extents overflow records for file %d fork 0x%02x", cnid, forkType)
	}
	return out, nil
}

func blocksFor(phys, logical int64, alloc uint32) uint32 {
	n := phys
	if logical > n {
		n = logical
	}
	if n <= 0 {
		return 0
	}
	return uint32((n + int64(alloc) - 1) / int64(alloc))
}

func (v *Volume) forkExtents(cnid uint32, forkType byte, first [3]extent, logical, phys int64) ([]extent, error) {
	exts := []extent{}
	for _, e := range first {
		if e.count == 0 {
			break
		}
		exts = append(exts, e)
	}
	need := blocksFor(phys, logical, v.allocSize)
	if extentBlocks(exts) < need {
		more, err := v.overflowExtents(cnid, forkType, extentBlocks(exts))
		if err != nil {
			return nil, err
		}
		exts = append(exts, more...)
	}
	return exts, nil
}

// ---------- catalog ----------

type catItem struct {
	parent uint32
	name   string
	entry  Entry
}

func (v *Volume) loadCatalog() error {
	var items []catItem
	dirs := map[uint32]catItem{}
	err := v.catalog.leaves(func(key, data []byte) error {
		// catalog key: len(1) reserved(1) parent(4) nameLen(1) name
		if len(key) < 7 {
			return nil
		}
		parent := be32(key[2:6])
		nl := int(key[6])
		if nl > 31 || 7+nl > len(key) {
			return fmt.Errorf("catalog key has bad name length %d", nl)
		}
		name := DecodeMacRoman(key[7 : 7+nl])
		if len(data) < 2 {
			return nil
		}
		switch data[0] {
		case cdrThread, cdrFThrd:
			return nil
		case cdrDir:
			if len(data) < 70 {
				return fmt.Errorf("folder record %q is short (%d bytes)", name, len(data))
			}
			e := Entry{
				Name:       name,
				IsDir:      true,
				CNID:       be32(data[6:10]),
				ParentCNID: parent,
				Flags:      be16(data[2:4]),
				Created:    hfsTime(be32(data[10:14])),
				Modified:   hfsTime(be32(data[14:18])),
				Backup:     hfsTime(be32(data[18:22])),
			}
			copy(e.FinderInfo[0:16], data[22:38])
			copy(e.FinderInfo[16:32], data[38:54])
			dirs[e.CNID] = catItem{parent: parent, name: name, entry: e}
			items = append(items, catItem{parent: parent, name: name, entry: e})
		case cdrFile:
			if len(data) < 102 {
				return fmt.Errorf("file record %q is short (%d bytes)", name, len(data))
			}
			e := Entry{
				Name:       name,
				CNID:       be32(data[20:24]),
				ParentCNID: parent,
				Type:       string(data[4:8]),
				Creator:    string(data[8:12]),
				Flags:      be16(data[12:14]),
				DataSize:   int64(be32(data[26:30])),
				dataPhys:   int64(be32(data[30:34])),
				RsrcSize:   int64(be32(data[36:40])),
				rsrcPhys:   int64(be32(data[40:44])),
				Created:    hfsTime(be32(data[44:48])),
				Modified:   hfsTime(be32(data[48:52])),
				Backup:     hfsTime(be32(data[52:56])),
				dataExt:    parseExtents(data[74:86]),
				rsrcExt:    parseExtents(data[86:98]),
			}
			copy(e.FinderInfo[0:16], data[4:20])
			copy(e.FinderInfo[16:32], data[56:72])
			items = append(items, catItem{parent: parent, name: name, entry: e})
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}

	// Build paths. Root directory is CNID 2; its own record is keyed by parent 1.
	pathOf := func(cnid uint32) (string, error) {
		var parts []string
		seen := map[uint32]bool{}
		for cnid != rootCNID {
			if seen[cnid] {
				return "", fmt.Errorf("directory loop at CNID %d", cnid)
			}
			seen[cnid] = true
			d, ok := dirs[cnid]
			if !ok {
				return "", fmt.Errorf("missing parent folder CNID %d", cnid)
			}
			parts = append(parts, d.name)
			cnid = d.parent
			if len(parts) > 1024 {
				return "", errors.New("directory nesting too deep")
			}
		}
		for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
			parts[i], parts[j] = parts[j], parts[i]
		}
		return strings.Join(parts, "/"), nil
	}

	v.byCNID = map[uint32]int{}
	for _, it := range items {
		e := it.entry
		if e.IsDir && e.CNID == rootCNID {
			continue // the root folder itself is the volume
		}
		var dir string
		if it.parent == rootCNID {
			dir = ""
		} else {
			dir, err = pathOf(it.parent)
			if err != nil {
				return fmt.Errorf("catalog path for %q: %w", it.name, err)
			}
		}
		if dir == "" {
			e.Path = it.name
			e.comps = []string{it.name}
		} else {
			e.Path = dir + "/" + it.name
			e.comps = append(strings.Split(dir, "/"), it.name)
		}
		// Rebuild components from the parent chain so names containing '/' stay intact.
		if c, cerr := compsOf(it.parent, it.name, dirs); cerr == nil {
			e.comps = c
		}
		if !utf8.ValidString(e.Path) {
			e.Path = strings.ToValidUTF8(e.Path, "_")
		}
		v.byCNID[e.CNID] = len(v.entries)
		v.entries = append(v.entries, e)
	}
	sort.SliceStable(v.entries, func(i, j int) bool { return v.entries[i].Path < v.entries[j].Path })
	// rebuild index after sort
	for i, e := range v.entries {
		v.byCNID[e.CNID] = i
	}
	v.countFromCatalog()
	return nil
}

// countFromCatalog sets the volume file and folder counts from the catalog,
// which lists every file and folder actually present. drFilCnt is the number
// of files on the volume and drDirCnt is the number of folders excluding the
// root folder, so both match the catalog. The MDB fields are only a cached
// total and are often left at zero by disk image tools, so the catalog wins.
func (v *Volume) countFromCatalog() {
	var files, dirs uint32
	for _, e := range v.entries {
		if e.IsDir {
			dirs++
		} else {
			files++
		}
	}
	v.fileCount = files
	v.dirCount = dirs
}

// List returns all folders and files, sorted by path. The root folder is not included.
func (v *Volume) List() []Entry {
	out := make([]Entry, len(v.entries))
	copy(out, v.entries)
	return out
}

// ReadFork returns the data fork, or the resource fork when resource is true.
func (v *Volume) ReadFork(e Entry, resource bool) ([]byte, error) {
	if e.IsDir {
		return nil, fmt.Errorf("%s is a folder", e.Path)
	}
	// Use the catalog copy so callers cannot pass stale extents.
	if i, ok := v.byCNID[e.CNID]; ok {
		e = v.entries[i]
	}
	logical, phys := e.DataSize, e.dataPhys
	first, ft := e.dataExt, byte(forkData)
	if resource {
		logical, phys = e.RsrcSize, e.rsrcPhys
		first, ft = e.rsrcExt, byte(forkRsrc)
	}
	if logical == 0 {
		return []byte{}, nil
	}
	exts, err := v.forkExtents(e.CNID, ft, first, logical, phys)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.Path, err)
	}
	b, err := v.readForkExtents(exts, logical)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.Path, err)
	}
	return b, nil
}

// compsOf returns the path components of an item, walking parent folders.
func compsOf(parent uint32, name string, dirs map[uint32]catItem) ([]string, error) {
	comps := []string{name}
	seen := map[uint32]bool{}
	for parent != rootCNID {
		if seen[parent] || len(comps) > 1024 {
			return nil, fmt.Errorf("directory loop at CNID %d", parent)
		}
		seen[parent] = true
		d, ok := dirs[parent]
		if !ok {
			return nil, fmt.Errorf("missing parent folder CNID %d", parent)
		}
		comps = append(comps, d.name)
		parent = d.parent
	}
	for i, j := 0, len(comps)-1; i < j; i, j = i+1, j-1 {
		comps[i], comps[j] = comps[j], comps[i]
	}
	return comps, nil
}
