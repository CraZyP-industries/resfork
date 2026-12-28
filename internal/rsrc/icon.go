package rsrc

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
)

// macSystemCLUT is the standard Classic Mac OS 8-bit System Palette (clut ID 8).
var macSystemCLUT = buildMacSystemCLUT()

func buildMacSystemCLUT() [256]color.NRGBA {
	var pal [256]color.NRGBA
	cube := [6]uint8{0xFF, 0xCC, 0x99, 0x66, 0x33, 0x00}
	// Indices 0..214: 6x6x6 color cube (excluding 0,0,0 which sits at index 255).
	idx := 0
	for r := 0; r < 6; r++ {
		for g := 0; g < 6; g++ {
			for b := 0; b < 6; b++ {
				if idx == 215 {
					break
				}
				pal[idx] = color.NRGBA{R: cube[r], G: cube[g], B: cube[b], A: 0xFF}
				idx++
			}
		}
	}
	ramp := [10]uint8{0xEE, 0xDD, 0xBB, 0xAA, 0x88, 0x77, 0x55, 0x44, 0x22, 0x11}
	for i, v := range ramp {
		pal[215+i] = color.NRGBA{R: v, G: 0, B: 0, A: 0xFF}
	}
	for i, v := range ramp {
		pal[225+i] = color.NRGBA{R: 0, G: v, B: 0, A: 0xFF}
	}
	for i, v := range ramp {
		pal[235+i] = color.NRGBA{R: 0, G: 0, B: v, A: 0xFF}
	}
	for i, v := range ramp {
		pal[245+i] = color.NRGBA{R: v, G: v, B: v, A: 0xFF}
	}
	pal[255] = color.NRGBA{R: 0, G: 0, B: 0, A: 0xFF}
	return pal
}

func encodePNGDataURL(img image.Image) (string, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func bitAt(bitmap []byte, rowBytes, x, y int) bool {
	b := bitmap[y*rowBytes+(x>>3)]
	return (b & (0x80 >> uint(x&7))) != 0
}

func render1BitIcon(data []byte, width, height int) (string, error) {
	rowBytes := width / 8
	planeLen := rowBytes * height
	if len(data) < planeLen {
		return "", errors.New("rsrc: 1-bit icon data truncated")
	}
	iconBits := data[:planeLen]
	var maskBits []byte
	if len(data) >= planeLen*2 {
		maskBits = data[planeLen : planeLen*2]
	}

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			on := bitAt(iconBits, rowBytes, x, y)
			masked := true
			if maskBits != nil {
				masked = bitAt(maskBits, rowBytes, x, y)
			}
			switch {
			case on:
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0xFF})
			case masked:
				img.SetNRGBA(x, y, color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF})
			default:
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
			}
		}
	}
	return encodePNGDataURL(img)
}

// RenderICNHash renders a 32x32 1-bit 'ICN#' resource (icon + mask) to a PNG data URL.
func RenderICNHash(data []byte) (string, error) {
	return render1BitIcon(data, 32, 32)
}

// RenderICSHash renders a 16x16 1-bit 'ics#' resource (icon + mask) to a PNG data URL.
func RenderICSHash(data []byte) (string, error) {
	return render1BitIcon(data, 16, 16)
}

// RenderICL8 renders a 32x32 8-bit 'icl8' color icon using the Classic Mac OS
// System CLUT, optionally paired with the 128-byte 1-bit mask from an 'ICN#'
// resource of the same ID.
func RenderICL8(data []byte, mask []byte) (string, error) {
	if len(data) < 1024 {
		return "", errors.New("rsrc: icl8 data truncated (need 1024 bytes)")
	}
	hasMask := len(mask) >= 128
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			c := macSystemCLUT[data[y*32+x]]
			if hasMask && !bitAt(mask, 4, x, y) {
				c.A = 0
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return encodePNGDataURL(img)
}
