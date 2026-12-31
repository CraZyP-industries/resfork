package hfs

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// buildSynthDART builds a synthetic Apple DART floppy image from raw sector
// data (padded to sizeKiB*1024). If forceRawBlock >= 0, that block is stored
// uncompressed with the 0xFFFF length marker.
func buildSynthDART(t *testing.T, raw []byte, cmp uint8, diskType uint8, sizeKiB uint16, forceRawBlock int) []byte {
	t.Helper()
	diskBytes := int(sizeKiB) * 1024
	if len(raw) > diskBytes {
		t.Fatalf("raw image %d exceeds %d KiB DART floppy", len(raw), sizeKiB)
	}
	padded := make([]byte, diskBytes)
	copy(padded, raw)

	tableEntries := dartSmallBlocks
	if sizeKiB > 800 {
		tableEntries = dartLargeBlocks
	}
	activeBlocks := int(sizeKiB) / 20
	hdr := make([]byte, 4+tableEntries*2)
	hdr[0] = cmp
	hdr[1] = diskType
	binary.BigEndian.PutUint16(hdr[2:4], sizeKiB)

	var body bytes.Buffer
	for i := 0; i < activeBlocks; i++ {
		blk := make([]byte, dartBlockBytes)
		copy(blk[:dartDataBytes], padded[i*dartDataBytes:(i+1)*dartDataBytes])
		// Populate deterministic non-zero tag bytes to confirm they are stripped cleanly.
		for j := 0; j < dartTagBytes; j++ {
			blk[dartDataBytes+j] = byte((i + j) & 0xFF)
		}

		if i == forceRawBlock {
			binary.BigEndian.PutUint16(hdr[4+i*2:4+i*2+2], dartUncompressedMarker)
			body.Write(blk)
			continue
		}

		switch cmp {
		case dartCmpUncompressed:
			binary.BigEndian.PutUint16(hdr[4+i*2:4+i*2+2], dartBlockBytes)
			body.Write(blk)
		case dartCmpRLE:
			comp := encodeAppleRLE(blk)
			if len(comp)%2 != 0 {
				t.Fatalf("RLE output length %d not even", len(comp))
			}
			binary.BigEndian.PutUint16(hdr[4+i*2:4+i*2+2], uint16(len(comp)/2))
			body.Write(comp)
		case dartCmpLZH:
			comp := encodeAppleLZH(blk)
			binary.BigEndian.PutUint16(hdr[4+i*2:4+i*2+2], uint16(len(comp)))
			body.Write(comp)
		default:
			t.Fatalf("unknown cmp %d", cmp)
		}
	}
	return append(hdr, body.Bytes()...)
}

func TestDARTDiskImages(t *testing.T) {
	raw := buildImage("Synth Vol", sampleNodes())

	cases := []struct {
		name          string
		cmp           uint8
		diskType      uint8
		sizeKiB       uint16
		forceRawBlock int
	}{
		{"uncompressed_800k", dartCmpUncompressed, 1, 800, -1},
		{"rle_800k", dartCmpRLE, 1, 800, -1},
		{"lzh_800k", dartCmpLZH, 1, 800, -1},
		{"rle_1440k_with_raw_fallback", dartCmpRLE, 16, 1440, 0},
		{"lzh_400k", dartCmpLZH, 1, 400, -1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dart := buildSynthDART(t, raw, tc.cmp, tc.diskType, tc.sizeKiB, tc.forceRawBlock)
			if !isDART(bytes.NewReader(dart), int64(len(dart))) {
				t.Fatalf("isDART returned false for %s", tc.name)
			}
			v, err := OpenReader(bytes.NewReader(dart), int64(len(dart)))
			if err != nil {
				t.Fatalf("OpenReader(%s): %v", tc.name, err)
			}
			defer v.Close()
			checkVolume(t, v, ContainerDART)

			// Verify IsDiskImage hint recognizes extensionless DART files by content.
			p := filepath.Join(t.TempDir(), "floppy_no_ext")
			if err := os.WriteFile(p, dart, 0o644); err != nil {
				t.Fatal(err)
			}
			if !IsDiskImage(p) {
				t.Fatalf("IsDiskImage returned false for %s", tc.name)
			}
		})
	}
}

func TestDARTRejectsInvalidHeaders(t *testing.T) {
	raw := buildImage("Synth Vol", sampleNodes())
	if isDART(bytes.NewReader(raw), int64(len(raw))) {
		t.Fatalf("raw HFS image was misidentified as DART")
	}

	valid := buildSynthDART(t, raw, dartCmpRLE, 1, 800, -1)
	// Truncated payload must fail detection.
	if isDART(bytes.NewReader(valid[:len(valid)-10]), int64(len(valid)-10)) {
		t.Fatalf("truncated DART image should not pass isDART")
	}
	// Bad compression byte must fail detection.
	badCmp := append([]byte(nil), valid...)
	badCmp[0] = 9
	if isDART(bytes.NewReader(badCmp), int64(len(badCmp))) {
		t.Fatalf("bad compression byte should not pass isDART")
	}
}
