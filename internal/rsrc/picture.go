package rsrc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
)

// Picture previews: QuickDraw PICT (version 1 and 2) and MacPaint images.

// PictureInfo is a rendered picture preview.
type PictureInfo struct {
	Kind    string `json:"kind"`         // "PICT" or "MacPaint"
	Source  string `json:"source"`       // "data", "data+512" (PICT file), or "resource"
	ID      int16  `json:"id,omitempty"` // resource ID when Source is "resource"
	Name    string `json:"name,omitempty"`
	Version int    `json:"version,omitempty"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Partial bool   `json:"partial,omitempty"` // drawing stopped at an unsupported opcode
	Note    string `json:"note,omitempty"`
	DataURL string `json:"data_url,omitempty"`
}

const maxPicturePixels = 16 << 20

type pictReader struct {
	b   []byte
	pos int
}

func (p *pictReader) left() int { return len(p.b) - p.pos }

func (p *pictReader) u8() (int, error) {
	if p.pos+1 > len(p.b) {
		return 0, errors.New("truncated PICT")
	}
	v := int(p.b[p.pos])
	p.pos++
	return v, nil
}

func (p *pictReader) u16() (int, error) {
	if p.pos+2 > len(p.b) {
		return 0, errors.New("truncated PICT")
	}
	v := int(binary.BigEndian.Uint16(p.b[p.pos:]))
	p.pos += 2
	return v, nil
}

func (p *pictReader) i16() (int, error) {
	v, err := p.u16()
	return int(int16(v)), err
}

func (p *pictReader) skip(n int) error {
	if n < 0 || p.pos+n > len(p.b) {
		return errors.New("truncated PICT")
	}
	p.pos += n
	return nil
}

func (p *pictReader) rect() (image.Rectangle, error) {
	t, err1 := p.i16()
	l, err2 := p.i16()
	b, err3 := p.i16()
	r, err4 := p.i16()
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return image.Rectangle{}, errors.New("truncated PICT")
	}
	return image.Rect(l, t, r, b), nil
}

func (p *pictReader) align(v2 bool) {
	if v2 && p.pos%2 == 1 {
		p.pos++
	}
}

type pictCanvas struct {
	img         *image.NRGBA
	origin      image.Point
	fg          color.NRGBA
	bg          color.NRGBA
	unsupported string
	pen         image.Point
	pnSize      image.Point
	last        image.Rectangle
}

func newCanvas(frame image.Rectangle) (*pictCanvas, error) {
	w, h := frame.Dx(), frame.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("PICT frame is empty (%dx%d)", w, h)
	}
	if w > 8192 || h > 8192 || w*h > maxPicturePixels {
		return nil, fmt.Errorf("PICT frame is too large to preview (%dx%d)", w, h)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 0xFF, 0xFF, 0xFF, 0xFF
	}
	return &pictCanvas{
		img:    img,
		origin: frame.Min,
		fg:     color.NRGBA{A: 0xFF},
		bg:     color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		pnSize: image.Pt(1, 1),
	}, nil
}

func (c *pictCanvas) set(x, y int, col color.NRGBA) {
	x -= c.origin.X
	y -= c.origin.Y
	if image.Pt(x, y).In(c.img.Rect) {
		c.img.SetNRGBA(x, y, col)
	}
}

func (c *pictCanvas) get(x, y int) color.NRGBA {
	x -= c.origin.X
	y -= c.origin.Y
	if image.Pt(x, y).In(c.img.Rect) {
		return c.img.NRGBAAt(x, y)
	}
	return color.NRGBA{}
}

func (c *pictCanvas) fillRect(r image.Rectangle, col color.NRGBA) {
	r = r.Intersect(c.img.Rect.Add(c.origin))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c.set(x, y, col)
		}
	}
}

func (c *pictCanvas) invertRect(r image.Rectangle) {
	r = r.Intersect(c.img.Rect.Add(c.origin))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p := c.get(x, y)
			c.set(x, y, color.NRGBA{R: 255 - p.R, G: 255 - p.G, B: 255 - p.B, A: 0xFF})
		}
	}
}

func (c *pictCanvas) frameRect(r image.Rectangle, col color.NRGBA) {
	if r.Empty() {
		return
	}
	c.fillRect(image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+1), col)
	c.fillRect(image.Rect(r.Min.X, r.Max.Y-1, r.Max.X, r.Max.Y), col)
	c.fillRect(image.Rect(r.Min.X, r.Min.Y, r.Min.X+1, r.Max.Y), col)
	c.fillRect(image.Rect(r.Max.X-1, r.Min.Y, r.Max.X, r.Max.Y), col)
}

// inOval reports whether pixel (x, y) is inside the oval inscribed in r.
func inOval(r image.Rectangle, x, y int) bool {
	a := float64(r.Dx()) / 2
	b := float64(r.Dy()) / 2
	if a <= 0 || b <= 0 {
		return false
	}
	dx := (float64(x)+0.5-float64(r.Min.X))/a - 1
	dy := (float64(y)+0.5-float64(r.Min.Y))/b - 1
	return dx*dx+dy*dy <= 1
}

func (c *pictCanvas) oval(r image.Rectangle, fill bool, col color.NRGBA) {
	clip := r.Intersect(c.img.Rect.Add(c.origin))
	for y := clip.Min.Y; y < clip.Max.Y; y++ {
		for x := clip.Min.X; x < clip.Max.X; x++ {
			if !inOval(r, x, y) {
				continue
			}
			if fill || !inOval(r, x-1, y) || !inOval(r, x+1, y) || !inOval(r, x, y-1) || !inOval(r, x, y+1) {
				c.set(x, y, col)
			}
		}
	}
}

func (c *pictCanvas) line(x0, y0, x1, y1 int, col color.NRGBA) {
	dx := abs(x1 - x0)
	dy := -abs(y1 - y0)
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	err := dx + dy
	for n := 0; n < 1<<16; n++ {
		c.set(x0, y0, col)
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

var qdColors = map[uint32]color.NRGBA{
	30:  {R: 255, G: 255, B: 255, A: 255},
	33:  {A: 255},
	69:  {R: 0xFC, G: 0xF3, B: 0x05, A: 255},
	137: {R: 0xF2, G: 0x08, B: 0x84, A: 255},
	205: {R: 0xDD, B: 0x08, A: 255},
	273: {G: 0xAB, B: 0xEA, A: 255},
	341: {G: 0x80, B: 0x11, A: 255},
	409: {B: 0xD4, A: 255},
}

// unpackBits decodes PackBits data into exactly out bytes.
func unpackBits(src []byte, out int) ([]byte, int, error) {
	dst := make([]byte, 0, out)
	i := 0
	for len(dst) < out {
		if i >= len(src) {
			return nil, 0, errors.New("truncated PackBits data")
		}
		n := int(int8(src[i]))
		i++
		switch {
		case n >= 0:
			cnt := n + 1
			if i+cnt > len(src) {
				return nil, 0, errors.New("truncated PackBits literal")
			}
			dst = append(dst, src[i:i+cnt]...)
			i += cnt
		case n != -128:
			cnt := 1 - n
			if i >= len(src) {
				return nil, 0, errors.New("truncated PackBits run")
			}
			for k := 0; k < cnt; k++ {
				dst = append(dst, src[i])
			}
			i++
		}
	}
	if len(dst) > out {
		dst = dst[:out]
	}
	return dst, i, nil
}

type pixHeader struct {
	pixmap    bool
	rowBytes  int
	bounds    image.Rectangle
	packType  int
	pixelSize int
	cmpCount  int
	cmpSize   int
}

func (p *pictReader) bitmapHeader() (pixHeader, error) {
	var h pixHeader
	rb, err := p.u16()
	if err != nil {
		return h, err
	}
	h.pixmap = rb&0x8000 != 0
	h.rowBytes = rb & 0x3FFF
	h.bounds, err = p.rect()
	if err != nil {
		return h, err
	}
	if !h.pixmap {
		h.pixelSize = 1
		return h, nil
	}
	if err := p.skip(4); err != nil { // pmVersion, packType
		return h, err
	}
	h.packType = int(binary.BigEndian.Uint16(p.b[p.pos-2:]))
	if err := p.skip(12); err != nil { // packSize, hRes, vRes
		return h, err
	}
	vals := make([]int, 4)
	for i := range vals {
		if vals[i], err = p.u16(); err != nil {
			return h, err
		}
	}
	h.pixelSize, h.cmpCount, h.cmpSize = vals[1], vals[2], vals[3]
	_ = vals[0]
	return h, p.skip(12) // planeBytes, pmTable, pmReserved
}

func (p *pictReader) colorTable() ([]color.NRGBA, error) {
	if err := p.skip(6); err != nil {
		return nil, err
	}
	n, err := p.u16()
	if err != nil {
		return nil, err
	}
	count := n + 1
	if count > 256 {
		return nil, fmt.Errorf("PICT color table has %d entries", count)
	}
	pal := make([]color.NRGBA, 256)
	for i := 0; i < count; i++ {
		if p.pos+8 > len(p.b) {
			return nil, errors.New("truncated PICT color table")
		}
		idx := int(binary.BigEndian.Uint16(p.b[p.pos:]))
		c := color.NRGBA{
			R: p.b[p.pos+2],
			G: p.b[p.pos+4],
			B: p.b[p.pos+6],
			A: 0xFF,
		}
		p.pos += 8
		if idx < 256 {
			pal[idx] = c
		} else if i < 256 {
			pal[i] = c
		}
	}
	return pal, nil
}

// readPixelData reads the pixel data of one bitmap/pixmap.
func (p *pictReader) readPixelData(h pixHeader, packedOpcode bool, bitmap bool) ([][]byte, error) {
	rows := h.bounds.Dy()
	if rows < 0 || h.rowBytes <= 0 || h.rowBytes > 1<<16 || rows > 8192 {
		return nil, fmt.Errorf("bad PICT bitmap size (rowBytes %d, rows %d)", h.rowBytes, rows)
	}
	packed := packedOpcode && (bitmap || h.rowBytes >= 8)
	if h.pixmap {
		switch h.packType {
		case 1:
			packed = false
		case 2:
			packed = true
		default:
			packed = h.rowBytes >= 8
		}
		if h.pixelSize == 16 && h.packType == 3 {
			packed = true
		}
	}
	out := make([][]byte, rows)
	for y := 0; y < rows; y++ {
		if !packed {
			if p.pos+h.rowBytes > len(p.b) {
				return nil, errors.New("truncated PICT bitmap data")
			}
			out[y] = p.b[p.pos : p.pos+h.rowBytes]
			p.pos += h.rowBytes
			continue
		}
		var cnt int
		if h.rowBytes > 250 {
			v, err := p.u16()
			if err != nil {
				return nil, err
			}
			cnt = v
		} else {
			v, err := p.u8()
			if err != nil {
				return nil, err
			}
			cnt = v
		}
		if p.pos+cnt > len(p.b) {
			return nil, errors.New("truncated PICT packed row")
		}
		want := h.rowBytes
		if h.pixmap && h.pixelSize == 32 && h.packType != 1 {
			// 32-bit rows are packed as three component planes of width pixels.
			want = (h.rowBytes / 4) * 3
		}
		row, _, err := unpackBits(p.b[p.pos:p.pos+cnt], want)
		if err != nil {
			return nil, err
		}
		p.pos += cnt
		out[y] = row
	}
	return out, nil
}

func pixelAt(row []byte, h pixHeader, x int, pal []color.NRGBA) color.NRGBA {
	switch {
	case !h.pixmap || h.pixelSize == 1:
		if x>>3 >= len(row) {
			return color.NRGBA{A: 255}
		}
		if row[x>>3]&(0x80>>uint(x&7)) != 0 {
			return color.NRGBA{A: 255}
		}
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	case h.pixelSize == 2:
		i := x >> 2
		if i >= len(row) {
			return color.NRGBA{A: 255}
		}
		v := (row[i] >> uint(6-2*(x&3))) & 3
		return pal[v]
	case h.pixelSize == 4:
		i := x >> 1
		if i >= len(row) {
			return color.NRGBA{A: 255}
		}
		v := row[i]
		if x&1 == 0 {
			v >>= 4
		}
		return pal[v&0x0F]
	case h.pixelSize == 8:
		if x >= len(row) {
			return color.NRGBA{A: 255}
		}
		return pal[row[x]]
	case h.pixelSize == 16:
		if 2*x+1 >= len(row) {
			return color.NRGBA{A: 255}
		}
		v := binary.BigEndian.Uint16(row[2*x:])
		ex := func(c uint16) uint8 { return uint8((c & 0x1F) * 255 / 31) }
		return color.NRGBA{R: ex(v >> 10), G: ex(v >> 5), B: ex(v), A: 255}
	case h.pixelSize == 32:
		if h.packType == 4 || len(row) == (h.rowBytes/4)*3 && h.rowBytes%4 == 0 && h.packType != 1 {
			w := h.rowBytes / 4
			if 2*w+x >= len(row) || x >= w {
				return color.NRGBA{A: 255}
			}
			return color.NRGBA{R: row[x], G: row[w+x], B: row[2*w+x], A: 255}
		}
		if 4*x+3 >= len(row) {
			return color.NRGBA{A: 255}
		}
		return color.NRGBA{R: row[4*x+1], G: row[4*x+2], B: row[4*x+3], A: 255}
	}
	return color.NRGBA{A: 255}
}

func (c *pictCanvas) blit(h pixHeader, rows [][]byte, pal []color.NRGBA, src, dst image.Rectangle) {
	if src.Dx() <= 0 || src.Dy() <= 0 || dst.Dx() <= 0 || dst.Dy() <= 0 {
		return
	}
	clip := dst.Intersect(c.img.Rect.Add(c.origin))
	for y := clip.Min.Y; y < clip.Max.Y; y++ {
		sy := src.Min.Y + (y-dst.Min.Y)*src.Dy()/dst.Dy()
		ry := sy - h.bounds.Min.Y
		if ry < 0 || ry >= len(rows) {
			continue
		}
		for x := clip.Min.X; x < clip.Max.X; x++ {
			sx := src.Min.X + (x-dst.Min.X)*src.Dx()/dst.Dx()
			rx := sx - h.bounds.Min.X
			if rx < 0 || rx >= h.bounds.Dx() {
				continue
			}
			c.set(x, y, pixelAt(rows[ry], h, rx, pal))
		}
	}
}

// IsPICT reports the offset of PICT picture data: 0 for a 'PICT' resource or
// bare picture, 512 for a PICT file with the 512-byte header.
func pictStart(b []byte) (int, bool) {
	for _, off := range []int{0, 512} {
		if len(b) < off+12 {
			continue
		}
		p := b[off:]
		// version 2: 00 11 02 FF
		if p[10] == 0x00 && p[11] == 0x11 && len(p) >= 14 && p[12] == 0x02 && p[13] == 0xFF {
			return off, true
		}
		// version 1: 11 01
		if p[10] == 0x11 && p[11] == 0x01 {
			return off, true
		}
	}
	return 0, false
}

// DecodePICT renders PICT picture data (with or without the 512-byte file
// header) to an image. When drawing meets an opcode it does not support, it
// returns the picture drawn so far with partial=true.
func DecodePICT(b []byte) (img image.Image, version int, partial bool, note string, err error) {
	off, ok := pictStart(b)
	if !ok {
		return nil, 0, false, "", errors.New("not a PICT picture")
	}
	p := &pictReader{b: b[off:]}
	p.pos = 2
	frame, err := p.rect()
	if err != nil {
		return nil, 0, false, "", err
	}
	c, err := newCanvas(frame)
	if err != nil {
		return nil, 0, false, "", err
	}
	first, _ := p.u8()
	second, _ := p.u8()
	v2 := first == 0x00 && second == 0x11
	if v2 {
		version = 2
		p.skip(2)
	} else {
		version = 1
	}
	pal := macSystemCLUT[:]
	_ = pal
	for {
		if v2 {
			p.align(true)
		}
		if p.left() <= 0 {
			return c.img, version, true, "picture ended without EndPic", nil
		}
		var op int
		if v2 {
			op, err = p.u16()
		} else {
			op, err = p.u8()
		}
		if err != nil {
			return c.img, version, true, "truncated picture", nil
		}
		done, derr := c.opcode(p, op, v2)
		if derr != nil {
			return c.img, version, true, derr.Error(), nil
		}
		if done {
			return c.img, version, false, "", nil
		}
		if c.unsupported != "" {
			return c.img, version, true, c.unsupported, nil
		}
	}
}

// IsPICT reports whether b looks like PICT picture data or a PICT file.
func IsPICT(b []byte) bool {
	_, ok := pictStart(b)
	return ok
}

// PNGDataURL encodes an image as a PNG data URL.
func PNGDataURL(img image.Image) (string, error) {
	return encodePNGDataURL(img)
}
