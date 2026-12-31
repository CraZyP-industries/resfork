package hfs

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func TestParseSize(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		err  bool
	}{
		{"", 0, false},
		{"auto", 0, false},
		{"400K", 400 * 1024, false},
		{"800K", 800 * 1024, false},
		{"1440K", 1440 * 1024, false},
		{"1.44M", 1440 * 1024, false},
		{"20M", 20 * 1024 * 1024, false},
		{"100K", 100 * 1024, false},
		{"0", 0, true},
		{"-5M", 0, true},
		{"bogus", 0, true},
		{"10K", 0, true},  // below 64 KiB min
		{"4G", 0, true},   // above 2 GiB max
	}
	for _, tc := range cases {
		got, err := ParseSize(tc.in)
		if (err != nil) != tc.err {
			t.Errorf("ParseSize(%q): err=%v, wantErr=%v", tc.in, err, tc.err)
			continue
		}
		if !tc.err && got != tc.want {
			t.Errorf("ParseSize(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func makeTestSourceTree(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "Apps", "Tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "Docs"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeWithMeta := func(rel string, data, rsrc []byte, typ, creator string, flags uint16) {
		p := filepath.Join(src, rel)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		var fi fork.FinderInfo
		fi.SetType(typ)
		fi.SetCreator(creator)
		fi.SetFlags(flags)
		m := fork.Meta{
			FinderInfo:   fi,
			HasFinder:    true,
			ResourceFork: rsrc,
			HasResource:  len(rsrc) > 0,
		}
		if err := fork.WriteSidecar(p, fork.StyleDotUnderscore, m); err != nil {
			t.Fatal(err)
		}
	}

	writeWithMeta("ReadMe", []byte("Welcome to Classic Mac OS!"), nil, "TEXT", "ttxt", 0x0000)
	writeWithMeta(filepath.Join("Apps", "Tools", "ResEdit"), []byte("DATA-FORK-BYTES"), bytes.Repeat([]byte{0xCA, 0xFE, 0xBA, 0xBE}, 512), "APPL", "RSED", 0x0100)
	writeWithMeta(filepath.Join("Docs", "Café Notes"), []byte("MacRoman accented filename test"), []byte("tiny-rsrc"), "TEXT", "ttxt", 0x0004)
	// Add enough files to force multiple Catalog B-Tree leaf nodes & an index root node.
	for i := 0; i < 15; i++ {
		name := filepath.Join("Docs", "Note_"+string(rune('A'+i))+".txt")
		writeWithMeta(name, []byte("file payload "+string(rune('A'+i))), nil, "TEXT", "ttxt", 0)
	}
	return src
}

func TestCreateRoundTripRawAndDC42(t *testing.T) {
	src := makeTestSourceTree(t)

	for _, tc := range []struct {
		name          string
		format        string
		size          string
		wantContainer string
		wantExactSize int64
	}{
		{"raw-auto", FormatRaw, "auto", ContainerRaw, 0},
		{"raw-1440K", FormatRaw, "1440K", ContainerRaw, 1440 * 1024},
		{"dc42-800K", FormatDC42, "800K", ContainerDiskCopy, 84 + 800*1024},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outImg := filepath.Join(t.TempDir(), "test.img")
			res, err := Create(src, outImg, CreateOptions{
				VolumeName: "RetroDisk",
				Size:       tc.size,
				Format:     tc.format,
				Backend:    fork.StyleDotUnderscore,
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if res.VolumeName != "RetroDisk" {
				t.Errorf("VolumeName = %q, want RetroDisk", res.VolumeName)
			}
			if res.Files != 18 || res.Folders != 3 {
				t.Errorf("Files=%d Folders=%d, want 18 and 3", res.Files, res.Folders)
			}
			if tc.wantExactSize > 0 && res.ImageSize != tc.wantExactSize {
				t.Errorf("ImageSize = %d, want %d", res.ImageSize, tc.wantExactSize)
			}

			// Open back with our own HFS reader.
			v, err := Open(outImg)
			if err != nil {
				t.Fatalf("Open created image: %v", err)
			}
			defer v.Close()

			info := v.Info()
			if info.Container != tc.wantContainer {
				t.Errorf("Container = %q, want %q", info.Container, tc.wantContainer)
			}
			if info.Filesystem != FilesystemHFS {
				t.Errorf("Filesystem = %q, want %q", info.Filesystem, FilesystemHFS)
			}
			if info.VolumeName != "RetroDisk" {
				t.Errorf("Info.VolumeName = %q, want RetroDisk", info.VolumeName)
			}
			if info.FileCount != 18 || info.FolderCount != 3 {
				t.Errorf("Info counts = (%d, %d), want (18, 3)", info.FileCount, info.FolderCount)
			}
			// Verify multi-leaf B-tree actually created an index root node.
			if v.catalog.depth < 2 {
				t.Errorf("catalog depth = %d, expected >= 2 for 18 files + 3 folders", v.catalog.depth)
			}

			// Extract back out and verify byte-for-byte round-trip.
			extDir := filepath.Join(t.TempDir(), "extracted")
			xres, err := v.Extract(extDir, fork.StyleDotUnderscore, ExtractOptions{})
			if err != nil {
				t.Fatalf("Extract: %v", err)
			}
			if len(xres) != 21 {
				t.Fatalf("extracted %d entries, want 21", len(xres))
			}

			// Check ResEdit (data fork + resource fork + Type/Creator + Finder flags).
			appPath := filepath.Join(extDir, "Apps", "Tools", "ResEdit")
			gotData, err := os.ReadFile(appPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotData) != "DATA-FORK-BYTES" {
				t.Errorf("ResEdit data fork = %q", gotData)
			}
			obj, err := fork.Load(appPath)
			if err != nil {
				t.Fatal(err)
			}
			if obj.Meta.FinderInfo.Type() != "APPL" || obj.Meta.FinderInfo.Creator() != "RSED" {
				t.Errorf("ResEdit T/C = %q/%q, want APPL/RSED", obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator())
			}
			if obj.Meta.FinderInfo.Flags() != 0x0100 {
				t.Errorf("ResEdit flags = 0x%04x, want 0x0100", obj.Meta.FinderInfo.Flags())
			}
			wantRsrc := bytes.Repeat([]byte{0xCA, 0xFE, 0xBA, 0xBE}, 512)
			if !bytes.Equal(obj.Meta.ResourceFork, wantRsrc) {
				t.Errorf("ResEdit resource fork mismatch (got %d bytes)", len(obj.Meta.ResourceFork))
			}

			// Check MacRoman accented file.
			cafePath := filepath.Join(extDir, "Docs", "Café Notes")
			cafeObj, err := fork.Load(cafePath)
			if err != nil {
				t.Fatalf("load Café Notes: %v", err)
			}
			if string(cafeObj.Meta.ResourceFork) != "tiny-rsrc" {
				t.Errorf("Café Notes rsrc = %q", cafeObj.Meta.ResourceFork)
			}
		})
	}
}

func TestCreateTooSmallFails(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "big.bin"), make([]byte, 100*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	outImg := filepath.Join(t.TempDir(), "too-small.dsk")
	_, err := Create(src, outImg, CreateOptions{Size: "64K"})
	if err == nil || !strings.Contains(err.Error(), "does not fit") {
		t.Fatalf("expected size overflow error, got: %v", err)
	}
}

// ---------- Synthetic HFS+ / HFSX builder for tests ----------

func encodeUTF16BE(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		binary.BigEndian.PutUint16(b[i*2:i*2+2], v)
	}
	return b
}

func packHFSPlusNode(nodeSize int, nodeType, height byte, fLink, bLink uint32, recs [][]byte) []byte {
	node := make([]byte, nodeSize)
	binary.BigEndian.PutUint32(node[0:4], fLink)
	binary.BigEndian.PutUint32(node[4:8], bLink)
	node[8] = nodeType
	node[9] = height
	binary.BigEndian.PutUint16(node[10:12], uint16(len(recs)))
	off := 14
	for i, r := range recs {
		binary.BigEndian.PutUint16(node[nodeSize-2*(i+1):nodeSize-2*i], uint16(off))
		copy(node[off:], r)
		off += len(r)
	}
	binary.BigEndian.PutUint16(node[nodeSize-2*(len(recs)+1):nodeSize-2*len(recs)], uint16(off))
	return node
}

func makeHFSPlusBTree(nodeSize int, maxKeyLen uint16, leafRecs [][]byte) []byte {
	if len(leafRecs) == 0 {
		hdr := make([]byte, 106)
		binary.BigEndian.PutUint16(hdr[18:20], uint16(nodeSize))
		binary.BigEndian.PutUint16(hdr[20:22], maxKeyLen)
		binary.BigEndian.PutUint32(hdr[22:26], 1)
		binary.BigEndian.PutUint32(hdr[38:42], btAttrBigKeys)
		user := make([]byte, 128)
		mp := make([]byte, nodeSize-14-106-128-8)
		mp[0] = 0x80
		return packHFSPlusNode(nodeSize, nodeHeader, 0, 0, 0, [][]byte{hdr, user, mp})
	}
	hdr := make([]byte, 106)
	binary.BigEndian.PutUint16(hdr[0:2], 1) // depth
	binary.BigEndian.PutUint32(hdr[2:6], 1) // root = node 1
	binary.BigEndian.PutUint32(hdr[6:10], uint32(len(leafRecs)))
	binary.BigEndian.PutUint32(hdr[10:14], 1) // firstLeaf
	binary.BigEndian.PutUint32(hdr[14:18], 1) // lastLeaf
	binary.BigEndian.PutUint16(hdr[18:20], uint16(nodeSize))
	binary.BigEndian.PutUint16(hdr[20:22], maxKeyLen)
	binary.BigEndian.PutUint32(hdr[22:26], 2)
	binary.BigEndian.PutUint32(hdr[38:42], btAttrBigKeys)
	user := make([]byte, 128)
	mp := make([]byte, nodeSize-14-106-128-8)
	mp[0] = 0xC0 // nodes 0 and 1 allocated

	out := make([]byte, 2*nodeSize)
	copy(out[0:nodeSize], packHFSPlusNode(nodeSize, nodeHeader, 0, 0, 0, [][]byte{hdr, user, mp}))
	copy(out[nodeSize:2*nodeSize], packHFSPlusNode(nodeSize, nodeLeaf, 1, 0, 0, leafRecs))
	return out
}

func buildSynthHFSPlus(sig uint16) ([]byte, []byte, []byte) {
	const blkSize = 4096
	const totalBlocks = 64
	img := make([]byte, totalBlocks*blkSize)

	// Block 0: boot blocks + Volume Header at offset 1024.
	// Block 1..2: Extents Overflow B-tree (2 nodes * 4096 = 8192 bytes).
	// Block 3..4: Catalog B-tree (2 nodes * 4096 = 8192 bytes).
	// Block 5: Résumé.txt data fork
	// Block 6: Résumé.txt resource fork
	// Blocks 10, 12, 14, 16, 18, 20, 22, 24, 26, 28: Fragmented file (10 non-contiguous 1-block extents -> tests HFS+ overflow!)

	resumeData := []byte("HFS+ UTF-16BE data fork content!")
	resumeRsrc := []byte("HFS+ resource fork payload 1234567890")
	copy(img[5*blkSize:], resumeData)
	copy(img[6*blkSize:], resumeRsrc)

	fragData := make([]byte, 10*blkSize-123)
	for i := range fragData {
		fragData[i] = byte((i*31 + 7) & 0xFF)
	}
	fragBlocks := []uint32{10, 12, 14, 16, 18, 20, 22, 24, 26, 28}
	for i, blk := range fragBlocks {
		start := i * blkSize
		end := start + blkSize
		if end > len(fragData) {
			end = len(fragData)
		}
		copy(img[int(blk)*blkSize:], fragData[start:end])
	}

	// Build Extents Overflow B-tree for CNID 18 (blocks 8..9 -> physical blocks 26, 28).
	extKey := make([]byte, 12)
	binary.BigEndian.PutUint16(extKey[0:2], 10)
	extKey[2] = forkData
	binary.BigEndian.PutUint32(extKey[4:8], 18)
	binary.BigEndian.PutUint32(extKey[8:12], 8) // starting FABN = 8
	extData := make([]byte, 64)
	binary.BigEndian.PutUint32(extData[0:4], 26)
	binary.BigEndian.PutUint32(extData[4:8], 1)
	binary.BigEndian.PutUint32(extData[8:12], 28)
	binary.BigEndian.PutUint32(extData[12:16], 1)
	extTree := makeHFSPlusBTree(blkSize, 10, [][]byte{append(extKey, extData...)})
	copy(img[1*blkSize:], extTree)

	// Helper to build HFS+ catalog key.
	catKey := func(parent uint32, name string) []byte {
		u := encodeUTF16BE(name)
		k := make([]byte, 8+len(u))
		binary.BigEndian.PutUint16(k[0:2], uint16(6+len(u)))
		binary.BigEndian.PutUint32(k[2:6], parent)
		binary.BigEndian.PutUint16(k[6:8], uint16(len(u)/2))
		copy(k[8:], u)
		return k
	}
	makeFolder := func(cnid uint32) []byte {
		d := make([]byte, 88)
		binary.BigEndian.PutUint16(d[0:2], hfspRecFolder)
		binary.BigEndian.PutUint32(d[8:12], cnid)
		binary.BigEndian.PutUint32(d[12:16], 3000000000)
		binary.BigEndian.PutUint32(d[16:20], 3000000100)
		return d
	}
	makeFile := func(cnid uint32, typ, creator string, flags uint16, dLen int64, dBlks uint32, dExts []extent, rLen int64, rBlks uint32, rExts []extent) []byte {
		d := make([]byte, 248)
		binary.BigEndian.PutUint16(d[0:2], hfspRecFile)
		binary.BigEndian.PutUint32(d[8:12], cnid)
		binary.BigEndian.PutUint32(d[12:16], 3000000000)
		binary.BigEndian.PutUint32(d[16:20], 3000000200)
		copy(d[48:52], typ)
		copy(d[52:56], creator)
		binary.BigEndian.PutUint16(d[56:58], flags)
		// dataFork at 88..168
		binary.BigEndian.PutUint64(d[88:96], uint64(dLen))
		binary.BigEndian.PutUint32(d[100:104], dBlks)
		for i := 0; i < len(dExts) && i < 8; i++ {
			binary.BigEndian.PutUint32(d[104+i*8:], dExts[i].start)
			binary.BigEndian.PutUint32(d[108+i*8:], dExts[i].count)
		}
		// resourceFork at 168..248
		binary.BigEndian.PutUint64(d[168:176], uint64(rLen))
		binary.BigEndian.PutUint32(d[180:184], rBlks)
		for i := 0; i < len(rExts) && i < 8; i++ {
			binary.BigEndian.PutUint32(d[184+i*8:], rExts[i].start)
			binary.BigEndian.PutUint32(d[188+i*8:], rExts[i].count)
		}
		return d
	}

	first8 := make([]extent, 8)
	for i := 0; i < 8; i++ {
		first8[i] = extent{start: fragBlocks[i], count: 1}
	}

	catRecs := [][]byte{
		append(catKey(1, "Macintosh HD Plus"), makeFolder(rootCNID)...),
		append(catKey(rootCNID, "Docs"), makeFolder(16)...),
		append(catKey(16, "Résumé.txt"), makeFile(17, "TEXT", "ttxt", 0x0004, int64(len(resumeData)), 1, []extent{{5, 1}}, int64(len(resumeRsrc)), 1, []extent{{6, 1}})...),
		append(catKey(rootCNID, "Fragmented.bin"), makeFile(18, "BINA", "hDmp", 0x0100, int64(len(fragData)), 10, first8, 0, 0, nil)...),
	}
	catTree := makeHFSPlusBTree(blkSize, 516, catRecs)
	copy(img[3*blkSize:], catTree)

	// Volume Header at offset 1024.
	vh := img[mdbOffset : mdbOffset+sectorSize]
	binary.BigEndian.PutUint16(vh[0:2], sig)
	if sig == sigHFSX {
		binary.BigEndian.PutUint16(vh[2:4], 5)
	} else {
		binary.BigEndian.PutUint16(vh[2:4], 4)
	}
	binary.BigEndian.PutUint32(vh[16:20], 3000000000)
	binary.BigEndian.PutUint32(vh[20:24], 3000000300)
	binary.BigEndian.PutUint32(vh[32:36], 2) // fileCount
	binary.BigEndian.PutUint32(vh[36:40], 1) // folderCount
	binary.BigEndian.PutUint32(vh[40:44], blkSize)
	binary.BigEndian.PutUint32(vh[44:48], totalBlocks)
	binary.BigEndian.PutUint32(vh[48:52], 40)
	// extentsFile at 192..272
	binary.BigEndian.PutUint64(vh[192:200], uint64(len(extTree)))
	binary.BigEndian.PutUint32(vh[204:208], 2)
	binary.BigEndian.PutUint32(vh[208:212], 1)
	binary.BigEndian.PutUint32(vh[212:216], 2)
	// catalogFile at 272..352
	binary.BigEndian.PutUint64(vh[272:280], uint64(len(catTree)))
	binary.BigEndian.PutUint32(vh[284:288], 2)
	binary.BigEndian.PutUint32(vh[288:292], 3)
	binary.BigEndian.PutUint32(vh[292:296], 2)

	return img, resumeData, fragData
}

func TestHFSPlusReadAndExtract(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sig    uint16
		wantFS string
	}{
		{"HFS+", sigHFSP, FilesystemHFSPlus},
		{"HFSX", sigHFSX, FilesystemHFSX},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img, resumeData, fragData := buildSynthHFSPlus(tc.sig)
			v, err := OpenReader(bytes.NewReader(img), int64(len(img)))
			if err != nil {
				t.Fatalf("OpenReader: %v", err)
			}
			info := v.Info()
			if info.Filesystem != tc.wantFS {
				t.Errorf("Filesystem = %q, want %q", info.Filesystem, tc.wantFS)
			}
			if info.VolumeName != "Macintosh HD Plus" {
				t.Errorf("VolumeName = %q, want Macintosh HD Plus", info.VolumeName)
			}
			if info.FileCount != 2 || info.FolderCount != 1 {
				t.Errorf("counts = (%d, %d), want (2, 1)", info.FileCount, info.FolderCount)
			}

			entries := v.List()
			if len(entries) != 3 {
				t.Fatalf("got %d entries, want 3", len(entries))
			}

			outDir := filepath.Join(t.TempDir(), "out")
			if _, err := v.Extract(outDir, fork.StyleDotUnderscore, ExtractOptions{}); err != nil {
				t.Fatalf("Extract: %v", err)
			}

			// Verify UTF-16BE file data + resource fork + Type/Creator.
			rp := filepath.Join(outDir, "Docs", "Résumé.txt")
			gotData, err := os.ReadFile(rp)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(gotData, resumeData) {
				t.Errorf("Résumé.txt data = %q, want %q", gotData, resumeData)
			}
			obj, err := fork.Load(rp)
			if err != nil {
				t.Fatal(err)
			}
			if obj.Meta.FinderInfo.Type() != "TEXT" || obj.Meta.FinderInfo.Creator() != "ttxt" {
				t.Errorf("T/C = %q/%q, want TEXT/ttxt", obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator())
			}
			if string(obj.Meta.ResourceFork) != "HFS+ resource fork payload 1234567890" {
				t.Errorf("Résumé.txt rsrc = %q", obj.Meta.ResourceFork)
			}

			// Verify fragmented >8-extent file read via HFS+ Extents Overflow B-tree.
			gotFrag, err := os.ReadFile(filepath.Join(outDir, "Fragmented.bin"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(gotFrag, fragData) {
				t.Errorf("Fragmented.bin mismatch (got %d bytes, want %d)", len(gotFrag), len(fragData))
			}
		})
	}
}

func TestHFSPlusWrappedAndToastAPM(t *testing.T) {
	hfsp, _, _ := buildSynthHFSPlus(sigHFSP)

	// 1. HFS+-wrapped-in-Classic-HFS embedded volume.
	const wrapAlloc = 4096
	const wrapAlBlSt = 4 // sectors (2048 bytes)
	const embStartBlk = 2
	embBlocks := len(hfsp) / wrapAlloc
	wrapped := make([]byte, wrapAlBlSt*sectorSize+(embStartBlk+embBlocks+2)*wrapAlloc)
	mdb := wrapped[mdbOffset : mdbOffset+sectorSize]
	binary.BigEndian.PutUint16(mdb[0:2], sigHFS)
	binary.BigEndian.PutUint32(mdb[20:24], wrapAlloc)
	binary.BigEndian.PutUint16(mdb[28:30], wrapAlBlSt)
	binary.BigEndian.PutUint16(mdb[124:126], sigHFSP)
	binary.BigEndian.PutUint16(mdb[126:128], embStartBlk)
	binary.BigEndian.PutUint16(mdb[128:130], uint16(embBlocks))
	copy(wrapped[wrapAlBlSt*sectorSize+embStartBlk*wrapAlloc:], hfsp)

	v, err := OpenReader(bytes.NewReader(wrapped), int64(len(wrapped)))
	if err != nil {
		t.Fatalf("OpenReader wrapped HFS+: %v", err)
	}
	if v.Info().Container != ContainerHFSWrapped || v.Info().Filesystem != FilesystemHFSPlus {
		t.Errorf("wrapped info = (%q, %q)", v.Info().Container, v.Info().Filesystem)
	}
	if v.Info().VolumeName != "Macintosh HD Plus" {
		t.Errorf("wrapped VolumeName = %q", v.Info().VolumeName)
	}

	// 2. 2048-byte-block APM (.toast CD image) containing an Apple_HFS partition with HFS+.
	const toastBlk = 2048
	partStartBlk := 4
	partBlocks := len(hfsp) / toastBlk
	toast := make([]byte, (partStartBlk+partBlocks)*toastBlk)
	// Block 0: Driver Descriptor Map "ER" with 2048-byte block size.
	binary.BigEndian.PutUint16(toast[0:2], sigDD)
	binary.BigEndian.PutUint16(toast[2:4], toastBlk)
	// Block 1: Partition Map Entry 1 (Apple_HFS).
	pm := toast[toastBlk : toastBlk+sectorSize]
	binary.BigEndian.PutUint16(pm[0:2], sigPM)
	binary.BigEndian.PutUint32(pm[4:8], 1)
	binary.BigEndian.PutUint32(pm[8:12], uint32(partStartBlk))
	binary.BigEndian.PutUint32(pm[12:16], uint32(partBlocks))
	copy(pm[48:80], "Apple_HFS")
	copy(toast[partStartBlk*toastBlk:], hfsp)

	vt, err := OpenReader(bytes.NewReader(toast), int64(len(toast)))
	if err != nil {
		t.Fatalf("OpenReader .toast APM HFS+: %v", err)
	}
	if vt.Info().Container != ContainerAPM || vt.Info().Filesystem != FilesystemHFSPlus {
		t.Errorf("toast info = (%q, %q)", vt.Info().Container, vt.Info().Filesystem)
	}
	if len(vt.List()) != 3 {
		t.Errorf("toast entries = %d, want 3", len(vt.List()))
	}
}

func TestParseBTreeHeaderAttributesOffset(t *testing.T) {
	// Per Apple TN1150, BTHeaderRec.attributes is a UInt32 at offset 38..42
	// within the header record (immediately after btreeType at 36 and
	// keyCompareType at 37). Setting kBTBigKeysMask (0x00000002) at 38..42
	// must set bigKeys=true; setting it at the old buggy offset 40..44 must not.
	nodeSize := 512
	makeTree := func(attrOff int) []byte {
		hdr := make([]byte, 106)
		binary.BigEndian.PutUint16(hdr[18:20], uint16(nodeSize))
		binary.BigEndian.PutUint32(hdr[22:26], 1)
		binary.BigEndian.PutUint32(hdr[attrOff:attrOff+4], btAttrBigKeys)
		user := make([]byte, 128)
		mp := make([]byte, nodeSize-14-106-128-8)
		mp[0] = 0x80
		return packHFSPlusNode(nodeSize, nodeHeader, 0, 0, 0, [][]byte{hdr, user, mp})
	}

	bt, err := parseBTree(makeTree(38))
	if err != nil {
		t.Fatalf("parseBTree(offset 38): %v", err)
	}
	if !bt.bigKeys {
		t.Fatalf("expected bigKeys=true when btAttrBigKeys is at BTHeaderRec offset 38..42")
	}

	btOld, err := parseBTree(makeTree(40))
	if err != nil {
		t.Fatalf("parseBTree(offset 40): %v", err)
	}
	if btOld.bigKeys {
		t.Fatalf("expected bigKeys=false when btAttrBigKeys is placed at wrong offset 40..44")
	}
}
