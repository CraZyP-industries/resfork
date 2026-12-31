package hfs

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// buildCodecNDIF wraps one compressed chunk (plus an optional raw tail) in an
// NDIF data fork and bcem resource fork.
func buildCodecNDIF(t *testing.T, chunkType uint8, comp []byte, sectors int) (dataFork, bcem []byte) {
	t.Helper()
	dataFork = append([]byte(nil), comp...)
	entries := []struct {
		sector uint32
		typ    uint8
		off    uint32
		length uint32
	}{
		{0, chunkType, 0, uint32(len(comp))},
		{uint32(sectors), ndifChunkEnd, 0, 0},
	}
	bcem = make([]byte, bcemHeaderSize+len(entries)*bcemEntrySize)
	binary.BigEndian.PutUint16(bcem[0:2], 2)
	bcem[4] = 9
	copy(bcem[5:68], "Synth Vol")
	binary.BigEndian.PutUint32(bcem[68:72], uint32(sectors))
	binary.BigEndian.PutUint32(bcem[72:76], uint32(sectors))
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
	return dataFork, bcem
}

func buildResourceForkWith(resources map[string][]byte) []byte {
	// Minimal resource fork with one resource of each type, IDs 128.
	type res struct {
		typ  string
		data []byte
	}
	var list []res
	for _, typ := range []string{"bcem", "bcm#"} {
		if d, ok := resources[typ]; ok {
			list = append(list, res{typ, d})
		}
	}
	const dataOff = 256
	dataLen := 0
	for _, r := range list {
		dataLen += 4 + len(r.data)
	}
	mapOff := dataOff + dataLen
	// map: 28 bytes header area, then type list
	typeListOff := 28
	typeListLen := 2 + len(list)*8
	refListLen := len(list) * 12
	mapLen := typeListOff + typeListLen + refListLen + 2
	out := make([]byte, mapOff+mapLen)
	binary.BigEndian.PutUint32(out[0:4], dataOff)
	binary.BigEndian.PutUint32(out[4:8], uint32(mapOff))
	binary.BigEndian.PutUint32(out[8:12], uint32(dataLen))
	binary.BigEndian.PutUint32(out[12:16], uint32(mapLen))

	offsets := make([]int, len(list))
	pos := dataOff
	for i, r := range list {
		offsets[i] = pos - dataOff
		binary.BigEndian.PutUint32(out[pos:pos+4], uint32(len(r.data)))
		copy(out[pos+4:], r.data)
		pos += 4 + len(r.data)
	}
	rmap := out[mapOff:]
	copy(rmap[0:16], out[0:16])
	binary.BigEndian.PutUint16(rmap[24:26], uint16(typeListOff))
	binary.BigEndian.PutUint16(rmap[26:28], uint16(mapLen-2))
	binary.BigEndian.PutUint16(rmap[typeListOff:typeListOff+2], uint16(len(list)-1))
	refBase := typeListOff + typeListLen
	for i, r := range list {
		te := typeListOff + 2 + i*8
		copy(rmap[te:te+4], r.typ)
		binary.BigEndian.PutUint16(rmap[te+4:te+6], 0)
		binary.BigEndian.PutUint16(rmap[te+6:te+8], uint16(refBase-typeListOff+i*12))
		re := refBase + i*12
		binary.BigEndian.PutUint16(rmap[re:re+2], 128)
		binary.BigEndian.PutUint16(rmap[re+2:re+4], 0xFFFF)
		rmap[re+5] = byte(offsets[i] >> 16)
		rmap[re+6] = byte(offsets[i] >> 8)
		rmap[re+7] = byte(offsets[i])
	}
	return out
}

func readAllAt(t *testing.T, r io.ReaderAt, n int64) []byte {
	t.Helper()
	buf := make([]byte, n)
	if _, err := r.ReadAt(buf, 0); err != nil && err != io.EOF {
		t.Fatalf("ReadAt: %v", err)
	}
	return buf
}

func syntheticCodecPayload(size int) []byte {
	// Structured payload exercising literal runs, 2-byte alternating repeats,
	// zero runs, and longer LZSS back-references (both overlapping and non-overlapping).
	out := make([]byte, 0, size)
	pattern := []byte("ResFork-Classic-Mac-HFS-Block-Payload-0123456789ABCDEF")
	for len(out) < size {
		// Repeating 2-byte pair
		for i := 0; i < 32 && len(out)+2 <= size; i++ {
			out = append(out, 0xAA, 0x55)
		}
		// Literal varied bytes
		for i := 0; i < 40 && len(out) < size; i++ {
			out = append(out, byte((len(out)*7+i*13)&0xFF))
		}
		// Repeated structured phrase (triggers LZSS back-references)
		for rep := 0; rep < 3 && len(out) < size; rep++ {
			need := len(pattern)
			if len(out)+need > size {
				need = size - len(out)
			}
			out = append(out, pattern[:need]...)
		}
		// Zero run
		for i := 0; i < 64 && len(out) < size; i++ {
			out = append(out, 0)
		}
	}
	return out[:size]
}

func TestNDIFShrinkWrapCodecs(t *testing.T) {
	cases := []struct {
		name   string
		typ    uint8
		outLen int
		encode func([]byte) []byte
	}{
		{"rle", ndifChunkRLE, 4096 + 128, encodeAppleRLE},
		{"lzh", ndifChunkLZH, 4608, encodeAppleLZH},
		{"stuffit", ndifChunkStuffIt, 8192, encodeShrinkWrap},
		{"stuffit_multi_subblock", ndifChunkStuffIt, 131072, func(p []byte) []byte {
			return append(encodeShrinkWrap(p[:65536]), encodeShrinkWrap(p[65536:])...)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := syntheticCodecPayload(tc.outLen)
			comp := tc.encode(want)
			sectors := (tc.outLen + sectorSize - 1) / sectorSize
			data, bcem := buildCodecNDIF(t, tc.typ, comp, sectors)
			rsrc := buildResourceForkWith(map[string][]byte{"bcem": bcem})
			bmr, err := parseBCEM(bytes.NewReader(data), int64(len(data)), mustBCEM(t, rsrc))
			if err != nil {
				t.Fatalf("parseBCEM: %v", err)
			}
			got := readAllAt(t, bmr, bmr.size)
			if len(got) < tc.outLen {
				t.Fatalf("decoded %d bytes, want at least %d", len(got), tc.outLen)
			}
			if !bytes.Equal(got[:tc.outLen], want) {
				t.Fatalf("%s decoded output does not match synthetic plaintext", tc.name)
			}
			for _, b := range got[tc.outLen:] {
				if b != 0 {
					t.Fatalf("%s padding is not zero", tc.name)
				}
			}
		})
	}

	// Also verify opening a complete synthetic HFS volume compressed with each codec.
	raw := buildImage("Synth Vol", sampleNodes())
	for _, tc := range []struct {
		name   string
		typ    uint8
		encode func([]byte) []byte
	}{
		{"rle_volume", ndifChunkRLE, encodeAppleRLE},
		{"lzh_volume", ndifChunkLZH, encodeAppleLZH},
		{"stuffit_volume", ndifChunkStuffIt, encodeShrinkWrap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			comp := tc.encode(raw)
			sectors := len(raw) / sectorSize
			data, bcem := buildCodecNDIF(t, tc.typ, comp, sectors)
			rsrc := buildResourceForkWith(map[string][]byte{"bcem": bcem})
			v, err := OpenNDIFReader(bytes.NewReader(data), int64(len(data)), rsrc)
			if err != nil {
				t.Fatalf("OpenNDIFReader(%s): %v", tc.name, err)
			}
			defer v.Close()
			checkVolume(t, v, ContainerNDIF)
		})
	}
}

func mustBCEM(t *testing.T, rsrc []byte) []byte {
	t.Helper()
	b, ok, err := extractRsrcByType(rsrc, "bcem")
	if err != nil || !ok {
		t.Fatalf("bcem missing: %v %v", ok, err)
	}
	return b
}

func TestNDIFEncryptedStillRefused(t *testing.T) {
	raw := buildImage("Synth Vol", sampleNodes())
	data, rsrc := buildNDIF(t, raw, ndifChunkRaw, 4)
	bcem := mustBCEM(t, rsrc)
	binary.BigEndian.PutUint32(bcem[116:120], 1)
	rsrc = buildResourceForkWith(map[string][]byte{"bcem": bcem})
	_, err := OpenNDIFReader(bytes.NewReader(data), int64(len(data)), rsrc)
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("encrypted ShrinkWrap")) {
		t.Fatalf("encrypted image: err = %v, want encrypted ShrinkWrap refusal", err)
	}
}

func bcmSeg(number, count uint16, id byte) []byte {
	b := make([]byte, bcmSegHeaderSize)
	binary.BigEndian.PutUint16(b[0:2], number)
	binary.BigEndian.PutUint16(b[2:4], count)
	for i := 4; i < 20; i++ {
		b[i] = id
	}
	return b
}

func writeSegment(t *testing.T, path string, data, rsrc []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fork.WriteSidecar(path, fork.StyleDotUnderscore, fork.Meta{
		ResourceFork: rsrc,
		HasResource:  true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSegmentedNDIF(t *testing.T) {
	raw := buildImage("Synth Vol", sampleNodes())
	if len(raw)%sectorSize != 0 {
		t.Fatalf("image not sector aligned")
	}
	total := len(raw) / sectorSize
	cut := (total / 2) * sectorSize
	parts := [][]byte{raw[:cut], raw[cut:]}

	dir := t.TempDir()
	names := []string{"Disk Image.img", "Disk Image part two"}
	for i, part := range parts {
		data, rsrc := buildNDIF(t, part, ndifChunkADC, 4)
		bcem := mustBCEM(t, rsrc)
		binary.BigEndian.PutUint32(bcem[84:88], 1)
		rsrc = buildResourceForkWith(map[string][]byte{
			"bcem": bcem,
			"bcm#": bcmSeg(uint16(i+1), 2, 0x5a),
		})
		writeSegment(t, filepath.Join(dir, names[i]), data, rsrc)
	}
	// An unrelated segmented image in the same folder must be ignored.
	{
		data, rsrc := buildNDIF(t, parts[0], ndifChunkRaw, 4)
		bcem := mustBCEM(t, rsrc)
		binary.BigEndian.PutUint32(bcem[84:88], 1)
		rsrc = buildResourceForkWith(map[string][]byte{"bcem": bcem, "bcm#": bcmSeg(2, 2, 0x11)})
		writeSegment(t, filepath.Join(dir, "Other.imgpart"), data, rsrc)
	}

	for _, name := range names {
		v, err := Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("Open %s: %v", name, err)
		}
		checkVolume(t, v, ContainerNDIF)
		v.Close()
	}

	// Missing part: remove the second segment and expect a clear error.
	if err := os.Remove(filepath.Join(dir, names[1])); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "._"+names[1]))
	_, err := Open(filepath.Join(dir, names[0]))
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("missing part")) {
		t.Fatalf("missing segment: err = %v, want missing part error", err)
	}
}

func TestSegmentedNDIFWithoutInfo(t *testing.T) {
	raw := buildImage("Synth Vol", sampleNodes())
	data, rsrc := buildNDIF(t, raw, ndifChunkRaw, 4)
	bcem := mustBCEM(t, rsrc)
	binary.BigEndian.PutUint32(bcem[84:88], 1)
	rsrc = buildResourceForkWith(map[string][]byte{"bcem": bcem})
	dir := t.TempDir()
	p := filepath.Join(dir, "seg.img")
	writeSegment(t, p, data, rsrc)
	_, err := Open(p)
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("bcm#")) {
		t.Fatalf("segmented without bcm#: err = %v", err)
	}
}

func TestSegmentedNDIFRealLayout(t *testing.T) {
	// Real Disk Copy 6 segmented NDIF layout: only segment 1 carries 'bcem',
	// later segments carry only 'bcm#', and the compressed data fork is split
	// across segments at arbitrary byte offsets (including mid-chunk).
	raw := buildImage("Synth Vol", sampleNodes())
	data, rsrc := buildNDIF(t, raw, ndifChunkADC, 4)
	bcem := mustBCEM(t, rsrc)
	binary.BigEndian.PutUint32(bcem[84:88], 1)

	if len(data) < 30 {
		t.Fatalf("data too short to split: %d", len(data))
	}
	cut1 := len(data)/3 + 7 // intentionally non-aligned, mid-chunk
	cut2 := (2*len(data))/3 + 3
	slices := [][]byte{data[:cut1], data[cut1:cut2], data[cut2:]}

	dir := t.TempDir()
	names := []string{"Install 01of03.smi", "Install 02of03.part", "Install 03of03.part"}
	for i, sl := range slices {
		resMap := map[string][]byte{"bcm#": bcmSeg(uint16(i+1), 3, 0x7c)}
		if i == 0 {
			resMap["bcem"] = bcem
		}
		writeSegment(t, filepath.Join(dir, names[i]), sl, buildResourceForkWith(resMap))
	}

	// Opening from any part (including .part files without 'bcem') must succeed.
	for _, name := range names {
		p := filepath.Join(dir, name)
		if !IsDiskImage(p) {
			t.Errorf("IsDiskImage(%s) = false, want true", name)
		}
		v, err := Open(p)
		if err != nil {
			t.Fatalf("Open %s: %v", name, err)
		}
		checkVolume(t, v, ContainerNDIF)
		v.Close()
	}

	// Removing segment 1 must produce a clear missing-part error when opening part 2.
	if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "._"+names[0]))
	_, err := Open(filepath.Join(dir, names[1]))
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("missing part")) {
		t.Fatalf("missing segment 1: err = %v, want missing part error", err)
	}
}
