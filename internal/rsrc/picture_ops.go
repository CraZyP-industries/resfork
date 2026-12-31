package rsrc

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
)

func (c *pictCanvas) opcode(p *pictReader, op int, v2 bool) (bool, error) {
	switch {
	case op == 0x00FF:
		return true, nil
	case op == 0x0000 || op == 0x001C || op == 0x001E:
		return false, nil
	case op == 0x0011:
		if v2 {
			return false, p.skip(2)
		}
		return false, p.skip(1)
	case op == 0x0C00:
		return false, p.skip(24)
	case op == 0x0001: // clip region
		n, err := p.u16()
		if err != nil {
			return false, err
		}
		return false, p.skip(n - 2)
	case op == 0x0002 || op == 0x0009 || op == 0x000A:
		return false, p.skip(8)
	case op == 0x0003 || op == 0x0005 || op == 0x0008 || op == 0x000D || op == 0x0015 || op == 0x0016:
		return false, p.skip(2)
	case op == 0x0004:
		return false, p.skip(1)
	case op == 0x0006 || op == 0x0007 || op == 0x000B || op == 0x000C:
		if op == 0x0007 || op == 0x000B {
			h, err1 := p.i16()
			w, err2 := p.i16()
			if err1 != nil || err2 != nil {
				return false, err1
			}
			if op == 0x0007 {
				c.pnSize = image.Pt(max(w, 1), max(h, 1))
			}
			return false, nil
		}
		return false, p.skip(4)
	case op == 0x000E || op == 0x000F:
		v, err := p.u16()
		if err != nil {
			return false, err
		}
		v2b, err := p.u16()
		if err != nil {
			return false, err
		}
		col, ok := qdColors[uint32(v)<<16|uint32(v2b)]
		if !ok {
			col = color.NRGBA{A: 255}
		}
		if op == 0x000E {
			c.fg = col
		} else {
			c.bg = col
		}
		return false, nil
	case op == 0x0010:
		return false, p.skip(8)
	case op == 0x0012 || op == 0x0013 || op == 0x0014:
		return false, c.skipPixPat(p)
	case op == 0x001A || op == 0x001B || op == 0x001D || op == 0x001F:
		if p.pos+6 > len(p.b) {
			return false, fmt.Errorf("truncated PICT color")
		}
		col := color.NRGBA{R: p.b[p.pos], G: p.b[p.pos+2], B: p.b[p.pos+4], A: 255}
		p.pos += 6
		if op == 0x001A {
			c.fg = col
		} else if op == 0x001B {
			c.bg = col
		}
		return false, nil
	case op >= 0x0020 && op <= 0x0023:
		return false, c.lineOp(p, op)
	case op >= 0x0028 && op <= 0x002B:
		return false, c.skipText(p, op)
	case op >= 0x0030 && op <= 0x0034, op >= 0x0040 && op <= 0x0044, op >= 0x0050 && op <= 0x0054:
		r, err := p.rect()
		if err != nil {
			return false, err
		}
		c.last = r
		c.drawShape(op, r)
		return false, nil
	case op >= 0x0038 && op <= 0x003C, op >= 0x0048 && op <= 0x004C, op >= 0x0058 && op <= 0x005C:
		c.drawShape(op-8, c.last)
		return false, nil
	case op >= 0x0060 && op <= 0x0064:
		r, err := p.rect()
		if err != nil {
			return false, err
		}
		c.last = r
		if err := p.skip(4); err != nil {
			return false, err
		}
		// Arcs are previewed as their bounding oval.
		c.drawShape(0x0050+(op-0x0060), r)
		return false, nil
	case op >= 0x0068 && op <= 0x006C:
		return false, p.skip(4)
	case op >= 0x0070 && op <= 0x0074:
		return false, c.polyOp(p, op)
	case op >= 0x0078 && op <= 0x007C:
		return false, nil
	case op >= 0x0080 && op <= 0x0087:
		n, err := p.u16()
		if err != nil {
			return false, err
		}
		return false, p.skip(n - 2)
	case op >= 0x0088 && op <= 0x008C:
		return false, nil
	case op == 0x0090 || op == 0x0091 || op == 0x0098 || op == 0x0099 || op == 0x009A || op == 0x009B:
		return false, c.bitsOp(p, op, v2)
	case op == 0x00A0:
		return false, p.skip(2)
	case op == 0x00A1:
		if err := p.skip(2); err != nil {
			return false, err
		}
		n, err := p.u16()
		if err != nil {
			return false, err
		}
		if err := p.skip(n); err != nil {
			return false, err
		}
		p.align(v2)
		return false, nil
	}

	// Reserved opcodes with known lengths can be skipped.
	if n, ok := reservedSkip(p, op); ok {
		return false, p.skip(n)
	}
	c.unsupported = fmt.Sprintf("preview stopped at unsupported PICT opcode 0x%04x", op)
	return false, nil
}

func (c *pictCanvas) skipPixPat(p *pictReader) error {
	t, err := p.u16()
	if err != nil {
		return err
	}
	if err := p.skip(8); err != nil {
		return err
	}
	if t == 2 {
		return p.skip(6)
	}
	h, err := p.bitmapHeader()
	if err != nil {
		return err
	}
	if _, err := p.colorTable(); err != nil {
		return err
	}
	_, err = p.readPixelData(h, true, false)
	return err
}

func (c *pictCanvas) lineOp(p *pictReader, op int) error {
	var x0, y0, x1, y1 int
	var err error
	switch op {
	case 0x0020:
		y0, err = p.i16()
		x0, _ = p.i16()
		y1, _ = p.i16()
		x1, _ = p.i16()
	case 0x0021:
		x0, y0 = c.pen.X, c.pen.Y
		y1, err = p.i16()
		x1, _ = p.i16()
	case 0x0022:
		y0, err = p.i16()
		x0, _ = p.i16()
		dh, _ := p.u8()
		dv, _ := p.u8()
		x1, y1 = x0+int(int8(dh)), y0+int(int8(dv))
	case 0x0023:
		x0, y0 = c.pen.X, c.pen.Y
		dh, err := p.u8()
		dv, _ := p.u8()
		_ = err
		x1, y1 = x0+int(int8(dh)), y0+int(int8(dv))
	}
	if err != nil {
		return err
	}
	c.line(x0, y0, x1, y1, c.fg)
	c.pen = image.Pt(x1, y1)
	return nil
}

func (c *pictCanvas) skipText(p *pictReader, op int) error {
	switch op {
	case 0x0028:
		if err := p.skip(4); err != nil {
			return err
		}
	case 0x002B:
		if err := p.skip(2); err != nil {
			return err
		}
	default:
		if err := p.skip(1); err != nil {
			return err
		}
	}
	n, err := p.u8()
	if err != nil {
		return err
	}
	return p.skip(n)
}

func (c *pictCanvas) drawShape(op int, r image.Rectangle) {
	kind := op & 0x07
	oval := op >= 0x0050
	switch kind {
	case 0: // frame
		if oval {
			c.oval(r, false, c.fg)
		} else {
			c.frameRect(r, c.fg)
		}
	case 1, 4: // paint, fill
		if oval {
			c.oval(r, true, c.fg)
		} else {
			c.fillRect(r, c.fg)
		}
	case 2: // erase
		if oval {
			c.oval(r, true, c.bg)
		} else {
			c.fillRect(r, c.bg)
		}
	case 3: // invert
		if !oval {
			c.invertRect(r)
		}
	}
}

func (c *pictCanvas) polyOp(p *pictReader, op int) error {
	n, err := p.u16()
	if err != nil {
		return err
	}
	if n < 10 || p.pos+n-2 > len(p.b) {
		return fmt.Errorf("bad PICT polygon size %d", n)
	}
	data := p.b[p.pos : p.pos+n-2]
	p.pos += n - 2
	var pts []image.Point
	for i := 8; i+4 <= len(data); i += 4 {
		y := int(int16(binary.BigEndian.Uint16(data[i:])))
		x := int(int16(binary.BigEndian.Uint16(data[i+2:])))
		pts = append(pts, image.Pt(x, y))
	}
	if len(pts) < 2 {
		return nil
	}
	if op == 0x0070 {
		for i := 0; i+1 < len(pts); i++ {
			c.line(pts[i].X, pts[i].Y, pts[i+1].X, pts[i+1].Y, c.fg)
		}
		return nil
	}
	if op == 0x0071 || op == 0x0074 {
		minX, minY, maxX, maxY := pts[0].X, pts[0].Y, pts[0].X, pts[0].Y
		for _, pt := range pts {
			minX, maxX = min(minX, pt.X), max(maxX, pt.X)
			minY, maxY = min(minY, pt.Y), max(maxY, pt.Y)
		}
		box := image.Rect(minX, minY, maxX, maxY).Intersect(c.img.Rect.Add(c.origin))
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				if pointInPoly(pts, x, y) {
					c.set(x, y, c.fg)
				}
			}
		}
	}
	return nil
}

func pointInPoly(pts []image.Point, x, y int) bool {
	in := false
	px, py := float64(x)+0.5, float64(y)+0.5
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		xi, yi := float64(pts[i].X), float64(pts[i].Y)
		xj, yj := float64(pts[j].X), float64(pts[j].Y)
		if (yi > py) != (yj > py) && px < (xj-xi)*(py-yi)/(yj-yi)+xi {
			in = !in
		}
	}
	return in
}

func (c *pictCanvas) bitsOp(p *pictReader, op int, v2 bool) error {
	h, err := p.bitmapHeader()
	if err != nil {
		return err
	}
	var pal []color.NRGBA
	if h.pixmap && h.pixelSize <= 8 {
		pal, err = p.colorTable()
		if err != nil {
			return err
		}
	} else if h.pixmap && !v2 {
		return fmt.Errorf("unexpected pixmap in version 1 PICT")
	}
	if pal == nil {
		pal = macSystemCLUT[:]
	}
	src, err := p.rect()
	if err != nil {
		return err
	}
	dst, err := p.rect()
	if err != nil {
		return err
	}
	if _, err := p.u16(); err != nil { // mode
		return err
	}
	if op == 0x0091 || op == 0x0099 || op == 0x009B {
		n, err := p.u16()
		if err != nil {
			return err
		}
		if err := p.skip(n - 2); err != nil {
			return err
		}
	}
	rows, err := p.readPixelData(h, op == 0x0098 || op == 0x0099, !h.pixmap)
	if err != nil {
		return err
	}
	p.align(v2)
	if h.pixmap && h.pixelSize != 1 && h.pixelSize != 2 && h.pixelSize != 4 && h.pixelSize != 8 && h.pixelSize != 16 && h.pixelSize != 32 {
		c.unsupported = fmt.Sprintf("preview stopped at a %d-bit PICT pixmap", h.pixelSize)
		return nil
	}
	c.blit(h, rows, pal, src, dst)
	return nil
}

// reservedSkip returns the data length of reserved opcodes whose size is fixed
// by the PICT specification.
func reservedSkip(p *pictReader, op int) (int, bool) {
	switch {
	case op == 0x0017 || op == 0x0018 || op == 0x0019:
		return 0, true
	case op >= 0x0035 && op <= 0x0037, op >= 0x0045 && op <= 0x0047, op >= 0x0055 && op <= 0x0057:
		return 8, true
	case op >= 0x003D && op <= 0x003F, op >= 0x004D && op <= 0x004F, op >= 0x005D && op <= 0x005F:
		return 0, true
	case op >= 0x0065 && op <= 0x0067:
		return 12, true
	case op >= 0x006D && op <= 0x006F:
		return 4, true
	case op >= 0x007D && op <= 0x007F, op >= 0x008D && op <= 0x008F:
		return 0, true
	case op >= 0x00B0 && op <= 0x00CF:
		return 0, true
	case op >= 0x0100 && op <= 0x7FFF:
		return 2 * (op >> 8), true
	case op >= 0x8000 && op <= 0x80FF:
		return 0, true
	}
	lenPrefixed2 := (op >= 0x0024 && op <= 0x0027) || (op >= 0x002C && op <= 0x002F) ||
		(op >= 0x0092 && op <= 0x0097) || (op >= 0x009C && op <= 0x009F) || (op >= 0x00A2 && op <= 0x00AF)
	if lenPrefixed2 || op >= 0x8100 || (op >= 0x00D0 && op <= 0x00FE) {
		if op >= 0x8100 || (op >= 0x00D0 && op <= 0x00FE) {
			if p.pos+4 > len(p.b) {
				return 0, false
			}
			n := int(binary.BigEndian.Uint32(p.b[p.pos:]))
			return 4 + n, n >= 0
		}
		if p.pos+2 > len(p.b) {
			return 0, false
		}
		n := int(binary.BigEndian.Uint16(p.b[p.pos:]))
		return 2 + n, true
	}
	if op >= 0x0075 && op <= 0x0077 || op >= 0x0085 && op <= 0x0087 {
		if p.pos+2 > len(p.b) {
			return 0, false
		}
		n := int(binary.BigEndian.Uint16(p.b[p.pos:]))
		return n, n >= 2
	}
	return 0, false
}

// DecodeMacPaint renders a MacPaint document (576x720, 1-bit) .
func DecodeMacPaint(b []byte) (image.Image, error) {
	if len(b) < 512 {
		return nil, fmt.Errorf("MacPaint file is too short (%d bytes)", len(b))
	}
	p := &pictReader{b: b, pos: 512}
	img := image.NewNRGBA(image.Rect(0, 0, 576, 720))
	for y := 0; y < 720; y++ {
		row := make([]byte, 0, 72)
		for len(row) < 72 {
			n, err := p.u8()
			if err != nil {
				return nil, fmt.Errorf("MacPaint data ended on row %d", y)
			}
			sn := int(int8(byte(n)))
			if sn >= 0 {
				cnt := sn + 1
				if p.pos+cnt > len(p.b) {
					return nil, fmt.Errorf("MacPaint data ended on row %d", y)
				}
				row = append(row, p.b[p.pos:p.pos+cnt]...)
				p.pos += cnt
			} else if sn != -128 {
				cnt := 1 - sn
				v, err := p.u8()
				if err != nil {
					return nil, err
				}
				for k := 0; k < cnt; k++ {
					row = append(row, byte(v))
				}
			}
			if len(row) > 72+128 {
				return nil, fmt.Errorf("MacPaint row %d is corrupt", y)
			}
		}
		for x := 0; x < 576; x++ {
			col := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			if x>>3 < len(row) && row[x>>3]&(0x80>>uint(x&7)) != 0 {
				col = color.NRGBA{A: 255}
			}
			img.SetNRGBA(x, y, col)
		}
	}
	return img, nil
}
