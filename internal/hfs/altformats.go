package hfs

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// Read-only support for other Classic Mac disk formats: MFS floppy images and
// Mac-style ISO 9660 CD images that keep resource forks in ISO 9660 associated
// files and Finder info in Apple ("AA"/"BA") System Use extensions.
//
// Both are presented through *Volume, so List, ReadFork, and Extract work the
// same way as for HFS images.

const (
	ContainerISO = "iso9660"

	FilesystemMFS = "mfs"
	FilesystemISO = "iso9660"

	isoSector = 2048
)

// altFork locates one fork inside the image as a list of byte ranges.
type altFork struct {
	spans [][2]int64 // offset, length
	size  int64
}

type altVolume struct {
	forks map[uint32][2]altFork // by CNID: data, resource
}

func (v *Volume) readAltFork(e Entry, resource bool) ([]byte, error) {
	if e.IsDir {
		return nil, fmt.Errorf("%s is a folder", e.Path)
	}
	pair, ok := v.alt.forks[e.CNID]
	if !ok {
		return nil, fmt.Errorf("%s: no such file in image", e.Path)
	}
	f := pair[0]
	if resource {
		f = pair[1]
	}
	if f.size <= 0 {
		return []byte{}, nil
	}
	if f.size > maxForkBytes {
		return nil, fmt.Errorf("%s: fork too large (%d bytes)", e.Path, f.size)
	}
	out := make([]byte, 0, f.size)
	for _, s := range f.spans {
		if int64(len(out)) >= f.size {
			break
		}
		n := s[1]
		if int64(len(out))+n > f.size {
			n = f.size - int64(len(out))
		}
		b, err := v.readAt(s[0], int(n))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Path, err)
		}
		out = append(out, b...)
	}
	if int64(len(out)) != f.size {
		return nil, fmt.Errorf("%s: fork data is truncated (%d of %d bytes)", e.Path, len(out), f.size)
	}
	return out, nil
}

func fourCC(b []byte) string {
	return DecodeMacRoman(b)
}

func finishAltEntries(v *Volume) {
	sort.SliceStable(v.entries, func(i, j int) bool { return v.entries[i].Path < v.entries[j].Path })
	v.byCNID = map[uint32]int{}
	for i, e := range v.entries {
		v.byCNID[e.CNID] = i
	}
	v.countFromCatalog()
}

// ---------------------------------------------------------------- MFS

// mfsNext returns the block map entry for allocation block ab (blocks are
// numbered from 2). Entries are 12 bits, packed two per three bytes, MSB first.
func mfsNext(bmap []byte, ab uint32) (uint16, bool) {
	if ab < 2 {
		return 0, false
	}
	i := ab - 2
	off := int(i/2) * 3
	if off+3 > len(bmap) {
		return 0, false
	}
	if i%2 == 0 {
		return uint16(bmap[off])<<4 | uint16(bmap[off+1])>>4, true
	}
	return uint16(bmap[off+1]&0x0F)<<8 | uint16(bmap[off+2]), true
}

func (v *Volume) mfsFork(bmap []byte, first uint16, logical, phys int64, allocSize uint32, numAlloc uint32, dataStart int64) (altFork, error) {
	f := altFork{size: logical}
	if logical == 0 {
		return f, nil
	}
	if first < 2 || uint32(first) >= numAlloc+2 {
		return f, fmt.Errorf("MFS fork starts at invalid allocation block %d", first)
	}
	need := (logical + int64(allocSize) - 1) / int64(allocSize)
	ab := uint32(first)
	seen := map[uint32]bool{}
	for int64(len(f.spans)) < need {
		if ab < 2 || ab >= numAlloc+2 {
			return f, fmt.Errorf("MFS allocation chain leaves the volume at block %d", ab)
		}
		if seen[ab] {
			return f, fmt.Errorf("MFS allocation chain loops at block %d", ab)
		}
		seen[ab] = true
		off := dataStart + int64(ab-2)*int64(allocSize)
		if off+int64(allocSize) > v.size {
			return f, fmt.Errorf("MFS allocation block %d is outside the image", ab)
		}
		f.spans = append(f.spans, [2]int64{off, int64(allocSize)})
		next, ok := mfsNext(bmap, ab)
		if !ok {
			return f, fmt.Errorf("MFS block map has no entry for block %d", ab)
		}
		if int64(len(f.spans)) >= need {
			break
		}
		if next == 1 || next == 0 || next == 0xFFF {
			return f, fmt.Errorf("MFS allocation chain ends early (%d of %d blocks)", len(f.spans), need)
		}
		ab = uint32(next)
	}
	_ = phys
	return f, nil
}

// openMFS reads an MFS volume whose Master Directory Block starts at partStart+1024.
func (v *Volume) openMFS(mdb []byte) error {
	v.fsType = FilesystemMFS
	v.created = hfsTime(be32(mdb[2:6]))
	v.attributes = uint32(be16(mdb[10:12]))
	dirStart := int64(be16(mdb[14:16]))
	dirLen := int64(be16(mdb[16:18]))
	numAlloc := uint32(be16(mdb[18:20]))
	allocSize := be32(mdb[20:24])
	allocStart := int64(be16(mdb[28:30]))
	v.numAlloc = numAlloc
	v.allocSize = allocSize
	v.freeAlloc = uint32(be16(mdb[34:36]))
	nl := int(mdb[36])
	if nl > 27 {
		return fmt.Errorf("corrupt MFS volume name length %d", nl)
	}
	v.name = DecodeMacRoman(mdb[37 : 37+nl])
	if allocSize < sectorSize || allocSize%sectorSize != 0 || allocSize > 1<<24 {
		return fmt.Errorf("corrupt MFS allocation block size %d", allocSize)
	}
	if numAlloc == 0 || numAlloc > 4096 {
		return fmt.Errorf("corrupt MFS allocation block count %d", numAlloc)
	}
	if dirLen <= 0 || dirLen > 4096 || dirStart < 2 {
		return fmt.Errorf("corrupt MFS directory location (start %d, length %d)", dirStart, dirLen)
	}
	mapBytes := int((numAlloc*12 + 7) / 8)
	if 64+mapBytes > len(mdb) {
		// The block map may extend past the first MDB sector on large volumes.
		extra, err := v.readAt(v.partStart+mdbOffset, 64+mapBytes)
		if err != nil {
			return fmt.Errorf("MFS block map: %w", err)
		}
		mdb = extra
	}
	bmap := mdb[64 : 64+mapBytes]
	dir, err := v.readAt(v.partStart+dirStart*sectorSize, int(dirLen*sectorSize))
	if err != nil {
		return fmt.Errorf("MFS directory: %w", err)
	}
	dataStart := v.partStart + allocStart*sectorSize
	v.alt = &altVolume{forks: map[uint32][2]altFork{}}
	v.entries = nil
	for blk := 0; blk < int(dirLen); blk++ {
		b := dir[blk*sectorSize : (blk+1)*sectorSize]
		off := 0
		for off+51 <= sectorSize {
			flags := b[off]
			if flags&0x80 == 0 {
				break // unused entry; no more entries in this block
			}
			nameLen := int(b[off+50])
			if off+51+nameLen > sectorSize {
				return fmt.Errorf("corrupt MFS directory entry in block %d", blk)
			}
			name := DecodeMacRoman(b[off+51 : off+51+nameLen])
			e := Entry{
				Name:     name,
				Path:     name,
				comps:    []string{name},
				Type:     fourCC(b[off+2 : off+6]),
				Creator:  fourCC(b[off+6 : off+10]),
				Flags:    be16(b[off+10 : off+12]),
				DataSize: int64(be32(b[off+24 : off+28])),
				RsrcSize: int64(be32(b[off+34 : off+38])),
				Created:  hfsTime(be32(b[off+42 : off+46])),
				Modified: hfsTime(be32(b[off+46 : off+50])),
			}
			e.CNID = be32(b[off+18 : off+22])
			_, dup := v.alt.forks[e.CNID]
			if e.CNID == 0 || dup {
				e.CNID = 0x40000000 + uint32(len(v.entries)) + 1
			}
			e.ParentCNID = rootCNID
			copy(e.FinderInfo[0:16], b[off+2:off+18])
			// MFS has no backup date or extended Finder info.
			df, err := v.mfsFork(bmap, be16(b[off+22:off+24]), e.DataSize, 0, allocSize, numAlloc, dataStart)
			if err != nil {
				return fmt.Errorf("%s: data fork: %w", name, err)
			}
			rf, err := v.mfsFork(bmap, be16(b[off+32:off+34]), e.RsrcSize, 0, allocSize, numAlloc, dataStart)
			if err != nil {
				return fmt.Errorf("%s: resource fork: %w", name, err)
			}
			v.alt.forks[e.CNID] = [2]altFork{df, rf}
			v.entries = append(v.entries, e)
			step := 51 + nameLen
			if step%2 == 1 {
				step++
			}
			off += step
		}
	}
	finishAltEntries(v)
	return nil
}

// ---------------------------------------------------------------- ISO 9660

type isoReader struct {
	r       io.ReaderAt
	size    int64
	base    int64 // byte offset of the first 2048-byte logical sector
	raw2352 bool
}

func (ir *isoReader) sector(n int64) ([]byte, error) {
	var off int64
	if ir.raw2352 {
		off = ir.base + n*2352 + 16
	} else {
		off = ir.base + n*isoSector
	}
	if off < 0 || off+isoSector > ir.size {
		return nil, fmt.Errorf("ISO 9660 sector %d is outside the image", n)
	}
	buf := make([]byte, isoSector)
	m, err := ir.r.ReadAt(buf, off)
	if err != nil && !(err == io.EOF && m == isoSector) {
		return nil, err
	}
	if m != isoSector {
		return nil, io.ErrUnexpectedEOF
	}
	return buf, nil
}

// byteOffset converts a logical sector and offset within it to an image offset.
func (ir *isoReader) byteOffset(sector int64, within int64) int64 {
	if ir.raw2352 {
		return ir.base + sector*2352 + 16 + within
	}
	return ir.base + sector*isoSector + within
}

func isPVD(b []byte) bool {
	return len(b) >= 7 && b[0] == 1 && string(b[1:6]) == "CD001"
}

// detectISO finds an ISO 9660 primary volume descriptor. It checks plain
// 2048-byte images, Disk Copy 4.2 wrapped images, and raw 2352-byte MODE1 dumps.
func detectISO(r io.ReaderAt, size int64) (*isoReader, bool) {
	try := func(ir *isoReader) bool {
		b, err := ir.sector(16)
		return err == nil && isPVD(b)
	}
	for _, base := range []int64{0, 84} {
		ir := &isoReader{r: r, size: size, base: base}
		if try(ir) {
			return ir, true
		}
		raw := &isoReader{r: r, size: size, base: base, raw2352: true}
		if try(raw) {
			return raw, true
		}
	}
	return nil, false
}

type isoRecord struct {
	extent   int64
	xar      int64
	length   int64
	flags    byte
	name     string // raw identifier
	recorded time.Time
	sysUse   []byte
	multi    bool
}

func isoDate(b []byte) time.Time {
	if len(b) < 7 {
		return time.Time{}
	}
	y := 1900 + int(b[0])
	mo, d, h, mi, s := int(b[1]), int(b[2]), int(b[3]), int(b[4]), int(b[5])
	if mo < 1 || mo > 12 || d < 1 || d > 31 || h > 23 || mi > 59 || s > 59 {
		return time.Time{}
	}
	off := int(int8(b[6])) * 15 * 60
	if off < -13*3600 || off > 13*3600 {
		off = 0
	}
	return time.Date(y, time.Month(mo), d, h, mi, s, 0, time.FixedZone("", off)).UTC()
}

func parseISORecord(b []byte) (isoRecord, bool) {
	if len(b) < 34 {
		return isoRecord{}, false
	}
	n := int(b[32])
	if 33+n > len(b) {
		return isoRecord{}, false
	}
	rec := isoRecord{
		xar:    int64(b[1]),
		extent: int64(binary.LittleEndian.Uint32(b[2:6])),
		length: int64(binary.LittleEndian.Uint32(b[10:14])),
		flags:  b[25],
		name:   string(b[33 : 33+n]),
	}
	rec.recorded = isoDate(b[18:25])
	rec.multi = b[25]&0x80 != 0
	su := 33 + n
	if n%2 == 0 {
		su++
	}
	if su < len(b) {
		rec.sysUse = b[su:]
	}
	return rec, true
}

// readISODir reads all records of a directory extent.
func (ir *isoReader) readISODir(extent, length int64) ([]isoRecord, error) {
	if length < 0 || length > 64<<20 {
		return nil, fmt.Errorf("ISO 9660 directory length %d is unreasonable", length)
	}
	var out []isoRecord
	var pos int64
	for pos < length {
		sec := extent + pos/isoSector
		b, err := ir.sector(sec)
		if err != nil {
			return nil, err
		}
		p := 0
		for p < isoSector {
			l := int(b[p])
			if l == 0 {
				break // rest of this sector is unused
			}
			if l < 34 || p+l > isoSector {
				return nil, fmt.Errorf("corrupt ISO 9660 directory record in sector %d", sec)
			}
			if rec, ok := parseISORecord(b[p : p+l]); ok {
				out = append(out, rec)
			}
			p += l
			if len(out) > 1<<20 {
				return nil, fmt.Errorf("ISO 9660 directory has too many records")
			}
		}
		pos += isoSector
	}
	return out, nil
}

type appleSU struct {
	found   bool
	typ     string
	creator string
	flags   uint16
	hasHFS  bool
	prodos  bool
}

// parseAppleSU looks for Apple "AA" or "BA" System Use extensions.
func parseAppleSU(su []byte) appleSU {
	var res appleSU
	for _, start := range []int{0, 14} { // 14: CD-ROM XA records
		if start >= len(su) {
			continue
		}
		p := start
		found := false
		for p+4 <= len(su) {
			sig := string(su[p : p+2])
			switch sig {
			case "AA":
				l := int(su[p+2])
				if l < 4 || p+l > len(su) {
					p = len(su)
					continue
				}
				id := su[p+3]
				if id == 2 && l >= 14 {
					res.typ = fourCC(su[p+4 : p+8])
					res.creator = fourCC(su[p+8 : p+12])
					res.flags = be16(su[p+12 : p+14])
					res.hasHFS = true
				}
				if id == 1 {
					res.prodos = true
				}
				found = true
				p += l
			case "BA":
				id := su[p+2]
				var l int
				switch id {
				case 6:
					l = 13
					if p+l <= len(su) {
						res.typ = fourCC(su[p+3 : p+7])
						res.creator = fourCC(su[p+7 : p+11])
						res.flags = be16(su[p+11 : p+13])
						res.hasHFS = true
					}
				case 1:
					l = 6
					res.prodos = true
				case 2, 3, 4, 5:
					l = 13
				default:
					p = len(su)
					continue
				}
				found = true
				p += l
			default:
				// Unknown extension: AA-style length is at byte 2. If it looks
				// plausible skip it, otherwise stop.
				l := int(su[p+2])
				if l >= 4 && p+l <= len(su) {
					p += l
					continue
				}
				p = len(su)
			}
		}
		if found {
			res.found = true
			return res
		}
	}
	return res
}

func isoCleanName(raw string, joliet bool) string {
	name := raw
	if joliet {
		name = decodeUTF16BEString([]byte(raw))
	}
	if i := strings.LastIndex(name, ";"); i >= 0 && i > 0 {
		allDigits := i+1 < len(name)
		for _, c := range name[i+1:] {
			if c < '0' || c > '9' {
				allDigits = false
			}
		}
		if allDigits {
			name = name[:i]
		}
	}
	name = strings.TrimRight(name, ".")
	if !joliet {
		name = DecodeMacRoman([]byte(name))
	}
	return name
}

func decodeUTF16BEString(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, binary.BigEndian.Uint16(b[i:]))
	}
	return string(utf16.Decode(u))
}

func (ir *isoReader) isoSpans(rec isoRecord, extra []isoRecord) ([][2]int64, int64, error) {
	var spans [][2]int64
	var total int64
	add := func(r isoRecord) error {
		start := r.extent + r.xar
		length := r.length - r.xar*isoSector
		if length < 0 {
			return fmt.Errorf("ISO 9660 extended attribute record is longer than the file")
		}
		if ir.raw2352 {
			// Split into per-sector pieces because raw sectors have headers.
			var done int64
			for done < length {
				within := done % isoSector
				sec := start + done/isoSector
				n := isoSector - within
				if n > length-done {
					n = length - done
				}
				spans = append(spans, [2]int64{ir.byteOffset(sec, within), n})
				done += n
			}
		} else {
			off := ir.byteOffset(start, 0)
			if off+length > ir.size {
				if off >= ir.size {
					return fmt.Errorf("ISO 9660 file extent is outside the image")
				}
				length = ir.size - off
			}
			spans = append(spans, [2]int64{off, length})
		}
		total += r.length - r.xar*isoSector
		return nil
	}
	if err := add(rec); err != nil {
		return nil, 0, err
	}
	for _, r := range extra {
		if err := add(r); err != nil {
			return nil, 0, err
		}
	}
	size := rec.length
	for _, r := range extra {
		size += r.length
	}
	return spans, size, nil
}

type isoNode struct {
	rec      isoRecord
	extra    []isoRecord
	assoc    *isoRecord
	assocExt []isoRecord
	children []*isoNode
	isDir    bool
	name     string
	parent   *isoNode
}

func isDotEntry(raw string) bool {
	return raw == "\x00" || raw == "\x01"
}

// openISO reads a Mac-style ISO 9660 image.
func (v *Volume) openISO(ir *isoReader) error {
	pvd, err := ir.sector(16)
	if err != nil {
		return err
	}
	v.container = ContainerISO
	v.fsType = FilesystemISO
	v.partStart = ir.base
	v.name = strings.TrimRight(DecodeMacRoman(pvd[40:72]), " ")
	v.created = isoPVDDate(pvd[813:830])
	v.modified = isoPVDDate(pvd[830:847])
	root, ok := parseISORecord(pvd[156:190])
	if !ok {
		return fmt.Errorf("%w: corrupt ISO 9660 root directory record", ErrNotHFS)
	}

	// Joliet supplementary descriptor, if present, gives long Unicode names.
	var jolietRoot *isoRecord
	for s := int64(17); s < 17+64; s++ {
		b, err := ir.sector(s)
		if err != nil {
			break
		}
		if string(b[1:6]) != "CD001" {
			break
		}
		if b[0] == 255 {
			break
		}
		if b[0] == 2 {
			esc := string(b[88:91])
			if esc == "%/@" || esc == "%/C" || esc == "%/E" {
				if jr, ok := parseISORecord(b[156:190]); ok {
					jolietRoot = &jr
					v.name = strings.TrimRight(decodeUTF16BEString(b[40:72]), " ")
				}
				break
			}
		}
	}

	rootNode := &isoNode{rec: root, isDir: true}
	count := 0
	var walk func(n *isoNode, depth int) error
	walk = func(n *isoNode, depth int) error {
		if depth > 64 {
			return fmt.Errorf("ISO 9660 directories nested too deeply")
		}
		recs, err := ir.readISODir(n.rec.extent+n.rec.xar, n.rec.length)
		if err != nil {
			return err
		}
		for i := 0; i < len(recs); i++ {
			r := recs[i]
			if isDotEntry(r.name) {
				continue
			}
			count++
			if count > 1<<20 {
				return fmt.Errorf("ISO 9660 image has too many entries")
			}
			if r.flags&0x04 != 0 {
				// Associated file: the resource fork of the following record
				// with the same identifier.
				node := &isoNode{rec: r, parent: n}
				for r.multi && i+1 < len(recs) && recs[i+1].name == r.name && recs[i+1].flags&0x04 != 0 {
					i++
					node.extra = append(node.extra, recs[i])
					r = recs[i]
				}
				if i+1 < len(recs) && recs[i+1].name == node.rec.name && recs[i+1].flags&0x04 == 0 && recs[i+1].flags&0x02 == 0 {
					i++
					d := recs[i]
					dn := &isoNode{rec: d, parent: n, assoc: &node.rec, assocExt: node.extra}
					for d.multi && i+1 < len(recs) && recs[i+1].name == d.name && recs[i+1].flags&0x04 == 0 {
						i++
						dn.extra = append(dn.extra, recs[i])
						d = recs[i]
					}
					dn.name = isoCleanName(dn.rec.name, false)
					n.children = append(n.children, dn)
					continue
				}
				// Orphan associated file: expose it as a file of its own.
				node.name = isoCleanName(node.rec.name, false)
				n.children = append(n.children, node)
				continue
			}
			node := &isoNode{rec: r, parent: n, isDir: r.flags&0x02 != 0}
			for !node.isDir && r.multi && i+1 < len(recs) && recs[i+1].name == r.name && recs[i+1].flags&0x04 == 0 {
				i++
				node.extra = append(node.extra, recs[i])
				r = recs[i]
			}
			node.name = isoCleanName(node.rec.name, false)
			if node.isDir {
				if err := walk(node, depth+1); err != nil {
					return err
				}
			}
			n.children = append(n.children, node)
		}
		return nil
	}
	if err := walk(rootNode, 0); err != nil {
		return err
	}

	// Joliet names, matched to the primary tree by walking both in parallel.
	if jolietRoot != nil {
		seen := map[int64]bool{}
		var jwalk func(n *isoNode, extent, length int64, depth int)
		jwalk = func(n *isoNode, extent, length int64, depth int) {
			if depth > 64 || seen[extent] {
				return
			}
			seen[extent] = true
			recs, err := ir.readISODir(extent, length)
			if err != nil {
				return
			}
			var names []string
			var subdirs []isoRecord
			for i := 0; i < len(recs); i++ {
				r := recs[i]
				if isDotEntry(r.name) {
					continue
				}
				if r.flags&0x04 != 0 {
					for r.multi && i+1 < len(recs) && recs[i+1].flags&0x04 != 0 {
						i++
						r = recs[i]
					}
					if i+1 < len(recs) && recs[i+1].flags&0x04 == 0 && recs[i+1].flags&0x02 == 0 {
						continue // paired with the following data record
					}
					names = append(names, isoCleanName(r.name, true))
					continue
				}
				names = append(names, isoCleanName(r.name, true))
				if r.flags&0x02 != 0 {
					subdirs = append(subdirs, r)
				} else {
					for r.multi && i+1 < len(recs) && recs[i+1].name == r.name && recs[i+1].flags&0x04 == 0 {
						i++
						r = recs[i]
					}
				}
			}
			if len(names) != len(n.children) {
				return // trees differ; keep the primary names
			}
			si := 0
			for i, c := range n.children {
				if names[i] != "" {
					c.name = names[i]
				}
				if c.isDir && si < len(subdirs) {
					jwalk(c, subdirs[si].extent+subdirs[si].xar, subdirs[si].length, depth+1)
					si++
				}
			}
		}
		jwalk(rootNode, jolietRoot.extent+jolietRoot.xar, jolietRoot.length, 0)
	}

	v.alt = &altVolume{forks: map[uint32][2]altFork{}}
	v.entries = nil
	var nextCNID uint32 = 16
	dirCNID := map[*isoNode]uint32{rootNode: rootCNID}
	var emit func(n *isoNode, parentPath string, parentComps []string) error
	emit = func(n *isoNode, parentPath string, parentComps []string) error {
		for _, c := range n.children {
			name := c.name
			if name == "" {
				name = "_"
			}
			e := Entry{Name: name, ParentCNID: dirCNID[n]}
			e.comps = append(append([]string(nil), parentComps...), name)
			e.Path = strings.Join(e.comps, "/")
			e.Created = c.rec.recorded
			e.Modified = c.rec.recorded
			if c.isDir {
				c2 := nextCNID
				nextCNID++
				e.CNID = c2
				e.IsDir = true
				dirCNID[c] = c2
				v.entries = append(v.entries, e)
				if err := emit(c, e.Path, e.comps); err != nil {
					return err
				}
				continue
			}
			e.CNID = nextCNID
			nextCNID++
			su := parseAppleSU(c.rec.sysUse)
			if !su.hasHFS && c.assoc != nil {
				if s2 := parseAppleSU(c.assoc.sysUse); s2.hasHFS {
					su = s2
				}
			}
			if su.hasHFS {
				e.Type, e.Creator, e.Flags = su.typ, su.creator, su.flags
			} else {
				e.Type, e.Creator = "TEXT", "hscd"
			}
			copy(e.FinderInfo[0:4], e.Type)
			copy(e.FinderInfo[4:8], e.Creator)
			binary.BigEndian.PutUint16(e.FinderInfo[8:10], e.Flags)
			var pair [2]altFork
			if c.assoc != nil {
				// This record is an orphan associated file only if it was
				// stored as its own node; normal files carry assoc.
				spans, size, err := ir.isoSpans(c.rec, c.extra)
				if err != nil {
					return fmt.Errorf("%s: %w", e.Path, err)
				}
				pair[0] = altFork{spans: spans, size: size}
				rs, rsize, err := ir.isoSpans(*c.assoc, c.assocExt)
				if err != nil {
					return fmt.Errorf("%s: resource fork: %w", e.Path, err)
				}
				pair[1] = altFork{spans: rs, size: rsize}
			} else if c.rec.flags&0x04 != 0 {
				spans, size, err := ir.isoSpans(c.rec, c.extra)
				if err != nil {
					return fmt.Errorf("%s: %w", e.Path, err)
				}
				pair[1] = altFork{spans: spans, size: size}
			} else {
				spans, size, err := ir.isoSpans(c.rec, c.extra)
				if err != nil {
					return fmt.Errorf("%s: %w", e.Path, err)
				}
				pair[0] = altFork{spans: spans, size: size}
			}
			e.DataSize = pair[0].size
			e.RsrcSize = pair[1].size
			v.alt.forks[e.CNID] = pair
			v.entries = append(v.entries, e)
		}
		return nil
	}
	if err := emit(rootNode, "", nil); err != nil {
		return err
	}
	finishAltEntries(v)
	return nil
}

func isoPVDDate(b []byte) time.Time {
	if len(b) < 17 || string(b[0:16]) == "0000000000000000" {
		return time.Time{}
	}
	num := func(s string) int {
		n := 0
		for _, c := range s {
			if c < '0' || c > '9' {
				return -1
			}
			n = n*10 + int(c-'0')
		}
		return n
	}
	y, mo, d := num(string(b[0:4])), num(string(b[4:6])), num(string(b[6:8]))
	h, mi, s := num(string(b[8:10])), num(string(b[10:12])), num(string(b[12:14]))
	if y <= 0 || mo < 1 || mo > 12 || d < 1 || d > 31 || h < 0 || mi < 0 || s < 0 {
		return time.Time{}
	}
	return time.Date(y, time.Month(mo), d, h, mi, s, 0, time.UTC)
}

func (v *Volume) openISOVolume(ir *isoReader, outerContainer string) (*Volume, error) {
	if err := v.openISO(ir); err != nil {
		return nil, err
	}
	if outerContainer != "" {
		v.container = outerContainer
	}
	return v, nil
}
