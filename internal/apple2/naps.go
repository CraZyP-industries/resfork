package apple2

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// FormatNAPS appends a CiderPress / NuFX Attribute Preservation Tag
// ("#TTAAAA", 2-digit hex file type + 4-digit hex aux type) to name.
func FormatNAPS(name string, fileType uint16, auxType uint32) string {
	return fmt.Sprintf("%s#%02x%04x", name, fileType&0xFF, auxType&0xFFFF)
}

// ParseNAPS parses a NAPS-tagged filename such as "PRODOS#ff0000" or
// "PIC#c10000". It returns the base name (without the tag), file type,
// aux type, and ok=true when a valid 6-hex-digit #TTAAAA tag is present.
func ParseNAPS(name string) (base string, fileType uint16, auxType uint32, ok bool) {
	dir, fn := filepath.Split(name)
	idx := strings.LastIndexByte(fn, '#')
	if idx <= 0 || idx+7 != len(fn) {
		return name, 0, 0, false
	}
	tag := fn[idx+1:]
	ft, err1 := strconv.ParseUint(tag[0:2], 16, 16)
	aux, err2 := strconv.ParseUint(tag[2:6], 16, 32)
	if err1 != nil || err2 != nil {
		return name, 0, 0, false
	}
	return dir + fn[:idx], uint16(ft), uint32(aux), true
}
