package apple2

import (
	"strings"
	"unicode/utf8"
)

// PreviewText converts Apple II text (high-bit ASCII, CR line endings) into
// readable UTF-8 for preview without modifying the underlying bytes.
// If maxBytes > 0 and len(data) > maxBytes, only the first maxBytes are decoded.
func PreviewText(data []byte, maxBytes int) (text string, truncated bool) {
	if maxBytes > 0 && len(data) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}
	var b strings.Builder
	b.Grow(len(data))
	for i := 0; i < len(data); i++ {
		c := data[i] & 0x7F
		switch c {
		case 0x00:
			continue
		case '\r':
			b.WriteByte('\n')
			if i+1 < len(data) && (data[i+1]&0x7F) == '\n' {
				i++
			}
		case '\n', '\t':
			b.WriteByte(c)
		default:
			if c >= 0x20 && c < 0x7F {
				b.WriteByte(c)
			} else {
				// Replace non-printable control characters with a visible placeholder.
				b.WriteRune(utf8.RuneError)
			}
		}
	}
	return b.String(), truncated
}

// LooksLikeAppleIIText reports whether data appears to be Apple II text
// (standard or high-bit ASCII with CR or LF line endings).
func LooksLikeAppleIIText(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	printable := 0
	for _, raw := range sample {
		c := raw & 0x7F
		if c == 0x00 {
			continue
		}
		if (c >= 0x20 && c < 0x7F) || c == '\r' || c == '\n' || c == '\t' {
			printable++
		}
	}
	return printable*100 >= len(sample)*85
}
