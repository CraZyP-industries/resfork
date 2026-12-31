package hfs

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// synthVolBzip2Base64 is the bzip2-compressed bytes of
// buildImage("Synth Vol", sampleNodes()) (14848 bytes, 29 sectors).
const synthVolBzip2Base64 = "" +
	"QlpoOTFBWSZTWcpRPGcAADz/////////////////////////////////////////////0AS46vSA" +
	"AAACTAATAAEwAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAASYACYAAmAAAAAAAAAAAAAAAAAAA" +
	"AAAAAAAAAAAAAAAAAAA0SFMmSeEymT9UAA0xGQGmgBoAGgaAYgAGBAZDQAGg00DRpoABoNNDTRkZ" +
	"AAADTQMgxNGQ0ADQBilU9pT1GIZANA9I0PUPSAaaAAaAGgAAABiZAAaAAAAABoAAAAAGjQAAaDQA" +
	"DQAAAFVJAI00ANJPU00Yh6aIAB6mT1GjTamgwIzRMjRoxGRkD1NGTJkGIMmjTQ0Bpo0NBkNA0ABo" +
	"AGRoANAGjTQaNG0SjMjZBcvbmLKKcUyb2a5ewNpSlVUwqqgNTI28whkGpGZmEqmh6fcmFAsUAMDK" +
	"kEIQ9BJNOEaAAf42qlOWUzKHi8aINtYmAtaMKP9qfwwE2LAmKSDAFgTqqQAaGF5rDbDBAKmAtMgS" +
	"1ANJJAJ6QAJkqImTw6njqdNy3bjUyIAOEQ8hBiBJBkQhF6G5cgkjYGQCYMiJYZAiGXCSjNtWsqy5" +
	"Oa4E2M6RO2wIckkBAQCIgL1T398aAInyAdvTCEiA/EoliQip41ZvtydLGlSYC8xBp4lEZ+BatlPk" +
	"oMhIRoQDpB8Qs6IL8nMwLCca7JYD3vswkgeyvP/ZDYl4REUsGhL5m5lDYAuyUX1NIBu0w0IlNIJX" +
	"dwwf0AINnZY4TiI2gjy488RQucQ2cUKCJd4m6RTIoRCRt0ePHQRozDR49nFTiTViXIUglXbAzRKl" +
	"QheREpo40saPCwE2M3sRpl2EUhC3ChjXcSIywEiwEUeprRbBVXkUotguYshYjhhwd3F44G23axvE" +
	"Ok3LLy43EDW1nFC9i+COvovwvwv4shgBxY4S/DjBS2WXvtdghZjbKdgxhBqsKN/EnDCaM0gceLES" +
	"cOMEOQF7GCciMQOSF6GSxIxQouNkWUfFiRxOJElX2mUmRYwdHKx/LicY4UOOGPF0ljmBTDJc0MBk" +
	"ecE1MtBzomUWQErnhP58WdHka0YeGTmpkJIysKcZMToS5VIJsMoMaLCULaOhEzKi4ijGWFnR4zA1" +
	"Fvs1wSGWEi9MHPuvRCWq8xr9nIy4wtYl1G7iqylVfFXMt263TMCgUk+5cpTUzMi9TqiRCfF0wzM6" +
	"EcRt56AVIpbcKOGbl3Ckt9TEJVsGchyYk7VLr4Tpc5RYobxm54zQpVXT3WbQqm1qpFawonVk2grp" +
	"1QkTx1Ciijxra6qEtvUI8MaJUqUIhaWlxhYottigU4v6EZNhnBdYU4qRIFfWjqxhBVihrh1gzozQ" +
	"60Z4dcM6OvHYDPjsR2Q7MV7tB2o7YTxBoB240IxcB3A0I7kaId0O7HeCuGjHejvh34yvgDSCk0o8" +
	"EeEPDGmGmHiDRDxR4w8ceQNOPJHlDyx5g80ecPPFh6A9EekPTHqDUD1RqB6w9cewPZHtD2x7g90U" +
	"vvD3xqRqh8A+EasS2jHxD4x8g+UfMPnGrH0Cy+kfUPrGsH2D7R9w1g+8fgKn8R+Q/Ma0foJP6iLX" +
	"DUj9hrx+4/ga4aAfyP6FbsB/Ynf4NiIz/RF/wi2Q2IjKBFajPDZiPAhnYhFCGwFqNoOVEGoxEvSD" +
	"/xdyRThQkMpRPGc="

// encodeADC encodes src into a valid Apple Data Compression (ADC) stream using
// literal runs, 2-byte short matches, and 3-byte long/RLE matches.
func encodeADC(src []byte) []byte {
	var out []byte
	var lit []byte
	flushLit := func() {
		for len(lit) > 0 {
			n := len(lit)
			if n > 128 {
				n = 128
			}
			out = append(out, byte(0x80|(n-1)))
			out = append(out, lit[:n]...)
			lit = lit[n:]
		}
	}

	for pos := 0; pos < len(src); {
		bestLen := 0
		bestDist := 0
		maxDist := pos
		if maxDist > 65536 {
			maxDist = 65536
		}
		if pos > 0 && src[pos] == src[pos-1] {
			l := 1
			for pos+l < len(src) && l < 67 && src[pos+l] == src[pos-1] {
				l++
			}
			if l >= 3 {
				bestLen = l
				bestDist = 1
			}
		}
		if bestLen < 67 {
			searchLimit := maxDist
			if searchLimit > 4096 {
				searchLimit = 4096
			}
			for dist := 1; dist <= searchLimit; dist++ {
				if src[pos-dist] != src[pos] {
					continue
				}
				l := 0
				for pos+l < len(src) && l < 67 && src[pos+l] == src[pos-dist+l] {
					l++
				}
				if l > bestLen {
					bestLen = l
					bestDist = dist
					if bestLen == 67 {
						break
					}
				}
			}
		}

		if bestLen >= 3 && bestDist <= 1024 && bestLen <= 18 {
			flushLit()
			off := bestDist - 1
			b0 := byte(((bestLen - 3) << 2) | ((off >> 8) & 0x03))
			b1 := byte(off & 0xFF)
			out = append(out, b0, b1)
			pos += bestLen
		} else if bestLen >= 4 {
			flushLit()
			off := bestDist - 1
			b0 := byte(0x40 | (bestLen - 4))
			b1 := byte((off >> 8) & 0xFF)
			b2 := byte(off & 0xFF)
			out = append(out, b0, b1, b2)
			pos += bestLen
		} else {
			lit = append(lit, src[pos])
			pos++
		}
	}
	flushLit()
	return out
}

func TestADCDecoder(t *testing.T) {
	t.Run("literal_runs", func(t *testing.T) {
		in := make([]byte, 300)
		for i := range in {
			in[i] = byte((i*73 + 19) & 0xFF)
		}
		var enc []byte
		for off := 0; off < len(in); {
			n := len(in) - off
			if n > 128 {
				n = 128
			}
			enc = append(enc, byte(0x80|(n-1)))
			enc = append(enc, in[off:off+n]...)
			off += n
		}
		got, err := decodeADC(enc, len(in))
		if err != nil {
			t.Fatalf("decodeADC literal runs: %v", err)
		}
		if !bytes.Equal(got, in) {
			t.Fatal("literal run output mismatch")
		}
	})

	t.Run("short_and_long_matches_and_rle", func(t *testing.T) {
		var enc []byte
		// Literal "ABC" (len 3 -> 0x82)
		enc = append(enc, 0x82, 'A', 'B', 'C')
		// 2-byte short match: len=9 ((9-3)<<2 = 24 = 0x18), offset=2 (dist=3) -> overlapping RLE "ABCABCABC"
		enc = append(enc, 0x18, 0x02)
		// Literal "Z" (len 1 -> 0x80)
		enc = append(enc, 0x80, 'Z')
		// 3-byte long match: len=20 (0x40 | (20-4) = 0x50), offset=0 (dist=1) -> 20 × 'Z'
		enc = append(enc, 0x50, 0x00, 0x00)
		// 3-byte long match: len=6 (0x40 | 2 = 0x42), offset=32 (dist=33) -> "ABCABC"
		enc = append(enc, 0x42, 0x00, 0x20)

		want := "ABC" + "ABCABCABC" + strings.Repeat("Z", 21) + "ABCABC"
		got, err := decodeADC(enc, 1024)
		if err != nil {
			t.Fatalf("decodeADC: %v", err)
		}
		if string(got) != want {
			t.Fatalf("got %q, want %q", string(got), want)
		}
	})

	t.Run("round_trip_mixed", func(t *testing.T) {
		var buf bytes.Buffer
		buf.WriteString("Classic Mac OS Resource Fork & HFS Disk Image ")
		buf.Write(bytes.Repeat([]byte{0x00}, 200))
		buf.WriteString("Classic Mac OS Resource Fork & HFS Disk Image ")
		for i := 0; i < 512; i++ {
			buf.WriteByte(byte(i * 17))
		}
		buf.Write(bytes.Repeat([]byte("ABCD"), 40))

		enc := encodeADC(buf.Bytes())
		if len(enc) >= buf.Len() {
			t.Fatalf("expected ADC to compress test data (%d >= %d)", len(enc), buf.Len())
		}
		got, err := decodeADC(enc, buf.Len())
		if err != nil {
			t.Fatalf("decodeADC round-trip: %v", err)
		}
		if !bytes.Equal(got, buf.Bytes()) {
			t.Fatal("round-trip mismatch")
		}
	})

	t.Run("corrupt_inputs_bounded", func(t *testing.T) {
		cases := []struct {
			name   string
			src    []byte
			maxOut int
		}{
			{"truncated_literal", []byte{0x85, 'a', 'b'}, 64},
			{"truncated_2byte_match", []byte{0x80, 'a', 0x00}, 64},
			{"truncated_3byte_match", []byte{0x80, 'a', 0x40, 0x00}, 64},
			{"distance_exceeds_output", []byte{0x80, 'a', 0x00, 0x05}, 64},
			{"literal_exceeds_maxOut", []byte{0x85, 1, 2, 3, 4, 5, 6}, 4},
			{"rle_exceeds_maxOut", []byte{0x80, 'A', 0x7F, 0x00, 0x00}, 10},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := decodeADC(tc.src, tc.maxOut); err == nil {
					t.Fatalf("expected error for %s, got nil", tc.name)
				}
			})
		}
	})
}

// buildUDIF wraps rawImg into a valid UDIF (.dmg) image with a koly v4 trailer,
// XML plist blkx array, and mish chunk table(s).
func buildUDIF(t *testing.T, rawImg []byte, codec uint32, chunkSectors int, precompressed []byte) []byte {
	t.Helper()
	if len(rawImg)%sectorSize != 0 {
		pad := make([]byte, len(rawImg)+(sectorSize-len(rawImg)%sectorSize))
		copy(pad, rawImg)
		rawImg = pad
	}
	totalSectors := len(rawImg) / sectorSize
	if chunkSectors <= 0 {
		chunkSectors = totalSectors
	}

	var dataFork bytes.Buffer
	type chunkSpec struct {
		typ      uint32
		secNum   uint64
		secCount uint64
		compOff  uint64
		compLen  uint64
	}
	var specs []chunkSpec

	// Add a benign comment chunk at the start to exercise 0x7FFFFFFE skipping.
	specs = append(specs, chunkSpec{typ: udifChunkComment})

	if precompressed != nil {
		dataFork.Write(precompressed)
		specs = append(specs, chunkSpec{
			typ:      codec,
			secNum:   0,
			secCount: uint64(totalSectors),
			compOff:  0,
			compLen:  uint64(len(precompressed)),
		})
	} else {
		for sec := 0; sec < totalSectors; sec += chunkSectors {
			cnt := chunkSectors
			if sec+cnt > totalSectors {
				cnt = totalSectors - sec
			}
			slice := rawImg[sec*sectorSize : (sec+cnt)*sectorSize]

			allZero := true
			for _, b := range slice {
				if b != 0 {
					allZero = false
					break
				}
			}
			if allZero && codec != udifChunkLZFSE && codec != udifChunkLZMA {
				zt := udifChunkZero
				if (sec/chunkSectors)%2 == 1 {
					zt = udifChunkIgnore
				}
				specs = append(specs, chunkSpec{typ: zt, secNum: uint64(sec), secCount: uint64(cnt)})
				continue
			}

			compOff := uint64(dataFork.Len())
			switch codec {
			case udifChunkRaw:
				dataFork.Write(slice)
				specs = append(specs, chunkSpec{
					typ: udifChunkRaw, secNum: uint64(sec), secCount: uint64(cnt),
					compOff: compOff, compLen: uint64(len(slice)),
				})
			case udifChunkADC:
				enc := encodeADC(slice)
				dataFork.Write(enc)
				specs = append(specs, chunkSpec{
					typ: udifChunkADC, secNum: uint64(sec), secCount: uint64(cnt),
					compOff: compOff, compLen: uint64(len(enc)),
				})
			case udifChunkZlib:
				var zb bytes.Buffer
				zw := zlib.NewWriter(&zb)
				if _, err := zw.Write(slice); err != nil {
					t.Fatal(err)
				}
				if err := zw.Close(); err != nil {
					t.Fatal(err)
				}
				dataFork.Write(zb.Bytes())
				specs = append(specs, chunkSpec{
					typ: udifChunkZlib, secNum: uint64(sec), secCount: uint64(cnt),
					compOff: compOff, compLen: uint64(zb.Len()),
				})
			case udifChunkLZFSE, udifChunkLZMA:
				dummy := []byte("unsupported-payload")
				dataFork.Write(dummy)
				specs = append(specs, chunkSpec{
					typ: codec, secNum: uint64(sec), secCount: uint64(cnt),
					compOff: compOff, compLen: uint64(len(dummy)),
				})
			default:
				t.Fatalf("buildUDIF: unsupported test codec 0x%08x", codec)
			}
		}
	}
	specs = append(specs, chunkSpec{typ: udifChunkEnd, secNum: uint64(totalSectors)})

	mish := make([]byte, mishHeaderSize+len(specs)*mishChunkSize)
	copy(mish[0:4], mishMagic)
	binary.BigEndian.PutUint32(mish[4:8], 1)
	binary.BigEndian.PutUint64(mish[8:16], 0)
	binary.BigEndian.PutUint64(mish[16:24], uint64(totalSectors))
	binary.BigEndian.PutUint64(mish[24:32], 0)
	binary.BigEndian.PutUint32(mish[200:204], uint32(len(specs)))
	for i, sp := range specs {
		off := mishHeaderSize + i*mishChunkSize
		binary.BigEndian.PutUint32(mish[off:off+4], sp.typ)
		binary.BigEndian.PutUint64(mish[off+8:off+16], sp.secNum)
		binary.BigEndian.PutUint64(mish[off+16:off+24], sp.secCount)
		binary.BigEndian.PutUint64(mish[off+24:off+32], sp.compOff)
		binary.BigEndian.PutUint64(mish[off+32:off+40], sp.compLen)
	}

	b64 := base64.StdEncoding.EncodeToString(mish)
	xmlPlist := fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"+
		"<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n"+
		"<plist version=\"1.0\">\n"+
		"<dict>\n"+
		"\t<key>resource-fork</key>\n"+
		"\t<dict>\n"+
		"\t\t<key>blkx</key>\n"+
		"\t\t<array>\n"+
		"\t\t\t<dict>\n"+
		"\t\t\t\t<key>Attributes</key>\n"+
		"\t\t\t\t<string>0x0050</string>\n"+
		"\t\t\t\t<key>Data</key>\n"+
		"\t\t\t\t<data>\n"+
		"\t\t\t\t%s\n"+
		"\t\t\t\t</data>\n"+
		"\t\t\t\t<key>ID</key>\n"+
		"\t\t\t\t<string>0</string>\n"+
		"\t\t\t\t<key>Name</key>\n"+
		"\t\t\t\t<string>Whole Disk</string>\n"+
		"\t\t\t</dict>\n"+
		"\t\t</array>\n"+
		"\t</dict>\n"+
		"</dict>\n"+
		"</plist>\n", b64)

	var out bytes.Buffer
	out.Write(dataFork.Bytes())
	xmlOff := uint64(out.Len())
	out.WriteString(xmlPlist)
	xmlLen := uint64(len(xmlPlist))

	koly := make([]byte, udifTrailerSize)
	copy(koly[0:4], udifMagic)
	binary.BigEndian.PutUint32(koly[4:8], udifVersion)
	binary.BigEndian.PutUint32(koly[8:12], udifTrailerSize)
	binary.BigEndian.PutUint64(koly[24:32], 0)
	binary.BigEndian.PutUint64(koly[32:40], uint64(dataFork.Len()))
	binary.BigEndian.PutUint64(koly[216:224], xmlOff)
	binary.BigEndian.PutUint64(koly[224:232], xmlLen)
	binary.BigEndian.PutUint64(koly[492:500], uint64(totalSectors))
	out.Write(koly)
	return out.Bytes()
}

// buildResourceForkWithBCEM builds a minimal valid Macintosh Resource Manager
// fork containing a single 'bcem' resource (ID 128).
func buildResourceForkWithBCEM(bcem []byte) []byte {
	const dataOff = 256
	dataLen := 4 + len(bcem)
	mapOff := dataOff + dataLen
	const mapLen = 50
	out := make([]byte, mapOff+mapLen)

	binary.BigEndian.PutUint32(out[0:4], dataOff)
	binary.BigEndian.PutUint32(out[4:8], uint32(mapOff))
	binary.BigEndian.PutUint32(out[8:12], uint32(dataLen))
	binary.BigEndian.PutUint32(out[12:16], mapLen)

	binary.BigEndian.PutUint32(out[dataOff:dataOff+4], uint32(len(bcem)))
	copy(out[dataOff+4:], bcem)

	rmap := out[mapOff:]
	copy(rmap[0:16], out[0:16])
	binary.BigEndian.PutUint16(rmap[24:26], 28) // typeListOff
	binary.BigEndian.PutUint16(rmap[26:28], 50) // nameListOff
	binary.BigEndian.PutUint16(rmap[28:30], 0)  // 1 type (count-1)
	copy(rmap[30:34], "bcem")
	binary.BigEndian.PutUint16(rmap[34:36], 0)  // 1 resource (count-1)
	binary.BigEndian.PutUint16(rmap[36:38], 10) // refList offset from typeListOff
	binary.BigEndian.PutUint16(rmap[38:40], 128)
	binary.BigEndian.PutUint16(rmap[40:42], 0xFFFF)
	return out
}

// buildNDIF constructs a Disk Copy 6 NDIF data fork and resource fork ('bcem').
func buildNDIF(t *testing.T, rawImg []byte, chunkType uint8, chunkSectors int) (dataFork []byte, rsrcFork []byte) {
	t.Helper()
	if len(rawImg)%sectorSize != 0 {
		pad := make([]byte, len(rawImg)+(sectorSize-len(rawImg)%sectorSize))
		copy(pad, rawImg)
		rawImg = pad
	}
	totalSectors := len(rawImg) / sectorSize
	if chunkSectors <= 0 {
		chunkSectors = totalSectors
	}

	var data bytes.Buffer
	type entry struct {
		sector uint32
		typ    uint8
		off    uint32
		length uint32
	}
	var entries []entry

	for sec := 0; sec < totalSectors; sec += chunkSectors {
		cnt := chunkSectors
		if sec+cnt > totalSectors {
			cnt = totalSectors - sec
		}
		slice := rawImg[sec*sectorSize : (sec+cnt)*sectorSize]

		allZero := true
		for _, b := range slice {
			if b != 0 {
				allZero = false
				break
			}
		}
		if allZero && chunkType != ndifChunkKenCode {
			entries = append(entries, entry{sector: uint32(sec), typ: ndifChunkZero})
			continue
		}

		off := uint32(data.Len())
		switch chunkType {
		case ndifChunkRaw:
			data.Write(slice)
			entries = append(entries, entry{sector: uint32(sec), typ: ndifChunkRaw, off: off, length: uint32(len(slice))})
		case ndifChunkADC:
			enc := encodeADC(slice)
			data.Write(enc)
			entries = append(entries, entry{sector: uint32(sec), typ: ndifChunkADC, off: off, length: uint32(len(enc))})
		case ndifChunkKenCode:
			dummy := []byte("KenC-payload")
			data.Write(dummy)
			entries = append(entries, entry{sector: uint32(sec), typ: ndifChunkKenCode, off: off, length: uint32(len(dummy))})
		default:
			t.Fatalf("buildNDIF: unsupported test chunk type 0x%02x", chunkType)
		}
	}
	entries = append(entries, entry{sector: uint32(totalSectors), typ: ndifChunkEnd})

	bcem := make([]byte, bcemHeaderSize+len(entries)*bcemEntrySize)
	binary.BigEndian.PutUint16(bcem[0:2], 2) // NDIF v2
	bcem[4] = 9                              // volume name "Synth Vol" as Str63 (offsets 4..67)
	copy(bcem[5:68], "Synth Vol")
	binary.BigEndian.PutUint32(bcem[68:72], uint32(totalSectors))
	binary.BigEndian.PutUint32(bcem[72:76], uint32(chunkSectors))
	binary.BigEndian.PutUint32(bcem[124:128], uint32(len(entries)))
	for i, e := range entries {
		off := bcemHeaderSize + i*bcemEntrySize
		bcem[off] = byte(e.sector >> 16)
		bcem[off+1] = byte(e.sector >> 8)
		bcem[off+2] = byte(e.sector)
		bcem[off+3] = e.typ
		binary.BigEndian.PutUint32(bcem[off+4:off+8], e.off)
		binary.BigEndian.PutUint32(bcem[off+8:off+12], e.length)
	}

	return data.Bytes(), buildResourceForkWithBCEM(bcem)
}

func TestUDIFDecompression(t *testing.T) {
	classicRaw := buildImage("Synth Vol", sampleNodes())
	hfsPlusRaw, resumeData, fragData := buildSynthHFSPlus(sigHFSP)
	bz2Bytes, err := base64.StdEncoding.DecodeString(synthVolBzip2Base64)
	if err != nil {
		t.Fatalf("decode bzip2 fixture: %v", err)
	}

	t.Run("classic_hfs_zlib", func(t *testing.T) {
		dmg := buildUDIF(t, classicRaw, udifChunkZlib, 4, nil)
		dir := t.TempDir()
		p := filepath.Join(dir, "classic-zlib.dmg")
		if err := os.WriteFile(p, dmg, 0o644); err != nil {
			t.Fatal(err)
		}
		v, err := Open(p)
		if err != nil {
			t.Fatalf("Open zlib .dmg: %v", err)
		}
		defer v.Close()
		checkVolume(t, v, ContainerUDIF)

		outDir := filepath.Join(dir, "extracted")
		res, err := v.Extract(outDir, "appledouble", ExtractOptions{SidecarStyle: "dotunderscore"})
		if err != nil {
			t.Fatalf("Extract zlib .dmg: %v", err)
		}
		files := 0
		for _, r := range res {
			if !r.IsDir {
				files++
			}
		}
		if files != 6 {
			t.Fatalf("extracted %d files, want 6", files)
		}
		got, err := os.ReadFile(filepath.Join(outDir, "Read Me"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "Hello from a Classic Mac\r" {
			t.Fatalf("ReadMe = %q", string(got))
		}
	})

	t.Run("classic_hfs_adc", func(t *testing.T) {
		dmg := buildUDIF(t, classicRaw, udifChunkADC, 6, nil)
		v, err := OpenReader(bytes.NewReader(dmg), int64(len(dmg)))
		if err != nil {
			t.Fatalf("OpenReader ADC .dmg: %v", err)
		}
		checkVolume(t, v, ContainerUDIF)
	})

	t.Run("classic_hfs_bzip2", func(t *testing.T) {
		dmg := buildUDIF(t, classicRaw, udifChunkBzip2, 0, bz2Bytes)
		v, err := OpenReader(bytes.NewReader(dmg), int64(len(dmg)))
		if err != nil {
			t.Fatalf("OpenReader bzip2 .dmg: %v", err)
		}
		checkVolume(t, v, ContainerUDIF)
	})

	t.Run("classic_hfs_apm_in_udif", func(t *testing.T) {
		apmRaw := wrapAPM(classicRaw)
		dmg := buildUDIF(t, apmRaw, udifChunkZlib, 8, nil)
		v, err := OpenReader(bytes.NewReader(dmg), int64(len(dmg)))
		if err != nil {
			t.Fatalf("OpenReader APM-in-UDIF .dmg: %v", err)
		}
		checkVolume(t, v, ContainerUDIF)
	})

	t.Run("hfsplus_zlib", func(t *testing.T) {
		dmg := buildUDIF(t, hfsPlusRaw, udifChunkZlib, 16, nil)
		v, err := OpenReader(bytes.NewReader(dmg), int64(len(dmg)))
		if err != nil {
			t.Fatalf("OpenReader HFS+ zlib .dmg: %v", err)
		}
		info := v.Info()
		if info.Container != ContainerUDIF || info.Filesystem != FilesystemHFSPlus {
			t.Fatalf("Info = %+v, want container=udif fs=hfs+", info)
		}
		outDir := t.TempDir()
		if _, err := v.Extract(outDir, "appledouble", ExtractOptions{SidecarStyle: "dotunderscore"}); err != nil {
			t.Fatalf("Extract HFS+ .dmg: %v", err)
		}
		gotResume, err := os.ReadFile(filepath.Join(outDir, "Docs", "Résumé.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotResume, resumeData) {
			t.Fatalf("Résumé.txt data mismatch")
		}
		gotFrag, err := os.ReadFile(filepath.Join(outDir, "Fragmented.bin"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotFrag, fragData) {
			t.Fatalf("Fragmented.bin data mismatch")
		}
	})

	t.Run("corrupt_lzfse_and_lzma_payloads", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			codec uint32
			want  string
		}{
			{"LZFSE", udifChunkLZFSE, "LZFSE"},
			{"LZMA", udifChunkLZMA, "LZMA"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dmg := buildUDIF(t, classicRaw, tc.codec, 8, nil)
				_, err := OpenReader(bytes.NewReader(dmg), int64(len(dmg)))
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("%s: err = %v, want decode error mentioning %s", tc.name, err, tc.want)
				}
			})
		}
	})

	t.Run("zip_bomb_rejected", func(t *testing.T) {
		var zb bytes.Buffer
		zw := zlib.NewWriter(&zb)
		_, _ = zw.Write(bytes.Repeat([]byte{'A'}, 64*1024))
		_ = zw.Close()

		tinyImg := make([]byte, sectorSize)
		dmg := buildUDIF(t, tinyImg, udifChunkZlib, 1, zb.Bytes())
		bmr, err := openUDIF(bytes.NewReader(dmg), int64(len(dmg)))
		if err != nil {
			t.Fatalf("openUDIF setup: %v", err)
		}
		buf := make([]byte, sectorSize)
		if _, err := bmr.ReadAt(buf, 0); err == nil || !strings.Contains(err.Error(), "exceeds declared size") {
			t.Fatalf("expected zip-bomb rejection, got err=%v", err)
		}
	})

	t.Run("concurrent_readat_race", func(t *testing.T) {
		dmg := buildUDIF(t, classicRaw, udifChunkZlib, 4, nil)
		bmr, err := openUDIF(bytes.NewReader(dmg), int64(len(dmg)))
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				buf := make([]byte, 1024)
				for iter := 0; iter < 20; iter++ {
					off := int64(((id*7 + iter*3) % 25) * sectorSize)
					n, err := bmr.ReadAt(buf, off)
					if err != nil || n != len(buf) {
						t.Errorf("ReadAt(%d): n=%d err=%v", off, n, err)
						return
					}
					if !bytes.Equal(buf, classicRaw[off:off+int64(len(buf))]) {
						t.Errorf("ReadAt(%d): byte mismatch", off)
						return
					}
				}
			}(g)
		}
		wg.Wait()
	})
}

func TestNDIF(t *testing.T) {
	classicRaw := buildImage("Synth Vol", sampleNodes())

	t.Run("raw_and_zero_ndif", func(t *testing.T) {
		dataFork, rsrcFork := buildNDIF(t, classicRaw, ndifChunkRaw, 4)
		v, err := OpenNDIFReader(bytes.NewReader(dataFork), int64(len(dataFork)), rsrcFork)
		if err != nil {
			t.Fatalf("OpenNDIFReader raw: %v", err)
		}
		checkVolume(t, v, ContainerNDIF)
	})

	t.Run("adc_compressed_ndif", func(t *testing.T) {
		dataFork, rsrcFork := buildNDIF(t, classicRaw, ndifChunkADC, 6)
		v, err := OpenNDIFReader(bytes.NewReader(dataFork), int64(len(dataFork)), rsrcFork)
		if err != nil {
			t.Fatalf("OpenNDIFReader ADC: %v", err)
		}
		checkVolume(t, v, ContainerNDIF)
	})

	t.Run("on_disk_ndif_with_sidecar", func(t *testing.T) {
		dataFork, rsrcFork := buildNDIF(t, classicRaw, ndifChunkADC, 4)
		dir := t.TempDir()
		p := filepath.Join(dir, "ClassicApp.img")
		if err := os.WriteFile(p, dataFork, 0o644); err != nil {
			t.Fatal(err)
		}
		var fi fork.FinderInfo
		fi.SetType("rohd")
		fi.SetCreator("ddsk")
		if err := fork.WriteSidecar(p, fork.StyleDotUnderscore, fork.Meta{
			FinderInfo:   fi,
			HasFinder:    true,
			ResourceFork: rsrcFork,
			HasResource:  true,
		}); err != nil {
			t.Fatal(err)
		}

		v, err := Open(p)
		if err != nil {
			t.Fatalf("Open NDIF with sidecar: %v", err)
		}
		defer v.Close()
		checkVolume(t, v, ContainerNDIF)

		outDir := filepath.Join(dir, "out")
		if _, err := v.Extract(outDir, "appledouble", ExtractOptions{SidecarStyle: "dotunderscore"}); err != nil {
			t.Fatalf("Extract NDIF: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(outDir, "Read Me"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "Hello from a Classic Mac\r" {
			t.Fatalf("ReadMe = %q", string(got))
		}
	})

	t.Run("corrupt_kencode_payload", func(t *testing.T) {
		dataFork, rsrcFork := buildNDIF(t, classicRaw, ndifChunkKenCode, 8)
		_, err := OpenNDIFReader(bytes.NewReader(dataFork), int64(len(dataFork)), rsrcFork)
		if err == nil || !strings.Contains(err.Error(), "KenCode") {
			t.Fatalf("KenCode NDIF: err = %v, want decode error mentioning KenCode", err)
		}
	})

	t.Run("bare_data_fork_only_ndif_actionable_error", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "MissingFork.ndif")
		if err := os.WriteFile(p, bytes.Repeat([]byte{0x42}, 4096), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Open(p)
		if err == nil || !errors.Is(err, ErrCompressedImage) || !strings.Contains(err.Error(), "bcem") {
			t.Fatalf("bare .ndif: err = %v, want ErrCompressedImage mentioning bcem resource fork", err)
		}
	})
}

func TestClassicMacRegressionFixtures(t *testing.T) {
	src := t.TempDir()
	for _, d := range []string{
		filepath.Join("System Folder", "Preferences"),
		filepath.Join("Apps", "ResEdit"),
		"Docs",
	} {
		if err := os.MkdirAll(filepath.Join(src, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	type fileFixture struct {
		rel     string
		data    []byte
		rsrc    []byte
		typ     string
		creator string
		flags   uint16
	}
	fixtures := []fileFixture{
		{
			rel:     filepath.Join("System Folder", "Preferences", "Finder Prefs"),
			data:    []byte("pref-data-v7.5.5"),
			rsrc:    []byte("pref-rsrc-bytes"),
			typ:     "pref",
			creator: "MACS",
			flags:   0x0100,
		},
		{
			rel:     filepath.Join("Apps", "ResEdit", "ResEdit 2.1.3"),
			data:    bytes.Repeat([]byte{0x4E, 0x71}, 1024),
			rsrc:    bytes.Repeat([]byte{0xDE, 0xAD, 0xBE, 0xEF}, 512),
			typ:     "APPL",
			creator: "RSED",
			flags:   0x0100,
		},
		{
			rel:     filepath.Join("Docs", "Café © 1994"),
			data:    []byte("Classic MacRoman filename + CR line endings\r"),
			rsrc:    []byte("styl-resource"),
			typ:     "TEXT",
			creator: "ttxt",
			flags:   0x0000,
		},
	}

	for _, fx := range fixtures {
		p := filepath.Join(src, fx.rel)
		if err := os.WriteFile(p, fx.data, 0o644); err != nil {
			t.Fatal(err)
		}
		var fi fork.FinderInfo
		fi.SetType(fx.typ)
		fi.SetCreator(fx.creator)
		fi.SetFlags(fx.flags)
		if err := fork.WriteSidecar(p, fork.StyleDotUnderscore, fork.Meta{
			FinderInfo:   fi,
			HasFinder:    true,
			ResourceFork: fx.rsrc,
			HasResource:  len(fx.rsrc) > 0,
		}); err != nil {
			t.Fatal(err)
		}
	}

	matrix := []struct {
		name          string
		size          string
		format        string
		wrapInAPM     bool
		wantContainer string
	}{
		{"800K_raw", "800K", FormatRaw, false, ContainerRaw},
		{"800K_dc42", "800K", FormatDC42, false, ContainerDiskCopy},
		{"1440K_raw", "1440K", FormatRaw, false, ContainerRaw},
		{"1440K_dc42", "1440K", FormatDC42, false, ContainerDiskCopy},
		{"20M_SCSI_APM", "20M", FormatRaw, true, ContainerAPM},
	}

	for _, tc := range matrix {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			imgPath := filepath.Join(work, tc.name+".img")
			_, err := Create(src, imgPath, CreateOptions{
				VolumeName: "Mac68k " + tc.name,
				Size:       tc.size,
				Format:     tc.format,
				Backend:    "dotunderscore",
			})
			if err != nil {
				t.Fatalf("Create %s: %v", tc.name, err)
			}
			if tc.wrapInAPM {
				raw, err := os.ReadFile(imgPath)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(imgPath, wrapAPM(raw), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			v, err := Open(imgPath)
			if err != nil {
				t.Fatalf("Open %s: %v", tc.name, err)
			}
			defer v.Close()

			info := v.Info()
			if info.Container != tc.wantContainer {
				t.Fatalf("container = %q, want %q", info.Container, tc.wantContainer)
			}
			if info.Filesystem != FilesystemHFS {
				t.Fatalf("filesystem = %q, want %q", info.Filesystem, FilesystemHFS)
			}
			if info.FileCount != uint32(len(fixtures)) {
				t.Fatalf("FileCount = %d, want %d", info.FileCount, len(fixtures))
			}

			outDir := filepath.Join(work, "extract")
			if _, err := v.Extract(outDir, "appledouble", ExtractOptions{SidecarStyle: "dotunderscore"}); err != nil {
				t.Fatalf("Extract %s: %v", tc.name, err)
			}

			for _, fx := range fixtures {
				ep := filepath.Join(outDir, fx.rel)
				gotData, err := os.ReadFile(ep)
				if err != nil {
					t.Fatalf("read extracted %s: %v", fx.rel, err)
				}
				if !bytes.Equal(gotData, fx.data) {
					t.Errorf("%s data fork mismatch", fx.rel)
				}
				obj, err := fork.Load(ep)
				if err != nil {
					t.Fatalf("fork.Load(%s): %v", fx.rel, err)
				}
				if obj.Meta.FinderInfo.Type() != fx.typ || obj.Meta.FinderInfo.Creator() != fx.creator {
					t.Errorf("%s Type/Creator = %q/%q, want %q/%q",
						fx.rel, obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator(), fx.typ, fx.creator)
				}
				if !bytes.Equal(obj.Meta.ResourceFork, fx.rsrc) {
					t.Errorf("%s resource fork mismatch (%d vs %d bytes)",
						fx.rel, len(obj.Meta.ResourceFork), len(fx.rsrc))
				}
			}
		})
	}

	t.Run("hfsplus_hfsx_wrapped_and_toast", func(t *testing.T) {
		hfsPlusRaw, resumeData, fragData := buildSynthHFSPlus(sigHFSP)
		hfsxRaw, _, _ := buildSynthHFSPlus(sigHFSX)

		subcases := []struct {
			name   string
			img    []byte
			wantFS string
		}{
			{"raw_hfsplus", hfsPlusRaw, FilesystemHFSPlus},
			{"raw_hfsx", hfsxRaw, FilesystemHFSX},
			{"hfs_wrapped_hfsplus", wrapHFSPlusInHFS(hfsPlusRaw), FilesystemHFSPlus},
			{"toast_2048_cd", wrapToast2048(hfsPlusRaw), FilesystemHFSPlus},
		}
		for _, sc := range subcases {
			t.Run(sc.name, func(t *testing.T) {
				v, err := OpenReader(bytes.NewReader(sc.img), int64(len(sc.img)))
				if err != nil {
					t.Fatalf("OpenReader %s: %v", sc.name, err)
				}
				if v.Info().Filesystem != sc.wantFS {
					t.Fatalf("fs = %q, want %q", v.Info().Filesystem, sc.wantFS)
				}
				outDir := t.TempDir()
				if _, err := v.Extract(outDir, "appledouble", ExtractOptions{SidecarStyle: "dotunderscore"}); err != nil {
					t.Fatalf("Extract %s: %v", sc.name, err)
				}
				gotResume, err := os.ReadFile(filepath.Join(outDir, "Docs", "Résumé.txt"))
				if err != nil || !bytes.Equal(gotResume, resumeData) {
					t.Fatalf("Résumé.txt mismatch (err=%v)", err)
				}
				gotFrag, err := os.ReadFile(filepath.Join(outDir, "Fragmented.bin"))
				if err != nil || !bytes.Equal(gotFrag, fragData) {
					t.Fatalf("Fragmented.bin (>8 extents overflow) mismatch (err=%v)", err)
				}
			})
		}
	})
}

func wrapHFSPlusInHFS(hfsp []byte) []byte {
	const wrapAlloc = 4096
	const wrapAlBlSt = 4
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
	return wrapped
}

func wrapToast2048(hfsp []byte) []byte {
	const toastBlk = 2048
	partStartBlk := 4
	partBlocks := len(hfsp) / toastBlk
	toast := make([]byte, (partStartBlk+partBlocks)*toastBlk)
	binary.BigEndian.PutUint16(toast[0:2], sigDD)
	binary.BigEndian.PutUint16(toast[2:4], toastBlk)
	pm := toast[toastBlk : toastBlk+sectorSize]
	binary.BigEndian.PutUint16(pm[0:2], sigPM)
	binary.BigEndian.PutUint32(pm[4:8], 1)
	binary.BigEndian.PutUint32(pm[8:12], uint32(partStartBlk))
	binary.BigEndian.PutUint32(pm[12:16], uint32(partBlocks))
	copy(pm[48:80], "Apple_HFS")
	copy(toast[partStartBlk*toastBlk:], hfsp)
	return toast
}
