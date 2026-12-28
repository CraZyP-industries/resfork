// Package typecreator detects and repairs Classic Mac OS Finder Type and
// Creator codes from file signatures (magic bytes) and file extensions.
package typecreator

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Rule maps a signature or a set of extensions to Type/Creator codes.
type Rule struct {
	Name       string   `json:"name,omitempty"`
	Magic      string   `json:"magic,omitempty"`      // literal ASCII bytes
	MagicHex   string   `json:"magic_hex,omitempty"`  // hex bytes, alternative to magic
	Offset     int      `json:"offset,omitempty"`     // offset of the magic in the data fork
	Extensions []string `json:"extensions,omitempty"` // case-insensitive, with leading dot
	Type       string   `json:"type"`
	Creator    string   `json:"creator"`
	// Builtin marks rules that use custom matchers; not settable from JSON.
	match func(data []byte) bool `json:"-"`
}

// RuleSet is the JSON format accepted by --rules.
type RuleSet struct {
	Rules []Rule `json:"rules"`
}

// Match is the result of detection.
type Match struct {
	Type    string
	Creator string
	Rule    string
	By      string // "magic" or "extension"
}

func magicAt(off int, sig string) func([]byte) bool {
	return func(d []byte) bool {
		return off >= 0 && len(d) >= off+len(sig) && string(d[off:off+len(sig)]) == sig
	}
}

func isDC42(d []byte) bool {
	if len(d) < 84 || d[0x52] != 0x01 || d[0x53] != 0x00 {
		return false
	}
	if d[0] > 63 {
		return false
	}
	dataSize := binary.BigEndian.Uint32(d[0x40:0x44])
	tagSize := binary.BigEndian.Uint32(d[0x44:0x48])
	return uint64(dataSize)+uint64(tagSize)+84 == uint64(len(d)) || uint64(dataSize)+84 <= uint64(len(d))
}

func isUDIF(d []byte) bool {
	// UDIF images end with a 512-byte 'koly' trailer.
	if len(d) >= 512 && string(d[len(d)-512:len(d)-508]) == "koly" {
		return true
	}
	// NDIF read-only images: 'bcem' block at end is not reliable; check start.
	return len(d) >= 4 && (string(d[:4]) == "koly")
}

func hfsSig(sig string) func([]byte) bool {
	return func(d []byte) bool {
		// Master Directory Block / Volume Header at offset 1024. If the image
		// has a 512-byte partition map or driver header, also try 1536.
		for _, off := range []int{1024, 1536} {
			if len(d) >= off+2 && string(d[off:off+2]) == sig {
				return true
			}
		}
		return false
	}
}

func isMacBinary(d []byte) bool {
	if len(d) < 128 || d[0] != 0 || d[1] < 1 || d[1] > 63 || d[74] != 0 || d[82] != 0 {
		return false
	}
	crc := binary.BigEndian.Uint16(d[124:126])
	if crc != 0 {
		return crc == crc16(d[:124])
	}
	return d[122] == 0 && d[123] == 0
}

func crc16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func isBinHex(d []byte) bool {
	head := d
	if len(head) > 1024 {
		head = head[:1024]
	}
	return bytes.Contains(head, []byte("(This file must be converted with BinHex"))
}

func isStuffItClassic(d []byte) bool {
	if len(d) < 14 {
		return false
	}
	if string(d[10:14]) != "rLau" {
		return false
	}
	switch string(d[:4]) {
	case "SIT!", "ST46", "ST50", "ST60", "ST65", "STin", "STi2", "STi3", "STi4":
		return true
	}
	return false
}

// Builtin returns the built-in rules. Magic rules are listed before
// extension rules; within each group, earlier rules win.
func Builtin() (magic []Rule, ext []Rule) {
	magic = []Rule{
		{Name: "StuffIt 5", Type: "SITD", Creator: "SIT!", match: magicAt(0, "StuffIt (c)1997-")},
		{Name: "StuffIt", Type: "SIT!", Creator: "SIT!", match: isStuffItClassic},
		{Name: "BinHex 4.0", Type: "TEXT", Creator: "BNHQ", match: isBinHex},
		{Name: "AppleSingle", Type: "TEXT", Creator: "pdos", MagicHex: "00051600"},
		{Name: "AppleDouble", Type: "TEXT", Creator: "pdos", MagicHex: "00051607"},
		{Name: "MacBinary", Type: "BINA", Creator: "mBIN", match: isMacBinary},
		{Name: "Disk Copy 4.2", Type: "dImg", Creator: "dCpy", match: isDC42},
		{Name: "UDIF disk image", Type: "rohd", Creator: "ddsk", match: isUDIF},
		{Name: "HFS volume", Type: "dImg", Creator: "ddsk", match: hfsSig("BD")},
		{Name: "HFS+ volume", Type: "dImg", Creator: "ddsk", match: hfsSig("H+")},
		{Name: "HFSX volume", Type: "dImg", Creator: "ddsk", match: hfsSig("HX")},
		{Name: "PDF", Type: "PDF ", Creator: "CARO", match: magicAt(0, "%PDF-")},
		{Name: "PNG", Type: "PNGf", Creator: "ogle", MagicHex: "89504e470d0a1a0a"},
		{Name: "GIF", Type: "GIFf", Creator: "ogle", match: func(d []byte) bool {
			return len(d) >= 6 && (string(d[:6]) == "GIF87a" || string(d[:6]) == "GIF89a")
		}},
		{Name: "JPEG", Type: "JPEG", Creator: "ogle", MagicHex: "ffd8ff"},
		{Name: "TIFF", Type: "TIFF", Creator: "ogle", match: func(d []byte) bool {
			return len(d) >= 4 && (string(d[:4]) == "II*\x00" || string(d[:4]) == "MM\x00*")
		}},
		{Name: "AIFF", Type: "AIFF", Creator: "TVOD", match: func(d []byte) bool {
			return len(d) >= 12 && string(d[:4]) == "FORM" && (string(d[8:12]) == "AIFF" || string(d[8:12]) == "AIFC")
		}},
		{Name: "QuickTime", Type: "MooV", Creator: "TVOD", match: func(d []byte) bool {
			if len(d) < 8 {
				return false
			}
			switch string(d[4:8]) {
			case "moov", "mdat", "wide", "free", "skip", "pnot":
				return true
			}
			return false
		}},
		{Name: "RTF", Type: "RTF ", Creator: "MSWD", match: magicAt(0, "{\\rtf")},
		{Name: "HyperCard stack", Type: "STAK", Creator: "WILD", match: magicAt(0, "STAK")},
		{Name: "PostScript", Type: "TEXT", Creator: "vgrd", match: magicAt(0, "%!")},
		{Name: "OpenType font", Type: "sfnt", Creator: "DMOV", match: magicAt(0, "OTTO")},
	}
	ext = []Rule{
		{Name: "StuffIt archive", Extensions: []string{".sit"}, Type: "SIT!", Creator: "SIT!"},
		{Name: "StuffIt X archive", Extensions: []string{".sitx"}, Type: "SITX", Creator: "SIT!"},
		{Name: "Self-extracting archive", Extensions: []string{".sea"}, Type: "APPL", Creator: "aust"},
		{Name: "Compact Pro archive", Extensions: []string{".cpt"}, Type: "PACT", Creator: "CPCT"},
		{Name: "BinHex", Extensions: []string{".hqx"}, Type: "TEXT", Creator: "BNHQ"},
		{Name: "MacBinary", Extensions: []string{".bin"}, Type: "BINA", Creator: "hDmp"},
		{Name: "Disk Copy 4.2 image", Extensions: []string{".image", ".dc42"}, Type: "dImg", Creator: "dCpy"},
		{Name: "Disk image", Extensions: []string{".img"}, Type: "dImg", Creator: "ddsk"},
		{Name: "NDIF self-mounting image", Extensions: []string{".smi"}, Type: "rohd", Creator: "ddsk"},
		{Name: "UDIF disk image", Extensions: []string{".dmg"}, Type: "rohd", Creator: "ddsk"},
		{Name: "HFS volume image", Extensions: []string{".dsk", ".hfv"}, Type: "dImg", Creator: "ddsk"},
		{Name: "Toast image", Extensions: []string{".toast"}, Type: "CDr3", Creator: "CDr3"},
		{Name: "ISO image", Extensions: []string{".iso"}, Type: "ROHD", Creator: "CDr3"},
		{Name: "Plain text", Extensions: []string{".txt", ".text", ".doc"}, Type: "TEXT", Creator: "ttxt"},
		{Name: "RTF", Extensions: []string{".rtf"}, Type: "RTF ", Creator: "MSWD"},
		{Name: "PICT", Extensions: []string{".pct", ".pict"}, Type: "PICT", Creator: "ttxt"},
		{Name: "GIF", Extensions: []string{".gif"}, Type: "GIFf", Creator: "ogle"},
		{Name: "JPEG", Extensions: []string{".jpg", ".jpeg"}, Type: "JPEG", Creator: "ogle"},
		{Name: "PNG", Extensions: []string{".png"}, Type: "PNGf", Creator: "ogle"},
		{Name: "TIFF", Extensions: []string{".tif", ".tiff"}, Type: "TIFF", Creator: "ogle"},
		{Name: "AIFF", Extensions: []string{".aif", ".aiff"}, Type: "AIFF", Creator: "TVOD"},
		{Name: "QuickTime", Extensions: []string{".mov", ".qt"}, Type: "MooV", Creator: "TVOD"},
		{Name: "PDF", Extensions: []string{".pdf"}, Type: "PDF ", Creator: "CARO"},
		{Name: "HyperCard stack", Extensions: []string{".stack"}, Type: "STAK", Creator: "WILD"},
		{Name: "PostScript", Extensions: []string{".ps", ".eps"}, Type: "TEXT", Creator: "vgrd"},
		{Name: "PostScript font", Extensions: []string{".pfb", ".pfa", ".lwfn"}, Type: "LWFN", Creator: "TYP1"},
		{Name: "TrueType font", Extensions: []string{".ttf"}, Type: "tfil", Creator: "DMOV"},
		{Name: "Font suitcase", Extensions: []string{".suit", ".dfont"}, Type: "FFIL", Creator: "DMOV"},
		{Name: "ResEdit resource file", Extensions: []string{".rsrc"}, Type: "rsrc", Creator: "RSED"},
	}
	return magic, ext
}

// Detector matches files against custom rules first, then built-in rules.
type Detector struct {
	customMagic []Rule
	customExt   []Rule
	magic       []Rule
	ext         []Rule
}

// New returns a detector with only the built-in rules.
func New() *Detector {
	m, e := Builtin()
	return &Detector{magic: m, ext: e}
}

// LoadRules reads custom rules from a JSON file. The file may be
// {"rules": [...]} or a bare array of rules.
func LoadRules(path string) ([]Rule, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rs RuleSet
	trim := bytes.TrimSpace(b)
	if len(trim) > 0 && trim[0] == '[' {
		if err := json.Unmarshal(trim, &rs.Rules); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	} else if err := json.Unmarshal(trim, &rs); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, r := range rs.Rules {
		if len(r.Type) != 4 || len(r.Creator) != 4 {
			return nil, fmt.Errorf("%s: rule %d: type and creator must be exactly 4 characters", path, i)
		}
		if r.Magic == "" && r.MagicHex == "" && len(r.Extensions) == 0 {
			return nil, fmt.Errorf("%s: rule %d: needs magic, magic_hex, or extensions", path, i)
		}
		if r.Offset < 0 {
			return nil, fmt.Errorf("%s: rule %d: negative offset", path, i)
		}
		if r.MagicHex != "" {
			if _, err := hex.DecodeString(strings.ReplaceAll(r.MagicHex, " ", "")); err != nil {
				return nil, fmt.Errorf("%s: rule %d: bad magic_hex: %w", path, i, err)
			}
		}
	}
	return rs.Rules, nil
}

// AddCustom prepends user rules.
func (d *Detector) AddCustom(rules []Rule) {
	for _, r := range rules {
		if r.Magic != "" || r.MagicHex != "" {
			d.customMagic = append(d.customMagic, r)
		} else {
			d.customExt = append(d.customExt, r)
		}
	}
}

func ruleMagic(r Rule) []byte {
	if r.MagicHex != "" {
		b, _ := hex.DecodeString(strings.ReplaceAll(r.MagicHex, " ", ""))
		return b
	}
	return []byte(r.Magic)
}

func matchRule(r Rule, data []byte) bool {
	if r.match != nil {
		return r.match(data)
	}
	sig := ruleMagic(r)
	if len(sig) == 0 {
		return false
	}
	return r.Offset+len(sig) <= len(data) && bytes.Equal(data[r.Offset:r.Offset+len(sig)], sig)
}

func ruleName(r Rule) string {
	if r.Name != "" {
		return r.Name
	}
	return "custom"
}

// Detect returns the best match for a file name and its data fork content.
// data may be nil if the content is unavailable; then only extensions match.
func (d *Detector) Detect(name string, data []byte) (Match, bool) {
	if len(data) > 0 {
		for _, group := range [][]Rule{d.customMagic, d.magic} {
			for _, r := range group {
				if matchRule(r, data) {
					return Match{Type: r.Type, Creator: r.Creator, Rule: ruleName(r), By: "magic"}, true
				}
			}
		}
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext == "" {
		return Match{}, false
	}
	for _, group := range [][]Rule{d.customExt, d.ext} {
		for _, r := range group {
			for _, e := range r.Extensions {
				if strings.ToLower(e) == ext {
					return Match{Type: r.Type, Creator: r.Creator, Rule: ruleName(r), By: "extension"}, true
				}
			}
		}
	}
	return Match{}, false
}
