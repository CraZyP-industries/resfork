package apple2

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// makeSynthProDOS builds a valid synthetic ProDOS disk image in ProDOS block
// order containing:
// - README (TXT $04/$0000, seedling, high-bit ASCII with CR line endings)
// - HELLO.BIN (BIN $06/$2000, sapling > 512 bytes, with creation & mod dates)
// - FORKED (S16 $B3/$DB00, GS/OS extended storage $05 with both data + resource forks)
// - SUBDIR/NESTED (TXT $04/$0000, inside a subdirectory)
func makeSynthProDOS(totalBlocks int) []byte {
	img := make([]byte, totalBlocks*BlockSize)
	putBlock := func(b int, data []byte) {
		copy(img[b*BlockSize:(b+1)*BlockSize], data)
	}

	// Block 2: Volume Directory Header
	vd := make([]byte, BlockSize)
	volName := "TESTVOL"
	vd[4] = (prodosStorageVolHdr << 4) | byte(len(volName))
	copy(vd[5:], volName)
	cr := fork.EncodeProDOSDate(time.Date(1986, 9, 15, 10, 30, 0, 0, time.UTC))
	copy(vd[0x1C:0x20], cr[:])
	vd[0x22] = 0xC3 // access
	vd[0x23] = prodosEntryLen
	vd[0x24] = 13
	binary.LittleEndian.PutUint16(vd[0x25:0x27], 4) // file count
	binary.LittleEndian.PutUint16(vd[0x27:0x29], 6) // bitmap block
	binary.LittleEndian.PutUint16(vd[0x29:0x2B], uint16(totalBlocks))

	writeEntry := func(blk []byte, idx int, stType uint8, name string, ft uint8, key uint16, blocks uint16, eof int, access uint8, aux uint16, created, modified time.Time) {
		off := 4 + idx*prodosEntryLen
		blk[off] = (stType << 4) | byte(len(name))
		copy(blk[off+1:], name)
		blk[off+0x10] = ft
		binary.LittleEndian.PutUint16(blk[off+0x11:off+0x13], key)
		binary.LittleEndian.PutUint16(blk[off+0x13:off+0x15], blocks)
		blk[off+0x15] = byte(eof)
		blk[off+0x16] = byte(eof >> 8)
		blk[off+0x17] = byte(eof >> 16)
		cb := fork.EncodeProDOSDate(created)
		copy(blk[off+0x18:off+0x1C], cb[:])
		blk[off+0x1E] = access
		binary.LittleEndian.PutUint16(blk[off+0x1F:off+0x21], aux)
		mb := fork.EncodeProDOSDate(modified)
		copy(blk[off+0x21:off+0x25], mb[:])
	}

	tCr := time.Date(1987, 3, 20, 9, 15, 0, 0, time.UTC)
	tMd := time.Date(1991, 7, 4, 18, 45, 0, 0, time.UTC)

	// Entry 1: README (seedling at block 10)
	readmeData := []byte{
		'H' | 0x80, 'E' | 0x80, 'L' | 0x80, 'L' | 0x80, 'O' | 0x80, '\r' | 0x80,
		'W' | 0x80, 'O' | 0x80, 'R' | 0x80, 'L' | 0x80, 'D' | 0x80, '\r' | 0x80,
	}
	putBlock(10, readmeData)
	writeEntry(vd, 1, prodosStorageSeedling, "README", 0x04, 10, 1, len(readmeData), 0xC3, 0x0000, tCr, tMd)

	// Entry 2: HELLO.BIN (sapling: index at block 11, data at blocks 12 & 13, 700 bytes)
	binData := bytes.Repeat([]byte{0xEA, 0x60}, 350) // 700 bytes
	sapIdx := make([]byte, BlockSize)
	sapIdx[0] = 12
	sapIdx[1] = 13
	putBlock(11, sapIdx)
	putBlock(12, binData[:512])
	putBlock(13, binData[512:])
	writeEntry(vd, 2, prodosStorageSapling, "HELLO.BIN", 0x06, 11, 3, len(binData), 0xC3, 0x2000, tCr, tMd)

	// Entry 3: FORKED (GS/OS extended at block 14, data at 15, rsrc at 16)
	forkData := []byte("GSOS-DATA-FORK")
	forkRsrc := []byte("GSOS-RESOURCE-FORK-PAYLOAD")
	extBlk := make([]byte, BlockSize)
	extBlk[0] = prodosStorageSeedling
	binary.LittleEndian.PutUint16(extBlk[1:3], 15)
	binary.LittleEndian.PutUint16(extBlk[3:5], 1)
	extBlk[5] = byte(len(forkData))
	extBlk[256] = prodosStorageSeedling
	binary.LittleEndian.PutUint16(extBlk[257:259], 16)
	binary.LittleEndian.PutUint16(extBlk[259:261], 1)
	extBlk[261] = byte(len(forkRsrc))
	putBlock(14, extBlk)
	putBlock(15, forkData)
	putBlock(16, forkRsrc)
	writeEntry(vd, 3, prodosStorageExtended, "FORKED", 0xB3, 14, 3, 512, 0xC3, 0xDB00, tCr, tMd)

	// Entry 4: SUBDIR (at block 17) containing NESTED (at block 18)
	writeEntry(vd, 4, prodosStorageSubdir, "SUBDIR", 0x0F, 17, 1, 512, 0xC3, 0x0000, tCr, tMd)
	putBlock(prodosVolDirBlock, vd)

	sd := make([]byte, BlockSize)
	sd[4] = (prodosStorageSubHdr << 4) | byte(len("SUBDIR"))
	copy(sd[5:], "SUBDIR")
	sd[0x22] = 0xC3
	sd[0x23] = prodosEntryLen
	sd[0x24] = 13
	binary.LittleEndian.PutUint16(sd[0x25:0x27], 1)
	binary.LittleEndian.PutUint16(sd[0x27:0x29], prodosVolDirBlock)
	nestedData := []byte("INSIDE SUBDIR\r")
	putBlock(18, nestedData)
	writeEntry(sd, 1, prodosStorageSeedling, "NESTED", 0x04, 18, 1, len(nestedData), 0xC3, 0x0000, tCr, tMd)
	putBlock(17, sd)

	// Mark volume bitmap at block 6 as valid (non-zero).
	bm := make([]byte, BlockSize)
	bm[0] = 0x00
	bm[1] = 0xFF
	putBlock(6, bm)

	return img
}

// makeSynthDOS33 builds a valid synthetic 140K DOS 3.3 disk image in DOS
// sector order containing HELLO (A), PROG (B, load $0800), and NOTES (T, locked).
func makeSynthDOS33() []byte {
	img := make([]byte, Size140K)
	putSec := func(t, s int, data []byte) {
		off := (t*SectorsPerTrack + s) * SectorSize
		copy(img[off:off+SectorSize], data)
	}

	// VTOC at Track 17 Sector 0
	vtoc := make([]byte, SectorSize)
	vtoc[1] = 17 // first catalog track
	vtoc[2] = 15 // first catalog sector
	vtoc[3] = 3  // DOS 3.3
	vtoc[6] = 254 // volume number
	vtoc[0x27] = 122 // max T/S pairs
	vtoc[0x30] = 18 // last allocated track
	vtoc[0x31] = 1  // direction
	vtoc[0x34] = 35 // tracks per disk
	vtoc[0x35] = 16 // sectors per track
	binary.LittleEndian.PutUint16(vtoc[0x36:0x38], SectorSize)
	putSec(17, 0, vtoc)

	// Catalog at Track 17 Sector 15
	cat := make([]byte, SectorSize)
	writeCatEntry := func(idx int, tsT, tsS, ftype byte, name string, sectors uint16) {
		off := 11 + idx*35
		cat[off] = tsT
		cat[off+1] = tsS
		cat[off+2] = ftype
		for i := 0; i < 30; i++ {
			ch := byte(' ')
			if i < len(name) {
				ch = name[i]
			}
			cat[off+3+i] = ch | 0x80
		}
		binary.LittleEndian.PutUint16(cat[off+33:off+35], sectors)
	}

	// File 0: PROG (Binary $04, load $0800, 12 bytes) -> T/S list at T18S0, data at T18S1
	binPayload := []byte{0xA9, 0x00, 0x8D, 0x00, 0x04, 0x60, 0xEA, 0xEA, 0xEA, 0xEA, 0xEA, 0xEA}
	binSec := make([]byte, SectorSize)
	binary.LittleEndian.PutUint16(binSec[0:2], 0x0800)
	binary.LittleEndian.PutUint16(binSec[2:4], uint16(len(binPayload)))
	copy(binSec[4:], binPayload)
	ts0 := make([]byte, SectorSize)
	ts0[12] = 18
	ts0[13] = 1
	putSec(18, 0, ts0)
	putSec(18, 1, binSec)
	writeCatEntry(0, 18, 0, 0x04, "PROG", 2)

	// File 1: NOTES (Text $00 | locked $80) -> T/S list at T18S2, data at T18S3
	txtSec := make([]byte, SectorSize)
	for i, c := range []byte("DOS 3.3 TEXT\rLINE TWO\r") {
		txtSec[i] = c | 0x80
	}
	ts1 := make([]byte, SectorSize)
	ts1[12] = 18
	ts1[13] = 3
	putSec(18, 2, ts1)
	putSec(18, 3, txtSec)
	writeCatEntry(1, 18, 2, 0x80|0x00, "NOTES", 2)

	putSec(17, 15, cat)
	return img
}

func TestProDOSDiskReadAndExtract(t *testing.T) {
	po := makeSynthProDOS(280) // 140K
	d, err := OpenBytes(po, "test.po")
	if err != nil {
		t.Fatalf("OpenBytes(.po): %v", err)
	}
	if d.Filesystem != FSProDOS || d.SectorOrder != OrderProDOS || d.VolumeName != "TESTVOL" {
		t.Fatalf("got fs=%s order=%s vol=%q", d.Filesystem, d.SectorOrder, d.VolumeName)
	}
	if len(d.Entries) != 5 {
		t.Fatalf("got %d entries, want 5", len(d.Entries))
	}

	// Verify sapling binary file
	hb := d.FindEntry("HELLO.BIN")
	if hb == nil || hb.FileType != 0x06 || hb.AuxType != 0x2000 || hb.DataSize != 700 {
		t.Fatalf("HELLO.BIN = %+v", hb)
	}
	data, rsrc, err := d.ReadForks(hb)
	if err != nil || len(data) != 700 || len(rsrc) != 0 {
		t.Fatalf("ReadForks(HELLO.BIN) = %d, %d, %v", len(data), len(rsrc), err)
	}

	// Verify GS/OS extended forked file
	fk := d.FindEntry("FORKED")
	if fk == nil || fk.StorageType != prodosStorageExtended || fk.ResourceSize != len("GSOS-RESOURCE-FORK-PAYLOAD") {
		t.Fatalf("FORKED = %+v", fk)
	}
	data, rsrc, err = d.ReadForks(fk)
	if err != nil || string(data) != "GSOS-DATA-FORK" || string(rsrc) != "GSOS-RESOURCE-FORK-PAYLOAD" {
		t.Fatalf("ReadForks(FORKED) = %q, %q, %v", data, rsrc, err)
	}

	// Verify subdirectory entry
	ns := d.FindEntry("SUBDIR/NESTED")
	if ns == nil {
		t.Fatal("SUBDIR/NESTED not found")
	}

	// Extract and verify metadata (ProDOSInfo, pdos Finder info, resource fork, dates)
	dir := t.TempDir()
	res, err := d.Extract(ExtractOptions{DestDir: dir, Backend: fork.StyleDotUnderscore})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(res.Files) != 4 {
		t.Fatalf("extracted %d files, want 4", len(res.Files))
	}
	obj, err := fork.Load(filepath.Join(dir, "FORKED"))
	if err != nil {
		t.Fatalf("fork.Load(FORKED): %v", err)
	}
	if !obj.Meta.HasProDOS || obj.Meta.ProDOS.FileType != 0xB3 || obj.Meta.ProDOS.AuxType != 0xDB00 {
		t.Fatalf("FORKED ProDOS meta = %+v", obj.Meta.ProDOS)
	}
	if !obj.Meta.HasResource || string(obj.Meta.ResourceFork) != "GSOS-RESOURCE-FORK-PAYLOAD" {
		t.Fatalf("FORKED resource fork lost: %q", obj.Meta.ResourceFork)
	}
	if !obj.Meta.HasDates {
		t.Fatal("FORKED dates not preserved")
	}
	cr, md := fork.ADDatesToTimes(obj.Meta.Dates)
	if cr.Year() != 1987 || md.Year() != 1991 {
		t.Fatalf("FORKED dates = (%v, %v)", cr, md)
	}

	// Test NAPS extraction
	napsDir := t.TempDir()
	if _, err := d.Extract(ExtractOptions{DestDir: napsDir, NAPS: true, Backend: fork.StyleDotUnderscore}); err != nil {
		t.Fatalf("Extract NAPS: %v", err)
	}
	if _, err := os.Stat(filepath.Join(napsDir, "HELLO.BIN#062000")); err != nil {
		t.Fatalf("expected NAPS file HELLO.BIN#062000: %v", err)
	}
}

func TestDOS33AndSectorOrderConversion(t *testing.T) {
	doImg := makeSynthDOS33()
	d, err := OpenBytes(doImg, "dos.dsk")
	if err != nil {
		t.Fatalf("OpenBytes(dos.dsk): %v", err)
	}
	if d.Filesystem != FSDOS33 || d.SectorOrder != OrderDOS || d.DOSVolume != 254 {
		t.Fatalf("got fs=%s order=%s vol=%d", d.Filesystem, d.SectorOrder, d.DOSVolume)
	}
	prog := d.FindEntry("PROG")
	if prog == nil || prog.DOSFileType != "B" || prog.AuxType != 0x0800 || prog.DataSize != 12 {
		t.Fatalf("PROG = %+v", prog)
	}
	notes := d.FindEntry("NOTES")
	if notes == nil || notes.DOSFileType != "T" || !notes.Locked {
		t.Fatalf("NOTES = %+v", notes)
	}
	txtData, _, err := d.ReadForks(notes)
	if err != nil {
		t.Fatalf("ReadForks(NOTES): %v", err)
	}
	preview, _ := PreviewText(txtData, 0)
	if preview != "DOS 3.3 TEXT\nLINE TWO\n" {
		t.Fatalf("PreviewText = %q", preview)
	}

	// Convert DOS 3.3 .do -> .po -> .2mg -> .do and verify exact round-trip!
	poBytes, order, err := ConvertBytes(d, "po")
	if err != nil || order != OrderProDOS {
		t.Fatalf("ConvertBytes(po): %v order=%s", err, order)
	}
	dPO, err := OpenBytes(poBytes, "dos.po")
	if err != nil || dPO.Filesystem != FSDOS33 || dPO.SectorOrder != OrderProDOS {
		t.Fatalf("OpenBytes(dos.po): %v fs=%s order=%s", err, dPO.Filesystem, dPO.SectorOrder)
	}
	mgBytes, _, err := ConvertBytes(dPO, "2mg")
	if err != nil {
		t.Fatalf("ConvertBytes(2mg): %v", err)
	}
	d2MG, err := OpenBytes(mgBytes, "dos.2mg")
	if err != nil || d2MG.Container != "2mg" || d2MG.Filesystem != FSDOS33 {
		t.Fatalf("OpenBytes(dos.2mg): %v", err)
	}
	doBack, _, err := ConvertBytes(d2MG, "do")
	if err != nil {
		t.Fatalf("ConvertBytes(do): %v", err)
	}
	if !bytes.Equal(doBack, doImg) {
		t.Fatal("lossless round-trip .do -> .po -> .2mg -> .do changed bytes")
	}

	// Also verify 800K ProDOS inside .2mg
	po800 := makeSynthProDOS(1600)
	mg800 := Encode2IMG(po800, ImgFmtProDOSOrder, "800K test", -1)
	d800, err := OpenBytes(mg800, "disk800.2mg")
	if err != nil || d800.TotalBlocks != 1600 || d800.Comment != "800K test" {
		t.Fatalf("800K 2mg: err=%v blocks=%d comment=%q", err, d800.TotalBlocks, d800.Comment)
	}
}

func TestNAPSAndCatalogOverrides(t *testing.T) {
	n := FormatNAPS("PRODOS", 0xFF, 0x0000)
	if n != "PRODOS#ff0000" {
		t.Fatalf("FormatNAPS = %q", n)
	}
	base, ft, aux, ok := ParseNAPS(n)
	if !ok || base != "PRODOS" || ft != 0xFF || aux != 0x0000 {
		t.Fatalf("ParseNAPS = %q %x %x %v", base, ft, aux, ok)
	}

	cat := NewCatalog([]UserTypeOverride{
		{Platform: "prodos", FileType: "$F1", Code: "MYF", Name: "My Custom Type", Description: "User override"},
	})
	e, ok := cat.LookupProDOS(0xF1, 0)
	if !ok || e.Code != "MYF" || e.Source != "user" {
		t.Fatalf("override lookup = %+v, %v", e, ok)
	}
	e2, ok := cat.LookupProDOS(0xE0, 0x8002)
	if !ok || e2.Name != "ShrinkIt (NuFX)" {
		t.Fatalf("aux lookup $E0/$8002 = %+v, %v", e2, ok)
	}
	e3, ok := cat.LookupDOS33("B")
	if !ok || e3.FileType != 0x04 {
		t.Fatalf("DOS 3.3 lookup B = %+v, %v", e3, ok)
	}
}
