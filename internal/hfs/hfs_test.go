package hfs

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// ---------- synthetic image generator ----------

type synthNode struct {
	parent  uint32
	name    []byte // MacRoman bytes
	isDir   bool
	cnid    uint32
	typ     string
	creator string
	flags   uint16
	data    []byte
	rsrc    []byte
	// fragments splits the data fork into this many allocation blocks,
	// placed non-contiguously, to exercise the extents overflow file.
	fragments int
	created   uint32
	modified  uint32
}

type built struct {
	img     []byte
	allocOf map[string][]extent // debug
}

const synthDate = 2000000000 // seconds since 1904

func macName(s string) []byte { return []byte(s) }

// buildImage creates a raw HFS image.
func buildImage(volName string, nodes []synthNode) []byte {
	const abSize = 512
	const alBlSt = 4 // boot (2) + MDB (1) + bitmap (1)

	// Assign allocation blocks.
	nextAB := uint32(0)
	alloc := func(n int) uint32 {
		s := nextAB
		nextAB += uint32(n)
		return s
	}

	type placed struct {
		n       synthNode
		dataExt []extent
		rsrcExt []extent
		dataAB  []uint32
	}
	var files []placed
	content := map[uint32][]byte{}

	for _, n := range nodes {
		p := placed{n: n}
		if !n.isDir {
			if n.fragments > 1 {
				per := (len(n.data) + n.fragments - 1) / n.fragments
				for i := 0; i < n.fragments; i++ {
					ab := alloc(1)
					alloc(1) // gap so extents are not contiguous
					chunk := n.data[i*per:]
					if len(chunk) > per {
						chunk = chunk[:per]
					}
					buf := make([]byte, abSize)
					copy(buf, chunk)
					content[ab] = buf
					p.dataAB = append(p.dataAB, ab)
				}
				for _, ab := range p.dataAB {
					p.dataExt = append(p.dataExt, extent{uint16(ab), 1})
				}
			} else if len(n.data) > 0 {
				cnt := (len(n.data) + abSize - 1) / abSize
				ab := alloc(cnt)
				for i := 0; i < cnt; i++ {
					buf := make([]byte, abSize)
					copy(buf, n.data[i*abSize:])
					content[ab] = buf
				}
				p.dataExt = []extent{{uint16(ab), uint16(cnt)}}
			}
			if len(n.rsrc) > 0 {
				cnt := (len(n.rsrc) + abSize - 1) / abSize
				ab := alloc(cnt)
				for i := 0; i < cnt; i++ {
					buf := make([]byte, abSize)
					copy(buf, n.rsrc[i*abSize:])
					content[ab] = buf
				}
				p.rsrcExt = []extent{{uint16(ab), uint16(cnt)}}
			}
		}
		files = append(files, p)
	}

	// Catalog records.
	type crec struct {
		key  []byte
		data []byte
	}
	catKey := func(parent uint32, name []byte) []byte {
		k := []byte{0, 0, 0, 0, 0, 0, byte(len(name))}
		k[0] = byte(6 + len(name))
		binary.BigEndian.PutUint32(k[2:6], parent)
		k = append(k, name...)
		return k
	}
	var recs []crec
	// root folder record, parent 1
	rootRec := make([]byte, 70)
	rootRec[0] = cdrDir
	binary.BigEndian.PutUint32(rootRec[6:10], rootCNID)
	recs = append(recs, crec{catKey(1, macName(volName)), rootRec})

	var overflow []crec
	for _, p := range files {
		n := p.n
		if n.isDir {
			d := make([]byte, 70)
			d[0] = cdrDir
			binary.BigEndian.PutUint32(d[6:10], n.cnid)
			binary.BigEndian.PutUint32(d[10:14], synthDate)
			binary.BigEndian.PutUint32(d[14:18], synthDate+60)
			recs = append(recs, crec{catKey(n.parent, n.name), d})
			continue
		}
		f := make([]byte, 102)
		f[0] = cdrFile
		copy(f[4:8], pad4(n.typ))
		copy(f[8:12], pad4(n.creator))
		binary.BigEndian.PutUint16(f[12:14], n.flags)
		binary.BigEndian.PutUint32(f[20:24], n.cnid)
		binary.BigEndian.PutUint32(f[26:30], uint32(len(n.data)))
		binary.BigEndian.PutUint32(f[30:34], uint32(physLen(p.dataExt, abSize)))
		binary.BigEndian.PutUint32(f[36:40], uint32(len(n.rsrc)))
		binary.BigEndian.PutUint32(f[40:44], uint32(physLen(p.rsrcExt, abSize)))
		binary.BigEndian.PutUint32(f[44:48], synthDate)
		binary.BigEndian.PutUint32(f[48:52], synthDate+120)
		for i := 0; i < len(p.dataExt) && i < 3; i++ {
			binary.BigEndian.PutUint16(f[74+i*4:], p.dataExt[i].start)
			binary.BigEndian.PutUint16(f[76+i*4:], p.dataExt[i].count)
		}
		for i := 0; i < len(p.rsrcExt) && i < 3; i++ {
			binary.BigEndian.PutUint16(f[86+i*4:], p.rsrcExt[i].start)
			binary.BigEndian.PutUint16(f[88+i*4:], p.rsrcExt[i].count)
		}
		recs = append(recs, crec{catKey(n.parent, n.name), f})
		if len(p.dataExt) > 3 {
			// overflow records of up to 3 extents, keyed by starting logical block
			rest := p.dataExt[3:]
			fabn := uint16(extentBlocks(p.dataExt[:3]))
			for len(rest) > 0 {
				chunk := rest
				if len(chunk) > 3 {
					chunk = chunk[:3]
				}
				k := []byte{7, forkData, 0, 0, 0, 0, 0, 0}
				binary.BigEndian.PutUint32(k[2:6], n.cnid)
				binary.BigEndian.PutUint16(k[6:8], fabn)
				d := make([]byte, 12)
				for i, e := range chunk {
					binary.BigEndian.PutUint16(d[i*4:], e.start)
					binary.BigEndian.PutUint16(d[i*4+2:], e.count)
					fabn += e.count
				}
				overflow = append(overflow, crec{k, d})
				rest = rest[len(chunk):]
			}
		}
	}

	// Build B-trees: node 0 header, node 1 index if needed, leaves.
	buildTree := func(records []crec) [][]byte {
		// pack leaf records
		var leaves [][]crec
		var cur []crec
		used := 14 + 2
		for _, r := range records {
			sz := recSize(r.key, r.data)
			if used+sz+2 > abSize && len(cur) > 0 {
				leaves = append(leaves, cur)
				cur = nil
				used = 14 + 2
			}
			cur = append(cur, r)
			used += sz + 2
		}
		if len(cur) > 0 {
			leaves = append(leaves, cur)
		}
		if len(leaves) == 0 {
			leaves = append(leaves, nil)
		}
		var nodes [][]byte
		header := make([]byte, abSize)
		nodes = append(nodes, header)
		leafStart := uint32(1)
		var index []byte
		if len(leaves) > 1 {
			index = make([]byte, abSize)
			nodes = append(nodes, index)
			leafStart = 2
		}
		for _, lf := range leaves {
			node := make([]byte, abSize)
			var rs [][]byte
			for _, r := range lf {
				rs = append(rs, packRecord(r.key, r.data))
			}
			writeNode(node, rs)
			nodes = append(nodes, node)
		}
		// leaf descriptors and links
		for i := 0; i < len(leaves); i++ {
			node := nodes[int(leafStart)+i]
			num := leafStart + uint32(i)
			var next, prev uint32
			if i+1 < len(leaves) {
				next = num + 1
			}
			if i > 0 {
				prev = num - 1
			}
			binary.BigEndian.PutUint32(node[0:4], next)
			binary.BigEndian.PutUint32(node[4:8], prev)
			node[8] = nodeLeaf
			node[9] = 1
		}
		root := leafStart
		depth := uint16(1)
		if index != nil {
			root = 1
			depth = 2
			var rs [][]byte
			for i, lf := range leaves {
				var key []byte
				if len(lf) > 0 {
					key = lf[0].key
				} else {
					key = []byte{0}
				}
				child := make([]byte, 4)
				binary.BigEndian.PutUint32(child, leafStart+uint32(i))
				rs = append(rs, packRecord(key, child))
			}
			writeNode(index, rs)
			index[8] = nodeIndex
			index[9] = 2
		}
		// header node
		header[8] = nodeHeader
		header[9] = 0
		h := make([]byte, 106)
		binary.BigEndian.PutUint16(h[0:2], depth)
		binary.BigEndian.PutUint32(h[2:6], root)
		var leafCount uint32
		for _, lf := range leaves {
			leafCount += uint32(len(lf))
		}
		binary.BigEndian.PutUint32(h[6:10], leafCount)
		binary.BigEndian.PutUint32(h[10:14], leafStart)
		binary.BigEndian.PutUint32(h[14:18], leafStart+uint32(len(leaves))-1)
		binary.BigEndian.PutUint16(h[18:20], abSize)
		binary.BigEndian.PutUint16(h[20:22], 37)
		binary.BigEndian.PutUint32(h[22:26], uint32(len(nodes)))
		mapRec := make([]byte, 256)
		writeNode(header, [][]byte{h, make([]byte, 128), mapRec})
		header[8] = nodeHeader
		return nodes
	}

	extNodes := buildTree(overflow)
	catNodes := buildTree(recs)

	extAB := alloc(len(extNodes))
	catAB := alloc(len(catNodes))
	for i, n := range extNodes {
		content[extAB+uint32(i)] = n
	}
	for i, n := range catNodes {
		content[catAB+uint32(i)] = n
	}

	totalAB := nextAB
	img := make([]byte, alBlSt*512+int(totalAB)*abSize+1024) // + alternate MDB area
	mdb := img[1024:1536]
	binary.BigEndian.PutUint16(mdb[0:2], sigHFS)
	binary.BigEndian.PutUint32(mdb[2:6], synthDate)
	binary.BigEndian.PutUint32(mdb[6:10], synthDate+3600)
	binary.BigEndian.PutUint16(mdb[14:16], 3) // bitmap start
	binary.BigEndian.PutUint16(mdb[18:20], uint16(totalAB))
	binary.BigEndian.PutUint32(mdb[20:24], abSize)
	binary.BigEndian.PutUint16(mdb[28:30], alBlSt)
	binary.BigEndian.PutUint32(mdb[30:34], 100)
	mdb[36] = byte(len(volName))
	copy(mdb[37:], volName)
	binary.BigEndian.PutUint32(mdb[130:134], uint32(len(extNodes)*abSize))
	binary.BigEndian.PutUint16(mdb[134:136], uint16(extAB))
	binary.BigEndian.PutUint16(mdb[136:138], uint16(len(extNodes)))
	binary.BigEndian.PutUint32(mdb[146:150], uint32(len(catNodes)*abSize))
	binary.BigEndian.PutUint16(mdb[150:152], uint16(catAB))
	binary.BigEndian.PutUint16(mdb[152:154], uint16(len(catNodes)))

	for ab, b := range content {
		off := alBlSt*512 + int(ab)*abSize
		copy(img[off:], b)
	}
	return img
}

func physLen(exts []extent, ab uint32) int {
	return int(extentBlocks(exts) * ab)
}

func pad4(s string) []byte {
	b := []byte("    ")
	copy(b, s)
	return b
}

func recSize(key, data []byte) int {
	n := len(key)
	if n%2 == 1 {
		n++
	}
	return n + len(data)
}

func packRecord(key, data []byte) []byte {
	out := append([]byte(nil), key...)
	if len(out)%2 == 1 {
		out = append(out, 0)
	}
	return append(out, data...)
}

func writeNode(node []byte, recs [][]byte) {
	off := 14
	offs := []int{off}
	for _, r := range recs {
		copy(node[off:], r)
		off += len(r)
		offs = append(offs, off)
	}
	binary.BigEndian.PutUint16(node[10:12], uint16(len(recs)))
	ns := len(node)
	for i, o := range offs {
		p := ns - 2*(i+1)
		binary.BigEndian.PutUint16(node[p:p+2], uint16(o))
	}
}

func wrapDiskCopy(img []byte) []byte {
	h := make([]byte, 84)
	name := "Synthetic"
	h[0] = byte(len(name))
	copy(h[1:], name)
	binary.BigEndian.PutUint32(h[64:68], uint32(len(img)))
	binary.BigEndian.PutUint16(h[82:84], 0x0100)
	return append(h, img...)
}

func wrapAPM(img []byte) []byte {
	const partStart = 64
	out := make([]byte, partStart*512+len(img))
	binary.BigEndian.PutUint16(out[0:2], sigDD)
	binary.BigEndian.PutUint16(out[2:4], 512)
	binary.BigEndian.PutUint32(out[4:8], uint32(len(out)/512))
	// entry 1: partition map
	pm := out[512:1024]
	binary.BigEndian.PutUint16(pm[0:2], sigPM)
	binary.BigEndian.PutUint32(pm[4:8], 2)
	binary.BigEndian.PutUint32(pm[8:12], 1)
	binary.BigEndian.PutUint32(pm[12:16], 63)
	copy(pm[48:80], "Apple_partition_map")
	// entry 2: HFS
	pm = out[1024:1536]
	binary.BigEndian.PutUint16(pm[0:2], sigPM)
	binary.BigEndian.PutUint32(pm[4:8], 2)
	binary.BigEndian.PutUint32(pm[8:12], partStart)
	binary.BigEndian.PutUint32(pm[12:16], uint32(len(img)/512))
	copy(pm[48:80], "Apple_HFS")
	copy(out[partStart*512:], img)
	return out
}

func sampleNodes() []synthNode {
	big := make([]byte, 4*512)
	for i := range big {
		big[i] = byte(i*7 + i/512)
	}
	return []synthNode{
		{parent: 2, name: macName("Apps"), isDir: true, cnid: 16},
		{parent: 16, name: macName("Docs"), isDir: true, cnid: 17},
		{parent: 2, name: macName("Read Me"), cnid: 18, typ: "TEXT", creator: "ttxt", flags: 0x2000,
			data: []byte("Hello from a Classic Mac\r"), rsrc: bytes.Repeat([]byte{0x00, 0x01, 0x90, 0xff}, 40)},
		{parent: 17, name: macName("Letter"), cnid: 19, typ: "WDBN", creator: "MSWD", flags: 0x0100,
			data: []byte("Dear Paul,\r"), rsrc: []byte("resource-fork-of-letter")},
		{parent: 16, name: []byte{'C', 'a', 'f', 0x8E}, cnid: 20, typ: "APPL", creator: "CraZ", flags: 0,
			data: []byte("cafe data"), rsrc: []byte("cafe rsrc")},
		{parent: 2, name: macName("Big Frag"), cnid: 21, typ: "DATA", creator: "TEST", flags: 0x4000,
			data: big, fragments: 4, rsrc: []byte("frag rsrc")},
		{parent: 2, name: macName("a/b"), cnid: 22, typ: "TEXT", creator: "ttxt", data: []byte("slash")},
		{parent: 2, name: macName(".."), cnid: 23, typ: "TEXT", creator: "ttxt", data: []byte("dotdot")},
	}
}

func openBytes(t *testing.T, img []byte) *Volume {
	t.Helper()
	v, err := OpenReader(bytes.NewReader(img), int64(len(img)))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return v
}

func findEntry(t *testing.T, v *Volume, path string) Entry {
	t.Helper()
	for _, e := range v.List() {
		if e.Path == path {
			return e
		}
	}
	t.Fatalf("entry %q not found; have %v", path, paths(v))
	return Entry{}
}

func paths(v *Volume) []string {
	var out []string
	for _, e := range v.List() {
		out = append(out, e.Path)
	}
	return out
}

func checkVolume(t *testing.T, v *Volume, container string) {
	t.Helper()
	info := v.Info()
	if info.Container != container {
		t.Errorf("container = %q, want %q", info.Container, container)
	}
	if info.VolumeName != "Synth Vol" {
		t.Errorf("volume name = %q", info.VolumeName)
	}
	wantCreated := hfsEpoch.Add(synthDate * time.Second)
	if !info.Created.Equal(wantCreated) {
		t.Errorf("created = %v, want %v", info.Created, wantCreated)
	}
	got := paths(v)
	if len(got) != 8 {
		t.Fatalf("entries = %v", got)
	}
	rm := findEntry(t, v, "Read Me")
	if rm.IsDir || rm.Type != "TEXT" || rm.Creator != "ttxt" || rm.Flags != 0x2000 {
		t.Errorf("Read Me = %+v", rm)
	}
	d, err := v.ReadFork(rm, false)
	if err != nil || string(d) != "Hello from a Classic Mac\r" {
		t.Errorf("Read Me data = %q, %v", d, err)
	}
	rs, err := v.ReadFork(rm, true)
	if err != nil || !bytes.Equal(rs, bytes.Repeat([]byte{0x00, 0x01, 0x90, 0xff}, 40)) {
		t.Errorf("Read Me rsrc len %d, %v", len(rs), err)
	}
	letter := findEntry(t, v, "Apps/Docs/Letter")
	if letter.Type != "WDBN" || letter.Creator != "MSWD" || letter.Flags != 0x0100 {
		t.Errorf("Letter = %+v", letter)
	}
	if d, err := v.ReadFork(letter, true); err != nil || string(d) != "resource-fork-of-letter" {
		t.Errorf("Letter rsrc = %q, %v", d, err)
	}
	cafe := findEntry(t, v, "Apps/Café")
	if cafe.Name != "Café" || cafe.Creator != "CraZ" {
		t.Errorf("cafe = %+v", cafe)
	}
	apps := findEntry(t, v, "Apps")
	if !apps.IsDir {
		t.Errorf("Apps should be a folder")
	}

	big := make([]byte, 4*512)
	for i := range big {
		big[i] = byte(i*7 + i/512)
	}
	frag := findEntry(t, v, "Big Frag")
	d, err = v.ReadFork(frag, false)
	if err != nil || !bytes.Equal(d, big) {
		t.Errorf("fragmented data fork mismatch: len %d err %v", len(d), err)
	}
	if d, err := v.ReadFork(frag, true); err != nil || string(d) != "frag rsrc" {
		t.Errorf("frag rsrc = %q %v", d, err)
	}
}

func TestRawImage(t *testing.T) {
	img := buildImage("Synth Vol", sampleNodes())
	checkVolume(t, openBytes(t, img), ContainerRaw)
}

func TestDiskCopy42(t *testing.T) {
	img := wrapDiskCopy(buildImage("Synth Vol", sampleNodes()))
	checkVolume(t, openBytes(t, img), ContainerDiskCopy)
}

func TestAPM(t *testing.T) {
	img := wrapAPM(buildImage("Synth Vol", sampleNodes()))
	checkVolume(t, openBytes(t, img), ContainerAPM)
}

func TestOpenFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "disk.img")
	if err := os.WriteFile(p, buildImage("Synth Vol", sampleNodes()), 0o644); err != nil {
		t.Fatal(err)
	}
	v, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	checkVolume(t, v, ContainerRaw)
}

func TestHFSPlusRejected(t *testing.T) {
	for _, sig := range []uint16{sigHFSP, sigHFSX} {
		img := buildImage("Synth Vol", sampleNodes())
		binary.BigEndian.PutUint16(img[1024:1026], sig)
		_, err := OpenReader(bytes.NewReader(img), int64(len(img)))
		if err == nil || !strings.Contains(err.Error(), "HFS+ volume detected; only Classic HFS (Mac OS Standard) is supported") {
			t.Errorf("sig %x: err = %v", sig, err)
		}
	}
	// Wrapped HFS+.
	img := buildImage("Synth Vol", sampleNodes())
	binary.BigEndian.PutUint16(img[1024+124:1024+126], sigHFSP)
	if _, err := OpenReader(bytes.NewReader(img), int64(len(img))); err == nil || !strings.Contains(err.Error(), "HFS+ volume detected") {
		t.Errorf("wrapped HFS+: err = %v", err)
	}
}

func TestNotHFS(t *testing.T) {
	img := make([]byte, 4096)
	if _, err := OpenReader(bytes.NewReader(img), int64(len(img))); err == nil {
		t.Fatal("expected error for empty image")
	}
}

func TestCorruptLeafLoop(t *testing.T) {
	img := buildImage("Synth Vol", sampleNodes())
	v := openBytes(t, img)
	// Make the catalog leaf chain loop by pointing the first leaf at itself.
	bt := v.catalog
	node, _ := bt.node(bt.leafHead)
	binary.BigEndian.PutUint32(node[0:4], bt.leafHead)
	// Re-walking must not hang; a self link is reported.
	done := make(chan error, 1)
	go func() {
		done <- bt.leaves(func(k, d []byte) error { return nil })
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("leaf walk hung on a loop")
	}
}

func TestSanitize(t *testing.T) {
	cases := map[string]string{
		"a/b":  "a_b",
		"..":   "__",
		".":    "_",
		"":     "_",
		"ok":   "ok",
		"x\\y": "x_y",
	}
	for in, want := range cases {
		if got := SanitizeComponent(in); got != want {
			t.Errorf("SanitizeComponent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExtract(t *testing.T) {
	img := buildImage("Synth Vol", sampleNodes())
	for _, backend := range []string{"appledouble", "xattr"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			if backend == "xattr" && !fork.XattrSupported(dir) {
				t.Skip("no xattr support")
			}
			src := filepath.Join(dir, "disk.img")
			if err := os.WriteFile(src, img, 0o644); err != nil {
				t.Fatal(err)
			}
			v, err := Open(src)
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			out := filepath.Join(dir, "out")
			res, err := v.Extract(out, backend, ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(res) != 8 {
				t.Fatalf("results = %d", len(res))
			}
			// Path traversal names stay inside out.
			if _, err := os.Stat(filepath.Join(out, "a_b")); err != nil {
				t.Errorf("sanitized a/b missing: %v", err)
			}
			if _, err := os.Stat(filepath.Join(out, "__")); err != nil {
				t.Errorf("sanitized .. missing: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "dotdot")); err == nil {
				t.Errorf("escaped output directory")
			}

			live := filepath.Join(out, "Read Me")
			data, err := os.ReadFile(live)
			if err != nil || string(data) != "Hello from a Classic Mac\r" {
				t.Fatalf("data fork = %q %v", data, err)
			}
			obj, err := fork.Load(live)
			if err != nil {
				t.Fatal(err)
			}
			if obj.Backend != backend {
				t.Errorf("backend = %s", obj.Backend)
			}
			if obj.Meta.FinderInfo.Type() != "TEXT" || obj.Meta.FinderInfo.Creator() != "ttxt" || obj.Meta.FinderInfo.Flags() != 0x2000 {
				t.Errorf("finder = %q %q %x", obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator(), obj.Meta.FinderInfo.Flags())
			}
			if !bytes.Equal(obj.Meta.ResourceFork, bytes.Repeat([]byte{0x00, 0x01, 0x90, 0xff}, 40)) {
				t.Errorf("resource fork differs (%d bytes)", len(obj.Meta.ResourceFork))
			}
			if !obj.Meta.HasDates || obj.Meta.Dates.Create != synthDate {
				t.Errorf("dates = %+v has=%v", obj.Meta.Dates, obj.Meta.HasDates)
			}

			letter := filepath.Join(out, "Apps", "Docs", "Letter")
			obj, err = fork.Load(letter)
			if err != nil {
				t.Fatal(err)
			}
			if obj.Meta.FinderInfo.Type() != "WDBN" || string(obj.Meta.ResourceFork) != "resource-fork-of-letter" {
				t.Errorf("letter meta = %+v", obj.Meta)
			}
			big := make([]byte, 4*512)
			for i := range big {
				big[i] = byte(i*7 + i/512)
			}
			got, err := os.ReadFile(filepath.Join(out, "Big Frag"))
			if err != nil || !bytes.Equal(got, big) {
				t.Errorf("fragmented extract mismatch %v", err)
			}
		})
	}
}

func TestExtractDryRun(t *testing.T) {
	v := openBytes(t, buildImage("Synth Vol", sampleNodes()))
	out := filepath.Join(t.TempDir(), "out")
	res, err := v.Extract(out, "appledouble", ExtractOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 8 {
		t.Fatalf("results %d", len(res))
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("dry run created output")
	}
}

// setMDBCounts writes the Master Directory Block count fields of a raw image.
func setMDBCounts(img []byte, rootFiles, rootDirs uint16, files, dirs uint32) {
	mdb := img[mdbOffset : mdbOffset+sectorSize]
	binary.BigEndian.PutUint16(mdb[12:14], rootFiles)
	binary.BigEndian.PutUint16(mdb[82:84], rootDirs)
	binary.BigEndian.PutUint32(mdb[84:88], files)
	binary.BigEndian.PutUint32(mdb[88:92], dirs)
}

func TestVolumeCountsFromCatalog(t *testing.T) {
	// sampleNodes: 6 files (Read Me, Letter, Café, Big Frag, a/b, ..) and
	// 2 folders (Apps, Apps/Docs). The root folder is not counted.
	const wantFiles, wantDirs = 6, 2
	raw := buildImage("Synth Vol", sampleNodes())
	for _, tc := range []struct {
		name      string
		img       []byte
		container string
	}{
		{"raw", raw, ContainerRaw},
		{"diskcopy42", wrapDiskCopy(raw), ContainerDiskCopy},
		{"apm", wrapAPM(raw), ContainerAPM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := openBytes(t, tc.img)
			info := v.Info()
			if info.Container != tc.container {
				t.Errorf("container = %q, want %q", info.Container, tc.container)
			}
			// The synthetic builder leaves the MDB count fields at zero.
			if v.mdbFileCount != 0 || v.mdbDirCount != 0 {
				t.Errorf("synthetic MDB counts = %d/%d, want 0/0", v.mdbFileCount, v.mdbDirCount)
			}
			if info.FileCount != wantFiles || info.FolderCount != wantDirs {
				t.Errorf("counts = files %d folders %d, want %d/%d", info.FileCount, info.FolderCount, wantFiles, wantDirs)
			}
			var files, dirs uint32
			for _, e := range v.List() {
				if e.IsDir {
					dirs++
				} else {
					files++
				}
			}
			if info.FileCount != files || info.FolderCount != dirs {
				t.Errorf("counts %d/%d do not match listing %d/%d", info.FileCount, info.FolderCount, files, dirs)
			}
		})
	}
}

func TestVolumeCountsMDBFieldsParsed(t *testing.T) {
	// A volume whose MDB records the totals, as Mac OS writes them.
	img := buildImage("Synth Vol", sampleNodes())
	setMDBCounts(img, 4, 1, 6, 2)
	v := openBytes(t, img)
	if v.mdbRootFiles != 4 || v.mdbRootDirs != 1 || v.mdbFileCount != 6 || v.mdbDirCount != 2 {
		t.Errorf("MDB fields = root files %d root dirs %d files %d dirs %d, want 4/1/6/2",
			v.mdbRootFiles, v.mdbRootDirs, v.mdbFileCount, v.mdbDirCount)
	}
	if info := v.Info(); info.FileCount != 6 || info.FolderCount != 2 {
		t.Errorf("counts = %d/%d, want 6/2", info.FileCount, info.FolderCount)
	}

	// A stale MDB total must not override what the catalog lists.
	stale := buildImage("Synth Vol", sampleNodes())
	setMDBCounts(stale, 0, 0, 99, 77)
	v = openBytes(t, stale)
	if v.mdbFileCount != 99 || v.mdbDirCount != 77 {
		t.Errorf("MDB fields = %d/%d, want 99/77", v.mdbFileCount, v.mdbDirCount)
	}
	if info := v.Info(); info.FileCount != 6 || info.FolderCount != 2 {
		t.Errorf("stale MDB counts = %d/%d, want catalog 6/2", info.FileCount, info.FolderCount)
	}
}

func TestVolumeCountsEmptyVolume(t *testing.T) {
	img := buildImage("Synth Vol", nil)
	setMDBCounts(img, 0, 0, 5, 3)
	v := openBytes(t, img)
	if info := v.Info(); info.FileCount != 0 || info.FolderCount != 0 {
		t.Errorf("empty volume counts = %d/%d, want 0/0", info.FileCount, info.FolderCount)
	}
}
