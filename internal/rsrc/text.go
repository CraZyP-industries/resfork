package rsrc

import (
	"strings"

	"github.com/CraZyP-industries/resfork/internal/hfs"
)

// MaxTextPreviewBytes caps the raw MacRoman byte length decoded for a 'TEXT'
// resource preview so large text resources remain fast in JSON and the Web UI.
const MaxTextPreviewBytes = 8 * 1024

// TextInfo represents a decoded Classic Mac 'TEXT' resource preview.
type TextInfo struct {
	ID        int16  `json:"id"`
	Name      string `json:"name,omitempty"`
	Text      string `json:"text"`
	Length    int    `json:"length"`
	Truncated bool   `json:"truncated"`
	HasStyl   bool   `json:"has_styl"`
}

// DecodeTEXT decodes a Classic Mac 'TEXT' resource from MacRoman to UTF-8,
// normalizes CR/CRLF line endings to LF, and truncates safely at
// MaxTextPreviewBytes.
func DecodeTEXT(id int16, name string, data []byte, hasStyl bool) TextInfo {
	truncated := false
	raw := data
	if len(raw) > MaxTextPreviewBytes {
		raw = raw[:MaxTextPreviewBytes]
		truncated = true
	}
	s := hfs.DecodeMacRoman(raw)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return TextInfo{
		ID:        id,
		Name:      name,
		Text:      s,
		Length:    len(data),
		Truncated: truncated,
		HasStyl:   hasStyl,
	}
}
