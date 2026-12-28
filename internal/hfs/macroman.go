package hfs

// Package hfs reads and creates Classic Mac OS Standard (HFS) disk images
// and reads HFS+ / HFSX disk images in pure Go. It understands raw images,
// Disk Copy 4.2 containers, Apple Partition Map disks (including .toast CD
// images), and HFS+-wrapped-in-HFS embedded volumes.

import "strings"

// macRomanHigh maps bytes 0x80-0xFF of Mac OS Roman to Unicode.
var macRomanHigh = [128]rune{
	0x00C4, 0x00C5, 0x00C7, 0x00C9, 0x00D1, 0x00D6, 0x00DC, 0x00E1,
	0x00E0, 0x00E2, 0x00E4, 0x00E3, 0x00E5, 0x00E7, 0x00E9, 0x00E8,
	0x00EA, 0x00EB, 0x00ED, 0x00EC, 0x00EE, 0x00EF, 0x00F1, 0x00F3,
	0x00F2, 0x00F4, 0x00F6, 0x00F5, 0x00FA, 0x00F9, 0x00FB, 0x00FC,
	0x2020, 0x00B0, 0x00A2, 0x00A3, 0x00A7, 0x2022, 0x00B6, 0x00DF,
	0x00AE, 0x00A9, 0x2122, 0x00B4, 0x00A8, 0x2260, 0x00C6, 0x00D8,
	0x221E, 0x00B1, 0x2264, 0x2265, 0x00A5, 0x00B5, 0x2202, 0x2211,
	0x220F, 0x03C0, 0x222B, 0x00AA, 0x00BA, 0x03A9, 0x00E6, 0x00F8,
	0x00BF, 0x00A1, 0x00AC, 0x221A, 0x0192, 0x2248, 0x2206, 0x00AB,
	0x00BB, 0x2026, 0x00A0, 0x00C0, 0x00C3, 0x00D5, 0x0152, 0x0153,
	0x2013, 0x2014, 0x201C, 0x201D, 0x2018, 0x2019, 0x00F7, 0x25CA,
	0x00FF, 0x0178, 0x2044, 0x20AC, 0x2039, 0x203A, 0xFB01, 0xFB02,
	0x2021, 0x00B7, 0x201A, 0x201E, 0x2030, 0x00C2, 0x00CA, 0x00C1,
	0x00CB, 0x00C8, 0x00CD, 0x00CE, 0x00CF, 0x00CC, 0x00D3, 0x00D4,
	0xF8FF, 0x00D2, 0x00DA, 0x00DB, 0x00D9, 0x0131, 0x02C6, 0x02DC,
	0x00AF, 0x02D8, 0x02D9, 0x02DA, 0x00B8, 0x02DD, 0x02DB, 0x02C7,
}

var unicodeToMacRoman map[rune]byte

func init() {
	unicodeToMacRoman = make(map[rune]byte, 128)
	for i, r := range macRomanHigh {
		unicodeToMacRoman[r] = byte(0x80 + i)
	}
}

// DecodeMacRoman converts Mac OS Roman bytes to a UTF-8 string.
// Bytes below 0x80 are ASCII and pass through unchanged.
func DecodeMacRoman(b []byte) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) * 2)
	for _, c := range b {
		if c < 0x80 {
			sb.WriteByte(c)
		} else {
			sb.WriteRune(macRomanHigh[c-0x80])
		}
	}
	return sb.String()
}

// EncodeMacRoman converts a UTF-8 string to Mac OS Roman bytes.
// Runes outside Mac OS Roman are replaced with '_'.
func EncodeMacRoman(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r < 0x80 {
			out = append(out, byte(r))
		} else if b, ok := unicodeToMacRoman[r]; ok {
			out = append(out, b)
		} else {
			out = append(out, '_')
		}
	}
	return out
}

// hfsFoldTable maps Mac OS Roman bytes to Classic HFS case-insensitive sort
// order (matching Classic Mac OS RelString for ASCII and accented Latin).
var hfsFoldTable = func() [256]byte {
	var t [256]byte
	for i := 0; i < 256; i++ {
		t[i] = byte(i)
	}
	for c := byte('a'); c <= 'z'; c++ {
		t[c] = c - ('a' - 'A')
	}
	// Mac OS Roman lowercase accented -> uppercase accented
	pairs := [][2]byte{
		{0x8A, 0x80}, // ä -> Ä
		{0x8C, 0x81}, // å -> Å
		{0x8D, 0x82}, // ç -> Ç
		{0x8E, 0x83}, // é -> É
		{0x96, 0x84}, // ñ -> Ñ
		{0x9A, 0x85}, // ö -> Ö
		{0x9F, 0x86}, // ü -> Ü
		{0x88, 0xCB}, // à -> À
		{0x8B, 0xCC}, // ã -> Ã
		{0x9B, 0xCD}, // õ -> Õ
		{0xCF, 0xCE}, // œ -> Œ
		{0xBE, 0xAE}, // æ -> Æ
		{0xBF, 0xAF}, // ø -> Ø
		{0x87, 0xE7}, // á -> Á
		{0x89, 0xE5}, // â -> Â
		{0x8F, 0xE9}, // è -> È
		{0x90, 0xE6}, // ê -> Ê
		{0x91, 0xE8}, // ë -> Ë
		{0x92, 0xEA}, // í -> Í
		{0x93, 0xED}, // ì -> Ì
		{0x94, 0xEB}, // î -> Î
		{0x95, 0xEC}, // ï -> Ï
		{0x97, 0xEE}, // ó -> Ó
		{0x98, 0xF1}, // ò -> Ò
		{0x99, 0xEF}, // ô -> Ô
		{0x9C, 0xF2}, // ú -> Ú
		{0x9D, 0xF4}, // ù -> Ù
		{0x9E, 0xF3}, // û -> Û
		{0xD8, 0xD9}, // ÿ -> Ÿ
	}
	for _, p := range pairs {
		t[p[0]] = p[1]
	}
	return t
}()

// hfsCompareNames compares two Mac OS Roman names using Classic HFS
// case-insensitive ordering.
func hfsCompareNames(a, b []byte) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		ca, cb := hfsFoldTable[a[i]], hfsFoldTable[b[i]]
		if ca < cb {
			return -1
		}
		if ca > cb {
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}
