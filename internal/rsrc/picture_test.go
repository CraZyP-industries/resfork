package rsrc

import (
	"bytes"
	"encoding/binary"
	"image"
	"strings"
	"testing"
)

func be16b(v int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(v)) }

func rectb(t, l, b, r int) []byte {
	var o []byte
	for _, v := range []int{t, l, b, r} {
		o = append(o, be16b(v)...)
	}
	return o
}

// pictV2 builds a version 2 picture with the given frame and opcode bytes.
func pictV2(frame []byte, ops ...[]byte) []byte {
	out := append(be16b(0), frame...)
	out = append(out, 0x00, 0x11, 0x02, 0xFF)
	out = append(out, 0x0C, 0x00)
	out = append(out, make([]byte, 24)...)
	for _, o := range ops {
		out = append(out, o...)
	}
	return append(out, 0x00, 0xFF)
}

func op16(op int, data ...[]byte) []byte {
	o := be16b(op)
	for _, d := range data {
		o = append(o, d...)
	}
	return o
}

func rgbAt(img image.Image, x, y int) [3]uint8 {
	r, g, b, _ := img.At(x, y).RGBA()
	return [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
}

func TestPICTShapes(t *testing.T) {
	frame := rectb(0, 0, 20, 30)
	red := op16(0x001A, []byte{0xFF, 0x00, 0x00, 0x00, 0x00, 0x00})
	paint := op16(0x0034, rectb(2, 2, 8, 10))
	line := op16(0x0020, rectb(15, 0, 15, 29))
	pic := pictV2(frame, red, paint, line)
	img, ver, partial, note, err := DecodePICT(pic)
	if err != nil || ver != 2 || partial {
		t.Fatalf("decode: err=%v ver=%d partial=%v note=%s", err, ver, partial, note)
	}
	if img.Bounds().Dx() != 30 || img.Bounds().Dy() != 20 {
		t.Fatalf("bounds %v", img.Bounds())
	}
	if c := rgbAt(img, 5, 5); c != [3]uint8{255, 0, 0} {
		t.Fatalf("painted pixel = %v", c)
	}
	if c := rgbAt(img, 20, 15); c != [3]uint8{255, 0, 0} {
		t.Fatalf("line pixel = %v", c)
	}
	if c := rgbAt(img, 25, 2); c != [3]uint8{255, 255, 255} {
		t.Fatalf("background pixel = %v", c)
	}
	// PICT file header: 512 bytes before the picture.
	file := append(make([]byte, 512), pic...)
	if _, _, _, _, err := DecodePICT(file); err != nil {
		t.Fatalf("PICT file: %v", err)
	}
}

func TestPICTV1BitmapPackBits(t *testing.T) {
	// 16x2 1-bit bitmap, rows packed: row 0 = 8 black + 8 white, row 1 inverse.
	var pic []byte
	pic = append(pic, be16b(0)...)
	pic = append(pic, rectb(0, 0, 2, 16)...)
	pic = append(pic, 0x11, 0x01)
	pic = append(pic, 0x98) // PackBitsRect
	pic = append(pic, be16b(2)...)
	pic = append(pic, rectb(0, 0, 2, 16)...)
	pic = append(pic, rectb(0, 0, 2, 16)...)
	pic = append(pic, rectb(0, 0, 2, 16)...)
	pic = append(pic, be16b(0)...)
	// each row: literal 2 bytes
	pic = append(pic, 3, 1, 0xFF, 0x00)
	pic = append(pic, 3, 1, 0x00, 0xFF)
	pic = append(pic, 0xFF)
	img, ver, partial, note, err := DecodePICT(pic)
	if err != nil || ver != 1 || partial {
		t.Fatalf("decode: err=%v ver=%d partial=%v note=%s", err, ver, partial, note)
	}
	if c := rgbAt(img, 3, 0); c != [3]uint8{0, 0, 0} {
		t.Fatalf("(3,0) = %v", c)
	}
	if c := rgbAt(img, 12, 0); c != [3]uint8{255, 255, 255} {
		t.Fatalf("(12,0) = %v", c)
	}
	if c := rgbAt(img, 12, 1); c != [3]uint8{0, 0, 0} {
		t.Fatalf("(12,1) = %v", c)
	}
}

func TestPICT8BitPixmap(t *testing.T) {
	var pix []byte
	pix = append(pix, be16b(0x8000|4)...) // pixmap, rowBytes 4
	pix = append(pix, rectb(0, 0, 2, 4)...)
	pix = append(pix, make([]byte, 4+12)...) // pmVersion/packType, packSize, hRes, vRes
	pix = append(pix, be16b(0)...)           // pixelType
	pix = append(pix, be16b(8)...)           // pixelSize
	pix = append(pix, be16b(1)...)           // cmpCount
	pix = append(pix, be16b(8)...)           // cmpSize
	pix = append(pix, make([]byte, 12)...)
	// color table: 2 entries
	pix = append(pix, make([]byte, 6)...)
	pix = append(pix, be16b(1)...)
	pix = append(pix, be16b(0)...)
	pix = append(pix, 0xFF, 0, 0, 0, 0, 0) // red
	pix = append(pix, be16b(1)...)
	pix = append(pix, 0, 0, 0, 0, 0xFF, 0) // blue
	pix = append(pix, rectb(0, 0, 2, 4)...)
	pix = append(pix, rectb(0, 0, 2, 4)...)
	pix = append(pix, be16b(0)...)
	pix = append(pix, 0, 0, 1, 1, 1, 1, 0, 0)
	pic := pictV2(rectb(0, 0, 2, 4), op16(0x0098, pix))
	img, _, partial, note, err := DecodePICT(pic)
	if err != nil || partial {
		t.Fatalf("decode: err=%v partial=%v note=%s", err, partial, note)
	}
	if c := rgbAt(img, 0, 0); c != [3]uint8{255, 0, 0} {
		t.Fatalf("(0,0) = %v", c)
	}
	if c := rgbAt(img, 3, 0); c != [3]uint8{0, 0, 255} {
		t.Fatalf("(3,0) = %v", c)
	}
	if c := rgbAt(img, 0, 1); c != [3]uint8{0, 0, 255} {
		t.Fatalf("(0,1) = %v", c)
	}
}

func TestPICTUnsupportedOpcodePartial(t *testing.T) {
	paint := op16(0x0034, rectb(0, 0, 4, 4))
	pic := pictV2(rectb(0, 0, 10, 10), paint, []byte{0x00, 0x7F})
	// 0x007F? reserved skip. Use an opcode that is not skippable: none? 0x0000 is nop.
	// Use opcode 0xFFFF? reserved with length. Use something unknown below.
	_ = pic
	pic = pictV2(rectb(0, 0, 10, 10), paint)
	// replace EndPic with nothing and append truncated bits opcode
	pic = pic[:len(pic)-2]
	pic = append(pic, 0x00, 0x98, 0x00)
	img, _, partial, note, err := DecodePICT(pic)
	if err != nil {
		t.Fatal(err)
	}
	if !partial || note == "" || img == nil {
		t.Fatalf("expected partial preview, got partial=%v note=%q", partial, note)
	}
	if c := rgbAt(img, 1, 1); c != [3]uint8{0, 0, 0} {
		t.Fatalf("earlier drawing lost: %v", c)
	}
}

func TestPICTRejectsNonPicture(t *testing.T) {
	if _, _, _, _, err := DecodePICT(bytes.Repeat([]byte{1}, 100)); err == nil {
		t.Fatal("expected error")
	}
	if _, _, _, _, err := DecodePICT(pictV2(rectb(0, 0, 0, 0))); err == nil {
		t.Fatal("expected error for empty frame")
	}
}

func packBitsRow(row []byte) []byte {
	var out []byte
	for i := 0; i < len(row); {
		j := i
		for j < len(row) && row[j] == row[i] && j-i < 128 {
			j++
		}
		if j-i >= 2 {
			out = append(out, byte(257-(j-i)), row[i])
			i = j
			continue
		}
		k := i
		for k < len(row) && k-i < 128 && (k+1 >= len(row) || row[k] != row[k+1]) {
			k++
		}
		out = append(out, byte(k-i-1))
		out = append(out, row[i:k]...)
		i = k
	}
	return out
}

func TestMacPaint(t *testing.T) {
	data := make([]byte, 512)
	binary.BigEndian.PutUint32(data, 2)
	for y := 0; y < 720; y++ {
		row := make([]byte, 72)
		if y == 0 {
			row[0] = 0x80
		}
		if y == 719 {
			row[71] = 0x01
		}
		data = append(data, packBitsRow(row)...)
	}
	img, err := DecodeMacPaint(data)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 576 || img.Bounds().Dy() != 720 {
		t.Fatalf("bounds %v", img.Bounds())
	}
	if c := rgbAt(img, 0, 0); c != [3]uint8{0, 0, 0} {
		t.Fatalf("(0,0) = %v", c)
	}
	if c := rgbAt(img, 1, 0); c != [3]uint8{255, 255, 255} {
		t.Fatalf("(1,0) = %v", c)
	}
	if c := rgbAt(img, 575, 719); c != [3]uint8{0, 0, 0} {
		t.Fatalf("(575,719) = %v", c)
	}
	if _, err := DecodeMacPaint(data[:600]); err == nil {
		t.Fatal("expected error for truncated MacPaint")
	}
}

func TestPictureDataURL(t *testing.T) {
	img, _, _, _, err := DecodePICT(pictV2(rectb(0, 0, 3, 3)))
	if err != nil {
		t.Fatal(err)
	}
	du, err := encodePNGDataURL(img)
	if err != nil || !strings.HasPrefix(du, "data:image/png;base64,") {
		t.Fatalf("data url: %v %q", err, du)
	}
}
