package hfs

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

func buildBlkxResourceFork(mishBlocks [][]byte) []byte {
	const dataOff = 256
	dataLen := 0
	for _, m := range mishBlocks {
		dataLen += 4 + len(m)
	}
	mapOff := dataOff + dataLen
	typeListOff := 28
	typeListLen := 2 + 8 // 1 resource type ("blkx")
	refListLen := len(mishBlocks) * 12
	mapLen := typeListOff + typeListLen + refListLen + 2
	out := make([]byte, mapOff+mapLen)
	binary.BigEndian.PutUint32(out[0:4], dataOff)
	binary.BigEndian.PutUint32(out[4:8], uint32(mapOff))
	binary.BigEndian.PutUint32(out[8:12], uint32(dataLen))
	binary.BigEndian.PutUint32(out[12:16], uint32(mapLen))

	offsets := make([]int, len(mishBlocks))
	pos := dataOff
	for i, m := range mishBlocks {
		offsets[i] = pos - dataOff
		binary.BigEndian.PutUint32(out[pos:pos+4], uint32(len(m)))
		copy(out[pos+4:], m)
		pos += 4 + len(m)
	}
	rmap := out[mapOff:]
	copy(rmap[0:16], out[0:16])
	binary.BigEndian.PutUint16(rmap[24:26], uint16(typeListOff))
	binary.BigEndian.PutUint16(rmap[26:28], uint16(mapLen-2))
	binary.BigEndian.PutUint16(rmap[typeListOff:typeListOff+2], 0) // 1 type
	te := typeListOff + 2
	copy(rmap[te:te+4], "blkx")
	binary.BigEndian.PutUint16(rmap[te+4:te+6], uint16(len(mishBlocks)-1))
	refBase := typeListOff + typeListLen
	binary.BigEndian.PutUint16(rmap[te+6:te+8], uint16(refBase-typeListOff))
	for i := range mishBlocks {
		re := refBase + i*12
		binary.BigEndian.PutUint16(rmap[re:re+2], uint16(int16(i-1)))
		binary.BigEndian.PutUint16(rmap[re+2:re+4], 0xFFFF)
		rmap[re+5] = byte(offsets[i] >> 16)
		rmap[re+6] = byte(offsets[i] >> 8)
		rmap[re+7] = byte(offsets[i])
	}
	return out
}

func buildSynthMish(baseSector, secCount uint64, chunkType uint32, compOff, compLen uint64) []byte {
	m := make([]byte, mishHeaderSize+2*mishChunkSize)
	copy(m[0:4], mishMagic)
	binary.BigEndian.PutUint32(m[4:8], 1)
	binary.BigEndian.PutUint64(m[8:16], baseSector)
	binary.BigEndian.PutUint64(m[16:24], secCount)
	binary.BigEndian.PutUint32(m[200:204], 2)
	// Chunk 0
	c0 := m[mishHeaderSize : mishHeaderSize+mishChunkSize]
	binary.BigEndian.PutUint32(c0[0:4], chunkType)
	binary.BigEndian.PutUint64(c0[8:16], 0)
	binary.BigEndian.PutUint64(c0[16:24], secCount)
	binary.BigEndian.PutUint64(c0[24:32], compOff)
	binary.BigEndian.PutUint64(c0[32:40], compLen)
	// End chunk
	c1 := m[mishHeaderSize+mishChunkSize : mishHeaderSize+2*mishChunkSize]
	binary.BigEndian.PutUint32(c1[0:4], udifChunkEnd)
	binary.BigEndian.PutUint64(c1[8:16], secCount)
	return m
}

func buildBinaryRsrcUDIF(t *testing.T, raw []byte, embedRsrc bool) (dataFork, extRsrc []byte) {
	t.Helper()
	if len(raw)%sectorSize != 0 {
		t.Fatalf("raw image must be sector-aligned")
	}
	totalSectors := uint64(len(raw) / sectorSize)
	half := totalSectors / 2

	// First half raw, second half zlib-compressed across two blkx mish resources.
	part0 := raw[:half*sectorSize]
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(raw[half*sectorSize:]); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	part1 := zbuf.Bytes()

	var df bytes.Buffer
	df.Write(part0)
	p1Off := uint64(df.Len())
	df.Write(part1)
	dataLen := uint64(df.Len())

	mish0 := buildSynthMish(0, half, udifChunkRaw, 0, uint64(len(part0)))
	mish1 := buildSynthMish(half, totalSectors-half, udifChunkZlib, p1Off, uint64(len(part1)))
	rsrc := buildBlkxResourceFork([][]byte{mish0, mish1})

	koly := make([]byte, udifTrailerSize)
	copy(koly[0:4], udifMagic)
	binary.BigEndian.PutUint32(koly[4:8], udifVersion)
	binary.BigEndian.PutUint32(koly[8:12], 0) // classic binary-rsrc UDIF often sets hdrSize=0
	binary.BigEndian.PutUint64(koly[24:32], 0)
	binary.BigEndian.PutUint64(koly[32:40], dataLen)
	if embedRsrc {
		rsrcOff := uint64(df.Len())
		df.Write(rsrc)
		binary.BigEndian.PutUint64(koly[40:48], rsrcOff)
		binary.BigEndian.PutUint64(koly[48:56], uint64(len(rsrc)))
	} else {
		extRsrc = rsrc
	}
	binary.BigEndian.PutUint64(koly[492:500], totalSectors)
	df.Write(koly)
	return df.Bytes(), extRsrc
}

func TestUDIFBinaryResourceEmbedded(t *testing.T) {
	raw := buildImage("Synth Vol", sampleNodes())
	dmg, _ := buildBinaryRsrcUDIF(t, raw, true)

	v, err := OpenReader(bytes.NewReader(dmg), int64(len(dmg)))
	if err != nil {
		t.Fatalf("OpenReader(binary-rsrc UDIF): %v", err)
	}
	defer v.Close()
	checkVolume(t, v, ContainerUDIF)
}

func TestUDIFBinaryResourceExternalSidecarAndMacBinary(t *testing.T) {
	raw := buildImage("Synth Vol", sampleNodes())
	dmg, rsrc := buildBinaryRsrcUDIF(t, raw, false)

	// 1. Companion AppleDouble ._ sidecar
	dir := t.TempDir()
	p := filepath.Join(dir, "legacy.dmg")
	if err := os.WriteFile(p, dmg, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fork.WriteSidecar(p, fork.StyleDotUnderscore, fork.Meta{
		ResourceFork: rsrc,
		HasResource:  true,
	}); err != nil {
		t.Fatal(err)
	}
	v, err := Open(p)
	if err != nil {
		t.Fatalf("Open(sidecar binary-rsrc UDIF): %v", err)
	}
	checkVolume(t, v, ContainerUDIF)
	v.Close()

	// 2. MacBinary-wrapped binary-resource UDIF
	mb := codec.EncodeMacBinary(&codec.File{
		Name:         "legacy.dmg",
		Type:         "rohd",
		Creator:      "ddsk",
		DataFork:     dmg,
		ResourceFork: rsrc,
	})
	mbPath := filepath.Join(dir, "legacy.dmg.bin")
	if err := os.WriteFile(mbPath, mb, 0o644); err != nil {
		t.Fatal(err)
	}
	v2, err := Open(mbPath)
	if err != nil {
		t.Fatalf("Open(MacBinary binary-rsrc UDIF): %v", err)
	}
	checkVolume(t, v2, ContainerUDIF)
	v2.Close()
}
