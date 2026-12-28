package fork

import (
	"fmt"
	"strconv"
	"strings"
)

// Classic Mac OS Finder flag bits (big-endian uint16 at FinderInfo.Raw[8:10]).
const (
	FlagIsOnDesk      uint16 = 0x0001
	FlagColorMask     uint16 = 0x000E // 3-bit Classic Mac label color ((flags & 0x000E) >> 1)
	FlagIsShared      uint16 = 0x0040
	FlagHasNoINITs    uint16 = 0x0080
	FlagHasBeenInited uint16 = 0x0100
	FlagHasCustomIcon uint16 = 0x0400
	FlagIsStationery  uint16 = 0x0800
	FlagNameLocked    uint16 = 0x1000
	FlagHasBundle     uint16 = 0x2000
	FlagIsInvisible   uint16 = 0x4000
	FlagIsAlias       uint16 = 0x8000
)

// Classic Mac OS Finder label names indexed by 3-bit label code (0..7).
var labelNames = [8]string{
	0: "None",
	1: "Gray",
	2: "Green",
	3: "Purple",
	4: "Blue",
	5: "Yellow",
	6: "Red",
	7: "Orange",
}

// DecodedFlags holds the human-readable Classic Mac Finder flags and label.
type DecodedFlags struct {
	Raw           uint16 `json:"-"`
	Label         int    `json:"label"`
	LabelName     string `json:"label_name"`
	HasBundle     bool   `json:"has_bundle"`
	HasCustomIcon bool   `json:"has_custom_icon"`
	Invisible     bool   `json:"invisible"`
	Stationery    bool   `json:"stationery"`
	Inited        bool   `json:"inited"`
}

// LabelCode extracts the 3-bit Classic Mac Finder label code (0..7).
func LabelCode(flags uint16) int {
	return int((flags & FlagColorMask) >> 1)
}

// LabelName returns the Classic Mac label color name for a code (0..7).
func LabelName(code int) string {
	if code < 0 || code >= len(labelNames) {
		return "None"
	}
	return labelNames[code]
}

// SetLabel returns flags with the 3-bit Finder label code set to label (0..7).
func SetLabel(flags uint16, label int) uint16 {
	return (flags &^ FlagColorMask) | (uint16(label&0x7) << 1)
}

// ParseLabel parses a Classic Mac label code ("0".."7") or name (e.g. "red",
// "hot", "orange", "essential", "none").
func ParseLabel(s string) (int, error) {
	v := strings.ToLower(strings.TrimSpace(s))
	if v == "" {
		return 0, fmt.Errorf("empty label")
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n >= 0 && n <= 7 {
			return n, nil
		}
		return 0, fmt.Errorf("label %d out of range (want 0..7)", n)
	}
	switch v {
	case "none", "clear":
		return 0, nil
	case "gray", "grey", "project2", "project 2":
		return 1, nil
	case "green", "project1", "project 1":
		return 2, nil
	case "purple", "personal":
		return 3, nil
	case "blue", "cool":
		return 4, nil
	case "yellow", "in progress", "inprogress", "in-progress":
		return 5, nil
	case "red", "hot":
		return 6, nil
	case "orange", "essential":
		return 7, nil
	default:
		return 0, fmt.Errorf("unknown label %q (want 0..7 or none, gray, green, purple, blue, yellow, red, orange)", s)
	}
}

// DecodeFlags decodes Classic Mac Finder flags into booleans and label info.
func DecodeFlags(flags uint16) DecodedFlags {
	lbl := LabelCode(flags)
	return DecodedFlags{
		Raw:           flags,
		Label:         lbl,
		LabelName:     LabelName(lbl),
		HasBundle:     flags&FlagHasBundle != 0,
		HasCustomIcon: flags&FlagHasCustomIcon != 0,
		Invisible:     flags&FlagIsInvisible != 0,
		Stationery:    flags&FlagIsStationery != 0,
		Inited:        flags&FlagHasBeenInited != 0,
	}
}

// Label returns the 3-bit Classic Mac Finder label code (0..7).
func (f FinderInfo) Label() int { return LabelCode(f.Flags()) }

// SetLabel sets the 3-bit Classic Mac Finder label code (0..7).
func (f *FinderInfo) SetLabel(label int) { f.SetFlags(SetLabel(f.Flags(), label)) }

// HasFlag reports whether all bits in mask are set in the Finder flags word.
func (f FinderInfo) HasFlag(mask uint16) bool { return f.Flags()&mask == mask }

// SetFlag sets or clears the given bit(s) in the Finder flags word.
func (f *FinderInfo) SetFlag(mask uint16, on bool) {
	if on {
		f.SetFlags(f.Flags() | mask)
	} else {
		f.SetFlags(f.Flags() &^ mask)
	}
}

// DecodedFlags returns the decoded Finder flags and label color.
func (f FinderInfo) DecodedFlags() DecodedFlags { return DecodeFlags(f.Flags()) }
