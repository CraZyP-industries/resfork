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

// buildTestNuFX builds a valid NuFX v3 archive with one or more records.
type testNuFXRec struct {
	name      string
	fileType  uint32
	extraType uint32
	access    uint32
	threads   []testNuFXThread
}

type testNuFXThread struct {
	class  uint16
	format uint16
	kind   uint16
	raw    []byte // uncompressed bytes (for CRC)
	comp   []byte // compressed bytes stored in archive
}

func buildTestNuFX(recs []testNuFXRec) []byte {
	var body []byte
	for _, r := range recs {
		var hdr []byte
		// Build record header bytes [0..57] (attribCount = 58)
		h := make([]byte, 58)
		copy(h[0:4], nufxRecordMagic)
		binary.LittleEndian.PutUint16(h[6:8], 58)   // attrib_count
		binary.LittleEndian.PutUint16(h[8:10], 3)   // version 3
		binary.LittleEndian.PutUint32(h[10:14], uint32(len(r.threads)+1)) // +1 for filename thread
		binary.LittleEndian.PutUint16(h[14:16], 1)  // ProDOS
		binary.LittleEndian.PutUint16(h[16:18], '/')
		binary.LittleEndian.PutUint32(h[18:22], r.access)
		binary.LittleEndian.PutUint32(h[22:26], r.fileType)
		binary.LittleEndian.PutUint32(h[26:30], r.extraType)
		binary.LittleEndian.PutUint16(h[30:32], 512)
		// create_when: 1990-05-10 12:30:00
		h[32], h[33], h[34], h[35], h[36], h[37] = 0, 30, 12, 90, 9, 4
		// mod_when: 1992-08-20 15:45:00
		h[40], h[41], h[42], h[43], h[44], h[45] = 0, 45, 15, 92, 19, 7
		hdr = append(hdr, h...)

		// Thread 0: filename
		fnBytes := []byte(r.name)
		td := make([]byte, 16)
		binary.LittleEndian.PutUint16(td[0:2], nufxClassFilename)
		binary.LittleEndian.PutUint16(td[2:4], nufxFmtUncompressed)
		binary.LittleEndian.PutUint16(td[4:6], 0)
		binary.LittleEndian.PutUint16(td[6:8], 0)
		binary.LittleEndian.PutUint32(td[8:12], uint32(len(fnBytes)))
		binary.LittleEndian.PutUint32(td[12:16], uint32(len(fnBytes)))
		hdr = append(hdr, td...)

		for _, th := range r.threads {
			td := make([]byte, 16)
			binary.LittleEndian.PutUint16(td[0:2], th.class)
			binary.LittleEndian.PutUint16(td[2:4], th.format)
			binary.LittleEndian.PutUint16(td[4:6], th.kind)
			binary.LittleEndian.PutUint16(td[6:8], crc16XMODEM(0xFFFF, th.raw))
			binary.LittleEndian.PutUint32(td[8:12], uint32(len(th.raw)))
			binary.LittleEndian.PutUint32(td[12:16], uint32(len(th.comp)))
			hdr = append(hdr, td...)
		}

		// Fill record header CRC over hdr[6:]
		binary.LittleEndian.PutUint16(hdr[4:6], crc16XMODEM(0x0000, hdr[6:]))

		body = append(body, hdr...)
		body = append(body, fnBytes...)
		for _, th := range r.threads {
			body = append(body, th.comp...)
		}
	}

	master := make([]byte, nufxMasterHeaderLen)
	copy(master[0:6], nufxMasterMagic)
	binary.LittleEndian.PutUint32(master[8:12], uint32(len(recs)))
	binary.LittleEndian.PutUint16(master[28:30], 2)
	binary.LittleEndian.PutUint32(master[38:42], uint32(nufxMasterHeaderLen+len(body)))
	binary.LittleEndian.PutUint16(master[6:8], crc16XMODEM(0x0000, master[8:]))
	return append(master, body...)
}

// buildTestBinaryII wraps files in Binary II 128-byte headers.
type testB2File struct {
	name     string
	fileType byte
	auxType  uint16
	access   byte
	data     []byte
}

func buildTestBinaryII(files []testB2File) []byte {
	var out []byte
	for i, f := range files {
		hdr := make([]byte, 128)
		hdr[0], hdr[1], hdr[2] = 0x0A, 0x47, 0x4C
		hdr[3] = f.access
		hdr[4] = f.fileType
		binary.LittleEndian.PutUint16(hdr[5:7], f.auxType)
		hdr[7] = prodosStorageSeedling
		dt := fork.EncodeProDOSDate(time.Date(1989, 4, 15, 11, 20, 0, 0, time.UTC))
		copy(hdr[10:14], dt[:])
		copy(hdr[14:18], dt[:])
		hdr[18] = 0x02
		eof := len(f.data)
		hdr[20], hdr[21], hdr[22] = byte(eof), byte(eof>>8), byte(eof>>16)
		hdr[23] = byte(len(f.name))
		copy(hdr[24:], f.name)
		hdr[127] = byte(len(files) - 1 - i)
		out = append(out, hdr...)
		out = append(out, f.data...)
		if rem := len(f.data) % 128; rem != 0 {
			out = append(out, make([]byte, 128-rem)...)
		}
	}
	return out
}

// buildLZW1Stream encodes data as a valid LZW/1 stream (using RLE + uncompressed chunk
// plus a real LZW-encoded chunk test via cp2 or synthetic LZW).
func buildLZW1RLEStream(raw []byte) []byte {
	esc := byte(0xDB)
	// RLE-encode raw (runs of >= 4 identical bytes)
	var rle []byte
	for i := 0; i < len(raw); {
		j := i + 1
		for j < len(raw) && raw[j] == raw[i] && j-i < 256 {
			j++
		}
		run := j - i
		if run >= 4 || raw[i] == esc {
			rle = append(rle, esc, raw[i], byte(run-1))
		} else {
			rle = append(rle, raw[i:j]...)
		}
		i = j
	}
	var out []byte
	var crcBuf [2]byte
	binary.LittleEndian.PutUint16(crcBuf[:], crc16XMODEM(0x0000, raw))
	out = append(out, crcBuf[:]...)
	out = append(out, 0x00, esc) // volume, rleChar
	var chHdr [3]byte
	binary.LittleEndian.PutUint16(chHdr[0:2], uint16(len(rle)))
	chHdr[2] = 0 // lzwFlag=0 (RLE only)
	out = append(out, chHdr[:]...)
	out = append(out, rle...)
	return out
}

func TestNuFXForksDiskAndCRC(t *testing.T) {
	data := bytes.Repeat([]byte("APPLE II SHRINKIT! "), 30)
	rsrc := []byte("GS/OS RESOURCE FORK DATA")
	lzw1 := buildLZW1RLEStream(data)
	diskImg := makeSynthProDOS(280)

	shk := buildTestNuFX([]testNuFXRec{
		{
			name:      "GSAPP",
			fileType:  0xB3,
			extraType: 0xDB00,
			access:    0xC3,
			threads: []testNuFXThread{
				{class: nufxClassData, format: nufxFmtLZW1, kind: nufxKindDataFork, raw: data, comp: lzw1},
				{class: nufxClassData, format: nufxFmtUncompressed, kind: nufxKindRsrcFork, raw: rsrc, comp: rsrc},
			},
		},
		{
			name:      "MYDISK",
			fileType:  0x00,
			extraType: 280,
			access:    0xC3,
			threads: []testNuFXThread{
				{class: nufxClassData, format: nufxFmtUncompressed, kind: nufxKindDiskImage, raw: diskImg, comp: diskImg},
			},
		},
	})

	entries, err := UnpackNuFX(shk)
	if err != nil {
		t.Fatalf("UnpackNuFX: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	if !bytes.Equal(entries[0].DataFork, data) || !bytes.Equal(entries[0].ResourceFork, rsrc) {
		t.Fatal("GSAPP forks mismatch")
	}
	if entries[0].Created.Year() != 1990 || entries[0].Modified.Year() != 1992 {
		t.Fatalf("GSAPP dates = (%v, %v)", entries[0].Created, entries[0].Modified)
	}
	if !entries[1].IsDiskImage || !bytes.Equal(entries[1].DataFork, diskImg) {
		t.Fatal("MYDISK .sdk disk image mismatch")
	}

	// Corrupt a byte and verify CRC rejection!
	bad := append([]byte(nil), shk...)
	bad[len(bad)-5] ^= 0xFF
	if _, err := UnpackNuFX(bad); err == nil {
		t.Fatal("expected CRC error on corrupted NuFX archive")
	}

	// Wrap in Binary II (.bxy) and verify transparent unpacking!
	bxy := buildTestBinaryII([]testB2File{
		{name: "TEST.SHK", fileType: 0xE0, auxType: 0x8002, access: 0xC3, data: shk},
	})
	bxyEntries, kind, err := UnpackBinaryII(bxy)
	if err != nil || kind != "bxy" || len(bxyEntries) != 2 {
		t.Fatalf("UnpackBinaryII(.bxy): kind=%q len=%d err=%v", kind, len(bxyEntries), err)
	}

	// Extract to disk and verify .sdk gets .po extension and GSAPP keeps both forks + ProDOS metadata!
	dir := t.TempDir()
	res, err := ExtractArchiveEntries(bxyEntries, ExtractOptions{DestDir: dir, Backend: fork.StyleDotUnderscore})
	if err != nil {
		t.Fatalf("ExtractArchiveEntries: %v", err)
	}
	if len(res.Files) != 2 {
		t.Fatalf("extracted %d files, want 2", len(res.Files))
	}
	if _, err := os.Stat(filepath.Join(dir, "MYDISK.po")); err != nil {
		t.Fatalf("expected MYDISK.po from .sdk: %v", err)
	}
	obj, err := fork.Load(filepath.Join(dir, "GSAPP"))
	if err != nil || !obj.Meta.HasProDOS || !obj.Meta.HasResource || string(obj.Meta.ResourceFork) != string(rsrc) {
		t.Fatalf("GSAPP metadata = %+v, err=%v", obj, err)
	}
}

func TestBinaryIIAndSqueeze(t *testing.T) {
	// Build a minimal valid SQueeze (USQ) stream for "AAABBB" using a 3-node Huffman tree:
	// node 0: left = -('A'+1) = -66, right = 1
	// node 1: left = -('B'+1) = -67, right = -(256+1) = -257 (SPEOF)
	// Bits (LSB-first): 'A'=0, 'A'=0, 'A'=0, 'B'=1,0, 'B'=1,0, 'B'=1,0, SPEOF=1,1
	// Bit stream: 0,0,0, 1,0, 1,0, 1,0, 1,1 -> byte 0: 0b10101000 = 0xA8, byte 1: 0b00000110 = 0x06
	want := []byte("AAABBB")
	var sum uint16
	for _, c := range want {
		sum += uint16(c)
	}
	var sq []byte
	sq = append(sq, squeezeMagic0, squeezeMagic1)
	sq = binary.LittleEndian.AppendUint16(sq, sum)
	sq = append(sq, []byte("NOTE")...)
	sq = append(sq, 0x00)
	sq = binary.LittleEndian.AppendUint16(sq, 2) // 2 nodes
	u16 := func(v int16) uint16 { return uint16(v) }
	sq = binary.LittleEndian.AppendUint16(sq, u16(-66))
	sq = binary.LittleEndian.AppendUint16(sq, u16(1))
	sq = binary.LittleEndian.AppendUint16(sq, u16(-67))
	sq = binary.LittleEndian.AppendUint16(sq, u16(-257))
	sq = append(sq, 0xA8, 0x06)

	bqy := buildTestBinaryII([]testB2File{
		{name: "NOTE.QQ", fileType: 0x04, auxType: 0x0000, access: 0xC3, data: sq},
		{name: "PLAIN", fileType: 0x06, auxType: 0x2000, access: 0xC3, data: []byte{1, 2, 3, 4}},
	})
	entries, kind, err := UnpackBinaryII(bqy)
	if err != nil || kind != "binary2" || len(entries) != 2 {
		t.Fatalf("UnpackBinaryII(.bqy): kind=%q len=%d err=%v", kind, len(entries), err)
	}
	if entries[0].Path != "NOTE" || string(entries[0].DataFork) != "AAABBB" || entries[0].Compression != "squeeze" {
		t.Fatalf("entry 0 = %+v, data=%q", entries[0], entries[0].DataFork)
	}
	if entries[1].Path != "PLAIN" || len(entries[1].DataFork) != 4 {
		t.Fatalf("entry 1 = %+v", entries[1])
	}
}


func TestCP2CrossCheck(t *testing.T) {
	dir := os.Getenv("RESFORK_CP2_CHECK_DIR")
	if dir == "" {
		t.Skip("RESFORK_CP2_CHECK_DIR not set")
	}
	wantHello, err := os.ReadFile(filepath.Join(dir, "HELLO#040000"))
	if err != nil {
		t.Fatal(err)
	}
	wantProg, _ := os.ReadFile(filepath.Join(dir, "PROG#062000"))
	wantSmall, _ := os.ReadFile(filepath.Join(dir, "SMALL#040000"))
	wants := map[string][]byte{"HELLO": wantHello, "PROG": wantProg, "SMALL": wantSmall}

	// 1. Real cp2-generated ShrinkIt LZW/2 .shk
	shkBytes, err := os.ReadFile(filepath.Join(dir, "test_lzw2.shk"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := UnpackNuFX(shkBytes)
	if err != nil {
		t.Fatalf("UnpackNuFX(test_lzw2.shk): %v", err)
	}
	for _, e := range entries {
		w := wants[e.Path]
		if !bytes.Equal(e.DataFork, w) {
			t.Fatalf("shk %s: len got %d want %d (comp=%s)", e.Path, len(e.DataFork), len(w), e.Compression)
		}
		t.Logf("PASS shk %s: %d bytes, type=%s aux=%s comp=%s", e.Path, len(e.DataFork), e.FileTypeHex, e.AuxTypeHex, e.Compression)
	}

	// 2. Real cp2-generated Binary II .bny
	bnyBytes, _ := os.ReadFile(filepath.Join(dir, "test_bny.bny"))
	bnyEntries, kind, err := UnpackBinaryII(bnyBytes)
	if err != nil {
		t.Fatalf("UnpackBinaryII(test_bny.bny): %v", err)
	}
	for _, e := range bnyEntries {
		w := wants[e.Path]
		if !bytes.Equal(e.DataFork, w) {
			t.Fatalf("bny %s: len got %d want %d", e.Path, len(e.DataFork), len(w))
		}
		t.Logf("PASS bny (%s) %s: %d bytes, type=%s aux=%s", kind, e.Path, len(e.DataFork), e.FileTypeHex, e.AuxTypeHex)
	}

	// 3. Real cp2-generated disk images
	for _, img := range []string{"prodos140.po", "dos33_140.do", "prodos800.2mg"} {
		d, err := Open(filepath.Join(dir, img))
		if err != nil {
			t.Fatalf("Open(%s): %v", img, err)
		}
		t.Logf("PASS disk %s: fs=%s order=%s vol=%q entries=%d", img, d.Filesystem, d.SectorOrder, d.VolumeName, len(d.Entries))
		for i := range d.Entries {
			e := &d.Entries[i]
			data, _, err := d.ReadForks(e)
			if err != nil {
				t.Fatalf("%s/%s: %v", img, e.Path, err)
			}
			w := wants[e.Path]
			if !bytes.Equal(data, w) {
				t.Fatalf("%s/%s: len got %d want %d", img, e.Path, len(data), len(w))
			}
		}
	}
}
