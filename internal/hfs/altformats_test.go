package hfs

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// ---------------- MFS fixtures ----------------

type mfsFile struct {
	name       string
	typ, creat string
	flags      uint16
	data, rsrc []byte
}

// buildMFS makes a 400K-style MFS image. Files are laid out sequentially in
// allocation blocks; frag forces the second allocation block of the first
// fork to be placed non-contiguously.
func buildMFS(volName string, files []mfsFile) []byte {
	const (
		dirStart   = 4
		dirLen     = 12
		allocStart = 16
		numAlloc   = 391
		allocSize  = 1024
	)
	img := make([]byte, 800*512)
	mdb := img[1024:]
	binary.BigEndian.PutUint16(mdb[0:], sigMFS)
	binary.BigEndian.PutUint32(mdb[2:], 0xA0000000)
	binary.BigEndian.PutUint16(mdb[12:], uint16(len(files)))
	binary.BigEndian.PutUint16(mdb[14:], dirStart)
	binary.BigEndian.PutUint16(mdb[16:], dirLen)
	binary.BigEndian.PutUint16(mdb[18:], numAlloc)
	binary.BigEndian.PutUint32(mdb[20:], allocSize)
	binary.BigEndian.PutUint16(mdb[28:], allocStart)
	mdb[36] = byte(len(volName))
	copy(mdb[37:], volName)
	bmap := mdb[64:]
	setNext := func(ab uint32, val uint16) {
		i := ab - 2
		off := int(i/2) * 3
		if i%2 == 0 {
			bmap[off] = byte(val >> 4)
			bmap[off+1] = (bmap[off+1] & 0x0F) | byte(val<<4)
		} else {
			bmap[off+1] = (bmap[off+1] & 0xF0) | byte(val>>8)
			bmap[off+2] = byte(val)
		}
	}
	nextFree := uint32(2)
	place := func(data []byte) uint16 {
		if len(data) == 0 {
			return 0
		}
		n := (len(data) + allocSize - 1) / allocSize
		first := nextFree
		for k := 0; k < n; k++ {
			ab := nextFree
			nextFree++
			off := allocStart*512 + int(ab-2)*allocSize
			end := (k + 1) * allocSize
			if end > len(data) {
				end = len(data)
			}
			copy(img[off:], data[k*allocSize:end])
			if k == n-1 {
				setNext(ab, 1)
			} else {
				setNext(ab, uint16(ab+1))
			}
		}
		return uint16(first)
	}
	dir := img[dirStart*512:]
	blk, off := 0, 0
	for i, f := range files {
		entryLen := 51 + len(f.name)
		if entryLen%2 == 1 {
			entryLen++
		}
		if off+entryLen > 512 {
			blk++
			off = 0
		}
		e := dir[blk*512+off:]
		e[0] = 0x80
		copy(e[2:], f.typ)
		copy(e[6:], f.creat)
		binary.BigEndian.PutUint16(e[10:], f.flags)
		binary.BigEndian.PutUint32(e[18:], uint32(i+1))
		binary.BigEndian.PutUint16(e[22:], place(f.data))
		binary.BigEndian.PutUint32(e[24:], uint32(len(f.data)))
		binary.BigEndian.PutUint16(e[32:], place(f.rsrc))
		binary.BigEndian.PutUint32(e[34:], uint32(len(f.rsrc)))
		binary.BigEndian.PutUint32(e[42:], 0xA0000100)
		binary.BigEndian.PutUint32(e[46:], 0xA0000200)
		e[50] = byte(len(f.name))
		copy(e[51:], f.name)
		off += entryLen
	}
	return img
}

func openAltBytes(t *testing.T, name string, b []byte) *Volume {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	v, err := Open(p)
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	t.Cleanup(func() { v.Close() })
	return v
}

func TestMFSListAndExtract(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789abcdef"), 200) // 3200 bytes, 4 blocks
	rsrc := append([]byte{0, 0, 1, 0}, bytes.Repeat([]byte{0xAB}, 1500)...)
	img := buildMFS("Old Floppy", []mfsFile{
		{name: "Read Me", typ: "TEXT", creat: "MACA", flags: 0x2000, data: []byte("hello mfs"), rsrc: rsrc},
		{name: "Big/File", typ: "APPL", creat: "TEST", data: big},
		{name: "Empty", typ: "????", creat: "????"},
	})
	v := openAltBytes(t, "floppy.dsk", img)
	info := v.Info()
	if info.Filesystem != FilesystemMFS || info.VolumeName != "Old Floppy" {
		t.Fatalf("info = %+v", info)
	}
	list := v.List()
	if len(list) != 3 || info.FileCount != 3 {
		t.Fatalf("list = %d entries, count %d", len(list), info.FileCount)
	}
	byName := map[string]Entry{}
	for _, e := range list {
		byName[e.Name] = e
	}
	rm := byName["Read Me"]
	if rm.Type != "TEXT" || rm.Creator != "MACA" || rm.Flags != 0x2000 || rm.DataSize != 9 || rm.RsrcSize != int64(len(rsrc)) {
		t.Fatalf("Read Me = %+v", rm)
	}
	if d, _ := v.ReadFork(rm, false); string(d) != "hello mfs" {
		t.Fatalf("data fork = %q", d)
	}
	if r, err := v.ReadFork(rm, true); err != nil || !bytes.Equal(r, rsrc) {
		t.Fatalf("resource fork mismatch: %v", err)
	}
	if d, err := v.ReadFork(byName["Big/File"], false); err != nil || !bytes.Equal(d, big) {
		t.Fatalf("big file mismatch: %v", err)
	}

	out := t.TempDir()
	res, err := v.Extract(out, fork.StyleDotUnderscore, ExtractOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 {
		t.Fatalf("extracted %d", len(res))
	}
	if _, err := os.Stat(filepath.Join(out, "Big_File")); err != nil {
		t.Fatalf("sanitized name missing: %v", err)
	}
	sc := filepath.Join(out, "._Read Me")
	ad, err := fork.ReadSidecar(sc)
	if err != nil {
		t.Fatalf("sidecar: %v", err)
	}
	rf, _ := ad.Get(fork.IDResourceFork)
	if !bytes.Equal(rf, rsrc) {
		t.Fatalf("sidecar resource fork differs")
	}
	fi, _ := ad.Get(fork.IDFinderInfo)
	if len(fi) < 8 || string(fi[0:8]) != "TEXTMACA" {
		t.Fatalf("sidecar finder info %q", fi)
	}
}

func TestMFSDiskCopy42(t *testing.T) {
	img := buildMFS("DC", []mfsFile{{name: "A", typ: "TEXT", creat: "ttxt", data: []byte("abc")}})
	hdr := make([]byte, 84)
	hdr[0] = 2
	copy(hdr[1:], "DC")
	binary.BigEndian.PutUint32(hdr[64:], uint32(len(img)))
	binary.BigEndian.PutUint16(hdr[82:], 0x0100)
	v := openAltBytes(t, "floppy.image", append(hdr, img...))
	if v.Info().Filesystem != FilesystemMFS || v.Info().Container != ContainerDiskCopy {
		t.Fatalf("info = %+v", v.Info())
	}
	if l := v.List(); len(l) != 1 || l[0].Name != "A" {
		t.Fatalf("list = %+v", l)
	}
}

func TestMFSCorruptChain(t *testing.T) {
	img := buildMFS("Bad", []mfsFile{{name: "A", typ: "TEXT", creat: "ttxt", data: bytes.Repeat([]byte("x"), 3000)}})
	// Point allocation block 2 at itself.
	bmap := img[1024+64:]
	bmap[0] = 0x00
	bmap[1] = (bmap[1] & 0x0F) | 0x20
	p := filepath.Join(t.TempDir(), "bad.dsk")
	os.WriteFile(p, img, 0o644)
	if v, err := Open(p); err == nil {
		v.Close()
		t.Fatal("expected error for looping chain")
	}
}

// ---------------- ISO 9660 fixtures ----------------

type isoFile struct {
	name       string // ISO identifier, e.g. "README.;1"
	joliet     string
	data, rsrc []byte
	hasRsrc    bool
	typ, creat string
	flags      uint16
	apple      string // "AA", "BA", or ""
	dir        []*isoFile
	isDir      bool
	xa         bool
}

type isoBuilder struct {
	img    []byte
	next   int64 // next free sector
	joliet bool
}

func (b *isoBuilder) alloc(n int64) int64 {
	s := b.next
	b.next += n
	need := int(b.next * isoSector)
	if len(b.img) < need {
		b.img = append(b.img, make([]byte, need-len(b.img))...)
	}
	return s
}

func isoSU(f *isoFile) []byte {
	var su []byte
	if f.xa {
		su = append(su, make([]byte, 14)...)
	}
	switch f.apple {
	case "AA":
		su = append(su, 'A', 'A', 14, 2)
		su = append(su, f.typ...)
		su = append(su, f.creat...)
		su = binary.BigEndian.AppendUint16(su, f.flags)
	case "BA":
		su = append(su, 'B', 'A', 6)
		su = append(su, f.typ...)
		su = append(su, f.creat...)
		su = binary.BigEndian.AppendUint16(su, f.flags)
		su = append(su, 0) // pad to even
	}
	return su
}

func isoDirRecord(extent int64, length int64, flags byte, name []byte, su []byte) []byte {
	n := len(name)
	l := 33 + n
	if n%2 == 0 {
		l++
	}
	l += len(su)
	if l%2 == 1 {
		l++
	}
	r := make([]byte, l)
	r[0] = byte(l)
	binary.LittleEndian.PutUint32(r[2:], uint32(extent))
	binary.BigEndian.PutUint32(r[6:], uint32(extent))
	binary.LittleEndian.PutUint32(r[10:], uint32(length))
	binary.BigEndian.PutUint32(r[14:], uint32(length))
	copy(r[18:], []byte{96, 5, 6, 7, 8, 9, 0})
	r[25] = flags
	r[28] = 1
	r[31] = 1
	r[32] = byte(n)
	copy(r[33:], name)
	suOff := 33 + n
	if n%2 == 0 {
		suOff++
	}
	copy(r[suOff:], su)
	return r
}

func (b *isoBuilder) writeFile(data []byte) (int64, int64) {
	n := int64((len(data) + isoSector - 1) / isoSector)
	if n == 0 {
		n = 1
	}
	s := b.alloc(n)
	copy(b.img[s*isoSector:], data)
	return s, int64(len(data))
}

func jolietName(s string) []byte {
	var out []byte
	for _, r := range s {
		out = binary.BigEndian.AppendUint16(out, uint16(r))
	}
	return out
}

// writeDir lays out a directory and returns its extent and byte length.
func (b *isoBuilder) writeDir(children []*isoFile, self, parent int64, selfLen, parentLen int64) (int64, int64) {
	type placed struct {
		f         *isoFile
		ext, ln   int64
		rext, rln int64
		dext, dln int64
		isDir     bool
	}
	var ps []placed
	for _, c := range children {
		p := placed{f: c, isDir: c.isDir}
		if c.isDir {
			ps = append(ps, p)
			continue
		}
		p.ext, p.ln = b.writeFile(c.data)
		if c.hasRsrc {
			p.rext, p.rln = b.writeFile(c.rsrc)
		}
		ps = append(ps, p)
	}
	// reserve directory sectors later; first compute records
	build := func(extent int64) []byte {
		var recs []byte
		recs = append(recs, isoDirRecord(self, selfLen, 2, []byte{0}, nil)...)
		recs = append(recs, isoDirRecord(parent, parentLen, 2, []byte{1}, nil)...)
		for _, p := range ps {
			nm := []byte(p.f.name)
			if b.joliet {
				nm = jolietName(p.f.joliet)
			}
			if p.isDir {
				recs = append(recs, isoDirRecord(p.dext, p.dln, 2, nm, nil)...)
				continue
			}
			if p.f.hasRsrc {
				recs = append(recs, isoDirRecord(p.rext, p.rln, 0x04, nm, nil)...)
			}
			recs = append(recs, isoDirRecord(p.ext, p.ln, 0, nm, isoSU(p.f))...)
		}
		_ = extent
		return recs
	}
	// directories are written after children; compute size first
	size := len(build(0))
	secs := int64((size + isoSector - 1) / isoSector)
	self2 := b.alloc(secs)
	// write subdirectories now (their extents must be known before records)
	for i := range ps {
		if ps[i].isDir {
			ps[i].dext, ps[i].dln = b.writeDir(ps[i].f.dir, 0, self2, 0, secs*isoSector)
		}
	}
	recs := build(self2)
	copy(b.img[self2*isoSector:], recs)
	// fix self/parent records: self extent is self2
	fix := func(off int, ext, ln int64) {
		binary.LittleEndian.PutUint32(b.img[off+2:], uint32(ext))
		binary.BigEndian.PutUint32(b.img[off+6:], uint32(ext))
		binary.LittleEndian.PutUint32(b.img[off+10:], uint32(ln))
		binary.BigEndian.PutUint32(b.img[off+14:], uint32(ln))
	}
	fix(int(self2*isoSector), self2, secs*isoSector)
	if parent == 0 {
		fix(int(self2*isoSector)+int(b.img[self2*isoSector]), self2, secs*isoSector)
	}
	return self2, secs * isoSector
}

func buildISO(files []*isoFile, joliet bool, volume string) []byte {
	b := &isoBuilder{next: 18}
	b.alloc(0)
	rootExt, rootLen := b.writeDir(files, 0, 0, 0, 0)
	total := b.next
	img := b.img
	if int64(len(img)) < total*isoSector {
		img = append(img, make([]byte, total*isoSector-int64(len(img)))...)
	}
	pvd := img[16*isoSector:]
	pvd[0] = 1
	copy(pvd[1:], "CD001")
	pvd[6] = 1
	copy(pvd[8:], "APPLE COMPUTER, INC., TYPE: 0002")
	id := make([]byte, 32)
	for i := range id {
		id[i] = ' '
	}
	copy(id, volume)
	copy(pvd[40:], id)
	binary.LittleEndian.PutUint32(pvd[80:], uint32(total))
	copy(pvd[156:], isoDirRecord(rootExt, rootLen, 2, []byte{0}, nil))
	term := 17
	if joliet {
		jb := &isoBuilder{next: total, joliet: true}
		jb.img = img
		jrExt, jrLen := jb.writeDir(files, 0, 0, 0, 0)
		img = jb.img
		total = jb.next
		svd := img[17*isoSector:]
		svd[0] = 2
		copy(svd[1:], "CD001")
		svd[6] = 1
		copy(svd[88:], "%/E")
		jid := make([]byte, 32)
		for i := 0; i < 32; i += 2 {
			jid[i+1] = ' '
		}
		copy(jid, jolietName(volume))
		copy(svd[40:], jid)
		copy(svd[156:], isoDirRecord(jrExt, jrLen, 2, []byte{0}, nil))
		term = 18
		binary.LittleEndian.PutUint32(img[16*isoSector+80:], uint32(total))
	}
	need := (term + 1) * isoSector
	if len(img) < need {
		img = append(img, make([]byte, need-len(img))...)
	}
	t := img[term*isoSector:]
	t[0] = 255
	copy(t[1:], "CD001")
	t[6] = 1
	return img
}

func TestISOAppleExtensions(t *testing.T) {
	rsrc := bytes.Repeat([]byte{0x5A}, 3000)
	files := []*isoFile{
		{name: "README.;1", data: []byte("hello iso"), rsrc: rsrc, hasRsrc: true, typ: "TEXT", creat: "ttxt", flags: 0x4000, apple: "AA"},
		{name: "OLD.;1", data: []byte("ba"), typ: "APPL", creat: "OLD!", apple: "BA"},
		{name: "PLAIN.TXT;1", data: []byte("plain")},
		{name: "XADOC.;1", data: []byte("xa"), typ: "PICT", creat: "ogle", apple: "AA", xa: true},
		{name: "FOLDER", isDir: true, dir: []*isoFile{
			{name: "INNER.;1", data: []byte("inner"), rsrc: []byte("rsrc-inner"), hasRsrc: true, typ: "PDF ", creat: "CARO", apple: "AA"},
		}},
	}
	img := buildISO(files, false, "MAC CD")
	v := openAltBytes(t, "mac.iso", img)
	info := v.Info()
	if info.Filesystem != FilesystemISO || info.VolumeName != "MAC CD" || info.Container != ContainerISO {
		t.Fatalf("info = %+v", info)
	}
	got := map[string]Entry{}
	for _, e := range v.List() {
		got[e.Path] = e
	}
	if len(got) != 6 {
		t.Fatalf("entries: %v", keys(got))
	}
	rm := got["README"]
	if rm.Type != "TEXT" || rm.Creator != "ttxt" || rm.Flags != 0x4000 || rm.RsrcSize != int64(len(rsrc)) || rm.DataSize != 9 {
		t.Fatalf("README = %+v", rm)
	}
	if r, err := v.ReadFork(rm, true); err != nil || !bytes.Equal(r, rsrc) {
		t.Fatalf("rsrc: %v", err)
	}
	if o := got["OLD"]; o.Type != "APPL" || o.Creator != "OLD!" {
		t.Fatalf("BA entry = %+v", o)
	}
	if p := got["PLAIN.TXT"]; p.Type != "TEXT" || p.Creator != "hscd" {
		t.Fatalf("plain = %+v", p)
	}
	if x := got["XADOC"]; x.Type != "PICT" || x.Creator != "ogle" {
		t.Fatalf("xa = %+v", x)
	}
	in, ok := got["FOLDER/INNER"]
	if !ok || in.Type != "PDF " {
		t.Fatalf("inner = %+v ok=%v", in, ok)
	}
	if d, _ := v.ReadFork(in, true); string(d) != "rsrc-inner" {
		t.Fatalf("inner rsrc = %q", d)
	}
	if !got["FOLDER"].IsDir {
		t.Fatal("FOLDER not a dir")
	}

	out := t.TempDir()
	if _, err := v.Extract(out, fork.StyleDotUnderscore, ExtractOptions{}); err != nil {
		t.Fatal(err)
	}
	ad, err := fork.ReadSidecar(filepath.Join(out, "._README"))
	if err != nil {
		t.Fatal(err)
	}
	rf, _ := ad.Get(fork.IDResourceFork)
	if !bytes.Equal(rf, rsrc) {
		t.Fatal("extracted resource fork differs")
	}
}

func keys(m map[string]Entry) []string {
	var k []string
	for s := range m {
		k = append(k, s)
	}
	return k
}

func TestISOJolietNames(t *testing.T) {
	files := []*isoFile{
		{name: "READ_ME.TXT;1", joliet: "Read Me.txt", data: []byte("j"), typ: "TEXT", creat: "ttxt", apple: "AA"},
		{name: "FOLDER", joliet: "My Folder", isDir: true, dir: []*isoFile{
			{name: "A.;1", joliet: "Café", data: []byte("c"), rsrc: []byte("r"), hasRsrc: true, typ: "TEXT", creat: "ttxt", apple: "AA"},
		}},
	}
	img := buildISO(files, true, "Joliet CD")
	v := openAltBytes(t, "joliet.iso", img)
	if v.Info().VolumeName != "Joliet CD" {
		t.Fatalf("volume %q", v.Info().VolumeName)
	}
	got := map[string]Entry{}
	for _, e := range v.List() {
		got[e.Path] = e
	}
	if _, ok := got["Read Me.txt"]; !ok {
		t.Fatalf("joliet names missing: %v", keys(got))
	}
	e, ok := got["My Folder/Café"]
	if !ok || e.RsrcSize != 1 || e.Type != "TEXT" {
		t.Fatalf("nested joliet: %+v ok=%v (%v)", e, ok, keys(got))
	}
}

func TestISORaw2352(t *testing.T) {
	files := []*isoFile{{name: "README.;1", data: bytes.Repeat([]byte("raw"), 1500), typ: "TEXT", creat: "ttxt", apple: "AA"}}
	img := buildISO(files, false, "RAW")
	var raw []byte
	for off := 0; off < len(img); off += isoSector {
		sec := make([]byte, 2352)
		sec[0] = 0
		for i := 1; i < 11; i++ {
			sec[i] = 0xFF
		}
		sec[15] = 1
		copy(sec[16:], img[off:off+isoSector])
		raw = append(raw, sec...)
	}
	v := openAltBytes(t, "raw.bin", raw)
	l := v.List()
	if len(l) != 1 {
		t.Fatalf("list %+v", l)
	}
	d, err := v.ReadFork(l[0], false)
	if err != nil || !bytes.Equal(d, files[0].data) {
		t.Fatalf("raw data mismatch: %v %d", err, len(d))
	}
}

func TestISONotConfusedWithHFS(t *testing.T) {
	// A plain text file must still be rejected.
	p := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(p, bytes.Repeat([]byte("hello "), 1000), 0o644)
	if v, err := Open(p); err == nil {
		v.Close()
		t.Fatal("expected error")
	}
}
