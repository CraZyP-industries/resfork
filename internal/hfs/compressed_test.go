package hfs

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

// Compressed fixtures below were produced from the synthetic Classic HFS
// volume built by buildImage, using Apple's lzfse tool, xz, and Python's lzma
// module. The KenCode chunks were produced by a small test-only encoder.

// classic.lzfse: LZFSE (bvx2 blocks) of buildImage("Synth Vol", sampleNodes())
const fixture_classic_lzfse = "" +
	"YnZ4MgA6AABUAvAgAHgAcEccptmzFwEQyAAAABzscAOnx20ba0FQFFgnWZmphq5xdP0ewLxh3JAQ" +
	"YOb26oJxM7i4SeYNFyNAgHkRAAAAAL6JB+D44mbvdXCwutZaB6urqztNkuQyTZokSfdq0mQlSdIk" +
	"Pdj7ZjVNsnaz032RrqZJknwAPTq6PNtrpWft5cr12eXK2k2apEmSJEmSpklWkiRJkqZJkiRJkiRJ" +
	"miRJkiRJkiRJkiRJmiRJkiRJkiRJkiZJmpUkyQUAsG3Mw6sX76Htz6JbBJqa9ukbVbBYGxC6dRwT" +
	"8LkPPFz/VP8qHWEFWaisJpQnkuVd6ASqCg7aBb8oPWZRAk0tf1fKK+N1Q3f1DFHQxHOWpbrBi8oO" +
	"8InNlZRQ7MjRmatWnNvU4Yb5kBiLm4e2WoKvg89ZnFWMA3ywuhTfXISRIOqg/GNIk0kD1FkMYMv/" +
	"vJkWCnLONyOxW3DvZ0wYMKNZdb7eEwBdCLDPrpz368+SCdtFm3Vpz5YfGX8wuGB1oOzVmWEl12JP" +
	"O+DD+Wej5ouXTvx2as2M/cIVO1W05skLg/jS0ySN2VAf/je137ZdQzQ78JuuOu23M/cdezRlw3jV" +
	"bm3682VICIDycMnwXOm7by5b2e5Zq54WRHrQqOqTr24892rOjgHLJVv1aM6UGw99am2ayJy4ix+u" +
	"KvjWe8RhB80J6/O+u3Pgs0tbRqyXbdenQWGOlCjQl80MWQDvrdMOjZf26icm2Vd7hV/9deS7W3uG" +
	"LJiu2atJd67suOBdb6h0HnnzyV2L44JlytEsZIdMUvzv0IXXPo1ZMV+3XqMOpVmSgsD+HDSH98L8" +
	"7b1L612bFSRDXs89JPt9//8vcYwlilfes/e40yM05ougNO3bdQiSd7LijPyDzFDAvc8ozouDkHva" +
	"g7lVpiwr8vathBw0J1XVlR3bCc1pyzhL9qdcVYhtc6HYBZYHSEKbMun7QgAAAAAAAAAAAGBeIUHA" +
	"aBRKcHLlHUryHL3TSbfQITlqrP5A0I/u/OR4JUUommc4GAeWabv67jJHrUFowBVT4r3okWgeeA5O" +
	"YhBQwqsa7IP9hlsximfipCf4ZLtasZri8I2VIA7ytHb6nDqB88+cdyNRTcAbgYSZx9mDfMblVo/Y" +
	"SC4BYcGZwACBSN0SikBnHaEmzG7oo6QfC/zetEMguCglUzORBLrikvwhEkiRYKWg4gX3Sgz6V7dc" +
	"SqIqfHvJUADMlJOMKIVBSmCIGJ89hiHYxrJktTA5hiG4xrRktzA5hhPsZzVZElgewxGYbMMCv9gn" +
	"qD9fmIeFqH9rD7Fo4wRULjPuK2aVFVlA7tRNSTvutk4fWTmWAWJ2eCQ="

// small.lzfse: LZVN (bvxn block) of the first 2048 bytes of that image
const fixture_small_lzfse = "" +
	"YnZ4bgAIAABcAAAAaAEA8P/w//D/8LrqQkR3NZQAdzWiEBAPQAQD5BcAAAIQDYAEAATuZAAACVN5" +
	"bnRoIFZvbAA4AfA7AGdocxEIAeQIAAATEHw4AfD/8P/w//Aa4gAABgAAAAAAAABidngk"

// classic.xz: xz stream written by xz (block sizes stored in the block header)
const fixture_classic_xz = "" +
	"/Td6WFoAAATm1rRGBMCDBoB0IQEWAAAAAAAAAGCTDcDgOf8C+10AAG/9//+jt3934DWxq/XvGO3w" +
	"yrP4Y5k3M0gUlMxKdd6yrkE2orV2uD1lvgoPta4dQ7ZqYe7qaRkfzx5RGcDVLHcM5LSS8HlQnGT4" +
	"1MfAho4qqk3AqOnGNQABtD4MZiq4NarmpZ8T/Mekx1ECMvmrOjgdGpPNBIIDsf3rHau/JG0L6NCC" +
	"rKhq4j+n9wUuVJvcDQ6PFKPPKGsl7dKIDfB5yv0rup3PZFfsGIzAeNH9LiT0SfoPWW1j0Nnd/mRf" +
	"P415BGBqwP5WY9lGmNmp0Mq9gI0XoTP//N6XdIvQPCVfkmyCwSfBJSq04wHRsv+OKDcqCf/H4eEO" +
	"SvHX/rfUtYru2dpXQQ2hSHADq3CcGrdOz4iSACZO9/DsiINDZX426SKYnverqoXYmO7ZZWFL6AD9" +
	"rgeDY4p/gC+a/GSSvbQTBKg+XS0dgWvnWaw+tnRz34JAbT8Ohv7eC2FkxkQjjeOZVcicGfHYzIZJ" +
	"IvYCGFl+joatZiVOLb6sBfXc7yx0jUhGK0KpQInuj5cBLq0lgdanshhWoJa9NaPmFzYhZvsd0jrT" +
	"MAXHG5Rdi4kFsVw4v1YQWxpwL7CrhL+EguVuYgoi3p6jcarQEzwkVnYukFRBghbSnFrS8lmWKVP9" +
	"fcNumAygcnf/0Kisd2OXQ7jKEIBlrF4g+jr2zV7BXPs/rApLR/oB2CpfslEysrKPxHMrQztTddLZ" +
	"FFGghAU3MpsjDmP4AuK9ZFBG7L6+5XOT+67xUodOMSz3tub3i5N/Vnr/SltDd+q0qnzii8qgt8hB" +
	"Jy8+KZF+DSNuHjNoyiEhSKs9VGKRn43N6ZHBS7enE5UjdT37N53TpoMVK+fFfzzK7BesMsDRkZas" +
	"AadpbFkrcoZhCfkavgtNf8bqgCIiCjTWYlZRwbyX/47DE0dQxKf+mTF+NxL6DZtyNky27479UnD/" +
	"+nSMB2yX3mcBziQIweu/qINOR3pePxYLFKo4AQ78VD4jB13j3FW8d2Q02ZMinqDO6PJESj1OnjoH" +
	"Bx7LAAAAGH4dxjXbH0UAAZ8GgHQAAFzzhB6xxGf7AgAAAAAEWVo="

// classic_py.xz: xz stream written by Python's lzma module (no sizes in the block header)
const fixture_classic_py_xz = "" +
	"/Td6WFoAAATm1rRGAgAhARYAAAB0L+Wj4Dn/AvtdAABv/f//o7d/d+A1sav17xjt8Mqz+GOZNzNI" +
	"FJTMSnXesq5BNqK1drg9Zb4KD7WuHUO2amHu6mkZH88eURnA1Sx3DOS0kvB5UJxk+NTHwIaOKqpN" +
	"wKjpxjUAAbQ+DGYquDWq5qWfE/zHpMdRAjL5qzo4HRqTzQSCA7H96x2rvyRtC+jQgqyoauI/p/cF" +
	"LlSb3A0OjxSjzyhrJe3SiA3wecr9K7qdz2RX7BiMwHjR/S4k9En6D1ltY9DZ3f5kXz+NeQRgasD+" +
	"VmPZRpjZqdDKvYCNF6Ez//zel3SL0DwlX5JsgsEnwSUqtOMB0bL/jig3Kgn/x+HhDkrx1/631LWK" +
	"7tnaV0ENoUhwA6twnBq3Ts+IkgAmTvfw7IiDQ2V+NukimJ73q6qF2Jju2WVhS+gA/a4Hg2OKf4Av" +
	"mvxkkr20EwSoPl0tHYFr51msPrZ0c9+CQG0/Dob+3gthZMZEI43jmVXInBnx2MyGSSL2AhhZfo6G" +
	"rWYlTi2+rAX13O8sdI1IRitCqUCJ7o+XAS6tJYHWp7IYVqCWvTWj5hc2IWb7HdI60zAFxxuUXYuJ" +
	"BbFcOL9WEFsacC+wq4S/hILlbmIKIt6eo3Gq0BM8JFZ2LpBUQYIW0pxa0vJZlilT/X3DbpgMoHJ3" +
	"/9CorHdjl0O4yhCAZaxeIPo69s1ewVz7P6wKS0f6AdgqX7JRMrKyj8RzK0M7U3XS2RRRoIQFNzKb" +
	"Iw5j+ALivWRQRuy+vuVzk/uu8VKHTjEs97bm94uTf1Z6/0pbQ3fqtKp84ovKoLfIQScvPimRfg0j" +
	"bh4zaMohIUirPVRikZ+NzemRwUu3pxOVI3U9+zed06aDFSvnxX88yuwXrDLA0ZGWrAGnaWxZK3KG" +
	"YQn5Gr4LTX/G6oAiIgo01mJWUcG8l/+OwxNHUMSn/pkxfjcS+g2bcjZMtu+O/VJw//p0jAdsl95n" +
	"Ac4kCMHrv6iDTkd6Xj8WCxSqOAEO/FQ+Iwdd49xVvHdkNNmTIp6gzujyREo9Tp46BwceywAAABh+" +
	"HcY12x9FAAGXBoB0AAAxcdfyscRn+wIAAAAABFla"

// KenCode chunks of 8 sectors each, lengths [150 317 375 348]
const fixture_classic_kencode = "" +
	"AB/4AjkhIjuaygA7mtEITxIAzx5gXAAACrywBDzp1ZAAACVN5bnRoIFZvbPzHrVmAjhynB5gIAAA" +
	"Tj3/1m4cPSkMrY2N5AzOTe2kDCQIbYwubm0sZAmsLGG/7q7MFAZD//j4H/mLtAckRlYXIgUGF1bC" +
	"z/ddePDjyPO5Mrm3urkxspazN7k1lrezFrYyujoyuX+6+RYAOTGwszKQMjC6MIB/vhXXzDk5uTH/" +
	"vnr5/4ADhwqOEZUYnB+jJqotsTS4O79CxknNUNRX217iZels8HP3ev4BhQiMD5MWmh2hJKgrrzK2" +
	"Ob1AxEfLTtJV2R/9zgY+dq7nH1ePx/gwaKDZEUmBufIqYprTC0N7s+wkXJTNBT11reYeVo7G/zdv" +
	"p9gQSIC48SlhmdIKQnqy6yNZ/7k8wEPHSs5R1VjcX+Nm6m3xdPh7/wKGCY0QlBebHqIlqSywM7c6" +
	"vkHFSMxP01baXeFk6GvvcvZ5/QCEB4sOkh/5WZHKAjpyquMbU4vD/DRspN0VTYW99i5mntcPR3+3" +
	"6CBYkMkBOXGp4hpSisL7M2uj3BRMhLz1LWWd1g5Gfrbpjk6/L5/wHH//gEAf5NxkfznWR/wDy//6" +
	"W1I/sNJH/gHl/gA/8DChEYHyYtNDtCSVBXXmVsc3qBiI+WnaSrsrnAx87V3OPq8fj/Bg0UGyIpMD" +
	"c+RUxTWmFob3Z9hIuSmaCnrrU/+8w8rR2N/m7fT7AgkQFx4lLDM6QUhPVl1ka3J5gIeOlZyjqrG4" +
	"v8bN1Nvi6fD3/gUMExohKC82PURLUllgZ24/91fIOKkZifpq20u8LJ0Nfe5ezz+gEIDxYdJCsyOU" +
	"BHTlVcY2pxeH+GjZSboqmwt77FzNPa4ejv9v0ECxIZICc/8uNTxDSlFYX2ZtdHuCiZCXnqWss7rB" +
	"yM/W3eTr8vkABw4VHCMqMTg/Rk1UW2JpcHd+hYyTmqGor7a9xMvS2eAxz93r+f4C74AP+AIBxZnJ" +
	"hZyByc3Jj/3zYgy5tjC5tH+/dhCsje6AF/wD3CmgAAAQAAA6BuIGYAgAAJTtGg3+0q3m/gA+AB4A" +
	"A7HP8n+AsgQB3ocBUkJAZJCf9x9HARaR/4r/lc8sDATdeYA7r/AJ/tqv8AAAGAAiCAAe8OYCEqby" +
	"3OjQQKze2OYCn40IAiGws0c8AHnn/YcAyZABEAB2OYmP8BAAXp18AOnffvdWr0JsCBEFwcHMAzMT" +
	"Ig7msoAAYPPtzEyIAiI3sesIgR+9CIDZ8M4A6kysLIQJrK1ccVRFWFR0dHh0INPYASn7QM5s4UD/" +
	"bFDh48919MBGvNRbxwAyTqbBkxldHRlcphEcFdEQk5NU1dE1TATnMIC84hAX+LGYAtYzAHwjOuwH" +
	"HwAXwBCAC2AGSV/rvrX8AmZr12uVyOCCoKCYhuTCta9zApPYgJzZKgn4UgwCayDALwkHUADkBBCE" +
	"0s5AjOTCzy9BxREFUQVRFU1RA03qAq8TgIsD+U6gGL2AIL4AKL6AO4T5YfPOJgDYS9i2rTtyyBa4" +
	"V8MePhVpAf0nTnt2oamAICLi6Zkdm9qrUMfnt4EPRv+H5GcAHWAWYA9gCAzX//v4DAA="

var fixtureKenCodeChunkLens = []int{150, 317, 375, 348}

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func paddedClassic(t *testing.T) []byte {
	t.Helper()
	raw := buildImage("Synth Vol", sampleNodes())
	if len(raw)%sectorSize != 0 {
		raw = append(raw, make([]byte, sectorSize-len(raw)%sectorSize)...)
	}
	return raw
}

func TestUDIFLZFSEAndLZMA(t *testing.T) {
	raw := paddedClassic(t)
	for _, tc := range []struct {
		name  string
		codec uint32
		data  string
	}{
		{"lzfse", udifChunkLZFSE, fixture_classic_lzfse},
		{"lzma_xz", udifChunkLZMA, fixture_classic_xz},
		{"lzma_xz_without_block_sizes", udifChunkLZMA, fixture_classic_py_xz},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dmg := buildUDIF(t, raw, tc.codec, 0, mustB64(t, tc.data))
			v, err := OpenReader(bytes.NewReader(dmg), int64(len(dmg)))
			if err != nil {
				t.Fatalf("OpenReader: %v", err)
			}
			checkVolume(t, v, ContainerUDIF)
			dir := t.TempDir()
			p := filepath.Join(dir, "image.dmg")
			if err := os.WriteFile(p, dmg, 0o644); err != nil {
				t.Fatal(err)
			}
			v2, err := Open(p)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer v2.Close()
			checkVolume(t, v2, ContainerUDIF)
		})
	}

	t.Run("lzvn_block", func(t *testing.T) {
		out, err := decodeLZFSE(mustB64(t, fixture_small_lzfse), 2048)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out, raw[:2048]) {
			t.Fatal("LZVN output mismatch")
		}
	})

	t.Run("corrupt_payloads_fail", func(t *testing.T) {
		for _, codec := range []uint32{udifChunkLZFSE, udifChunkLZMA} {
			dmg := buildUDIF(t, raw, codec, 8, nil) // dummy payload
			if _, err := OpenReader(bytes.NewReader(dmg), int64(len(dmg))); err == nil {
				t.Fatalf("codec 0x%x: expected error for corrupt chunk", codec)
			}
		}
		if _, err := decodeLZFSE(mustB64(t, fixture_classic_lzfse)[:40], len(raw)); err == nil {
			t.Fatal("truncated LZFSE: expected error")
		}
		if _, err := decodeXZ(mustB64(t, fixture_classic_xz)[:40], len(raw)); err == nil {
			t.Fatal("truncated xz: expected error")
		}
		if _, err := decodeLZFSE(mustB64(t, fixture_classic_lzfse), 1024); err == nil {
			t.Fatal("LZFSE output beyond declared size: expected error")
		}
	})
}

// buildKenCodeNDIF builds an NDIF data fork and bcem resource fork whose
// chunks are the precompressed KenCode chunks in fixture_classic_kencode.
func buildKenCodeNDIF(t *testing.T, raw []byte) (dataFork, rsrcFork []byte) {
	t.Helper()
	chunks := mustB64(t, fixture_classic_kencode)
	var data bytes.Buffer
	type entry struct {
		sector uint32
		typ    uint8
		off    uint32
		length uint32
	}
	var entries []entry
	pos := 0
	sec := 0
	total := len(raw) / sectorSize
	for _, n := range fixtureKenCodeChunkLens {
		entries = append(entries, entry{uint32(sec), ndifChunkKenCode, uint32(data.Len()), uint32(n)})
		data.Write(chunks[pos : pos+n])
		pos += n
		sec += 8
	}
	if pos != len(chunks) || sec < total {
		t.Fatalf("kencode fixture layout mismatch: pos=%d len=%d sec=%d total=%d", pos, len(chunks), sec, total)
	}
	entries = append(entries, entry{uint32(total), ndifChunkEnd, 0, 0})
	bcem := make([]byte, bcemHeaderSize+len(entries)*bcemEntrySize)
	binary.BigEndian.PutUint16(bcem[0:2], 10)
	binary.BigEndian.PutUint32(bcem[68:72], uint32(total))
	binary.BigEndian.PutUint32(bcem[72:76], 8)
	binary.BigEndian.PutUint32(bcem[124:128], uint32(len(entries)))
	for i, e := range entries {
		o := bcemHeaderSize + i*bcemEntrySize
		bcem[o] = byte(e.sector >> 16)
		bcem[o+1] = byte(e.sector >> 8)
		bcem[o+2] = byte(e.sector)
		bcem[o+3] = e.typ
		binary.BigEndian.PutUint32(bcem[o+4:o+8], e.off)
		binary.BigEndian.PutUint32(bcem[o+8:o+12], e.length)
	}
	return data.Bytes(), buildResourceForkWithBCEM(bcem)
}

func TestNDIFKenCode(t *testing.T) {
	raw := paddedClassic(t)
	dataFork, rsrcFork := buildKenCodeNDIF(t, raw)
	v, err := OpenNDIFReader(bytes.NewReader(dataFork), int64(len(dataFork)), rsrcFork)
	if err != nil {
		t.Fatalf("OpenNDIFReader KenCode: %v", err)
	}
	checkVolume(t, v, ContainerNDIF)

	dir := t.TempDir()
	p := filepath.Join(dir, "KenCode.img")
	if err := os.WriteFile(p, dataFork, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fork.WriteSidecar(p, fork.StyleDotUnderscore, fork.Meta{ResourceFork: rsrcFork, HasResource: true}); err != nil {
		t.Fatal(err)
	}
	v2, err := Open(p)
	if err != nil {
		t.Fatalf("Open KenCode NDIF: %v", err)
	}
	defer v2.Close()
	checkVolume(t, v2, ContainerNDIF)

	// Corrupt chunk data must fail rather than return garbage.
	bad := append([]byte(nil), dataFork...)
	for i := range bad {
		bad[i] = 0
	}
	if v3, err := OpenNDIFReader(bytes.NewReader(bad), int64(len(bad)), rsrcFork); err == nil {
		rm := findEntryOrNil(v3, "Read Me")
		if rm != nil {
			if d, rerr := v3.ReadFork(*rm, false); rerr == nil && string(d) == "Hello from a Classic Mac\r" {
				t.Fatal("corrupt KenCode data decoded successfully")
			}
		}
	}
}

func findEntryOrNil(v *Volume, name string) *Entry {
	for _, e := range v.List() {
		if e.Name == name {
			e := e
			return &e
		}
	}
	return nil
}

func TestNDIFSectorCountOffset(t *testing.T) {
	// Real bcem resources keep the sector count at offset 68. Put a different
	// value at offset 64 (inside the Str63 name) and drop the end marker's
	// sector so the header count decides the size.
	raw := paddedClassic(t)
	dataFork, rsrcFork := buildNDIF(t, raw, ndifChunkADC, 6)
	bcem, _, err := extractRsrcByType(rsrcFork, "bcem")
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.BigEndian.Uint32(bcem[68:72]); got != uint32(len(raw)/sectorSize) {
		t.Fatalf("fixture sector count at 68 = %d", got)
	}
	binary.BigEndian.PutUint32(bcem[64:68], 0x7fffffff)
	// Remove the terminator entry so the last chunk ends at totalBlocks.
	n := int(binary.BigEndian.Uint32(bcem[124:128]))
	last := bcemHeaderSize + (n-1)*bcemEntrySize
	if bcem[last+3] != ndifChunkEnd {
		t.Fatal("expected terminator entry")
	}
	binary.BigEndian.PutUint32(bcem[124:128], uint32(n-1))
	bmr, err := parseBCEM(bytes.NewReader(dataFork), int64(len(dataFork)), bcem[:last])
	if err != nil {
		t.Fatal(err)
	}
	if bmr.size != int64(len(raw)) {
		t.Fatalf("virtual size = %d, want %d", bmr.size, len(raw))
	}
}

func wrapContainer(t *testing.T, format string, data, rsrc []byte) []byte {
	t.Helper()
	f := &codec.File{Name: "Synth Image", Type: "rohd", Creator: "ddsk", DataFork: data, ResourceFork: rsrc, HasFinder: true}
	switch format {
	case "macbinary":
		return codec.EncodeMacBinary(f)
	case "binhex":
		return codec.EncodeBinHex(f)
	case "applesingle":
		return codec.EncodeAppleSingle(f)
	}
	t.Fatalf("unknown format %s", format)
	return nil
}

func TestWrappedDiskImages(t *testing.T) {
	raw := paddedClassic(t)
	ndifData, ndifRsrc := buildKenCodeNDIF(t, raw)
	adcData, adcRsrc := buildNDIF(t, raw, ndifChunkADC, 4)
	lzfseDMG := buildUDIF(t, raw, udifChunkLZFSE, 0, mustB64(t, fixture_classic_lzfse))

	for _, format := range []string{"macbinary", "binhex", "applesingle"} {
		for _, img := range []struct {
			name      string
			data      []byte
			rsrc      []byte
			container string
		}{
			{"kencode_ndif", ndifData, ndifRsrc, ContainerNDIF},
			{"adc_ndif", adcData, adcRsrc, ContainerNDIF},
			{"lzfse_dmg", lzfseDMG, nil, ContainerUDIF},
			{"raw", raw, nil, ContainerRaw},
		} {
			t.Run(format+"/"+img.name, func(t *testing.T) {
				dir := t.TempDir()
				p := filepath.Join(dir, "wrapped.bin")
				if err := os.WriteFile(p, wrapContainer(t, format, img.data, img.rsrc), 0o644); err != nil {
					t.Fatal(err)
				}
				v, err := Open(p)
				if err != nil {
					t.Fatalf("Open wrapped image: %v", err)
				}
				defer v.Close()
				checkVolume(t, v, img.container)
			})
		}
	}

	t.Run("wrapped_ndif_without_resource_fork", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "Missing.hqx")
		f := &codec.File{Name: "Missing.smi", Type: "rohd", Creator: "ddsk", DataFork: ndifData}
		if err := os.WriteFile(p, codec.EncodeBinHex(f), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Open(p)
		if err == nil || !errors.Is(err, ErrCompressedImage) {
			t.Fatalf("err = %v, want ErrCompressedImage", err)
		}
	})
}

func TestBlueSCSICompressedAndWrappedSources(t *testing.T) {
	raw := paddedClassic(t)
	ndifData, ndifRsrc := buildKenCodeNDIF(t, raw)
	lzmaDMG := buildUDIF(t, raw, udifChunkLZMA, 0, mustB64(t, fixture_classic_py_xz))

	writeNDIF := func(dir, name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, ndifData, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := fork.WriteSidecar(p, fork.StyleDotUnderscore, fork.Meta{ResourceFork: ndifRsrc, HasResource: true}); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("hd_from_kencode_ndif", func(t *testing.T) {
		dir := t.TempDir()
		src := writeNDIF(dir, "Source.img")
		res, err := PrepareBlueSCSI(src, BlueSCSIOptions{OutDir: filepath.Join(dir, "sd"), Kind: BlueSCSIKindHD, SCSIID: 1, SCSIIDSet: true, Label: "Ken"})
		if err != nil {
			t.Fatalf("PrepareBlueSCSI: %v", err)
		}
		if res.SourceContainer != ContainerNDIF {
			t.Fatalf("source container = %q", res.SourceContainer)
		}
	})

	for _, tc := range []struct {
		name string
		make func(dir string) string
		want string
	}{
		{"cd_from_kencode_ndif", func(dir string) string { return writeNDIF(dir, "Source.img") }, ContainerNDIF},
		{"cd_from_lzma_dmg", func(dir string) string {
			p := filepath.Join(dir, "Source.dmg")
			os.WriteFile(p, lzmaDMG, 0o644)
			return p
		}, ContainerUDIF},
		{"cd_from_binhex_ndif", func(dir string) string {
			p := filepath.Join(dir, "Source.hqx")
			os.WriteFile(p, wrapContainer(t, "binhex", ndifData, ndifRsrc), 0o644)
			return p
		}, ContainerNDIF},
		{"cd_from_macbinary_lzma_dmg", func(dir string) string {
			p := filepath.Join(dir, "Source.bin")
			os.WriteFile(p, wrapContainer(t, "macbinary", lzmaDMG, nil), 0o644)
			return p
		}, ContainerUDIF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			src := tc.make(dir)
			out := filepath.Join(dir, "sd")
			res, err := PrepareBlueSCSI(src, BlueSCSIOptions{OutDir: out, Kind: BlueSCSIKindCD, Label: "Disc"})
			if err != nil {
				t.Fatalf("PrepareBlueSCSI: %v", err)
			}
			if res.SourceContainer != tc.want {
				t.Fatalf("source container = %q, want %q", res.SourceContainer, tc.want)
			}
			got, err := os.ReadFile(res.Output)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) < len(raw) || !bytes.Equal(got[:len(raw)], raw) {
				t.Fatalf("CD output does not start with the decoded image (%d bytes)", len(got))
			}
		})
	}
}
