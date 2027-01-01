// Package archive unpacks Classic Mac OS archives (StuffIt .sit/.sitx/.sea,
// Compact Pro .cpt, DiskDoubler .dd, and PackIt .pit) with the external "unar"
// tool (The Unarchiver), unpacks Mac ZIP archives (.zip with __MACOSX
// AppleDouble entries) in pure Go, and imports
// the extracted files, including their AppleDouble resource forks and Finder
// info, into a ResFork storage backend (Netatalk/vfs_fruit xattrs or
// AppleDouble sidecars).
package archive

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/apple2"
)

// Archive format names returned by Detect.
const (
	FormatStuffIt     = "stuffit"     // classic StuffIt 1.x-4.x ("SIT!")
	FormatStuffIt5    = "stuffit5"    // StuffIt 5.x ("StuffIt (c)1997-...")
	FormatStuffItX    = "stuffitx"    // StuffIt X ("StuffIt!" / "StuffIt?")
	FormatCompact     = "compactpro"  // Compact Pro (.cpt)
	FormatSEA         = "sea"         // self-extracting archive recognized by extension only
	FormatDiskDoubler = "diskdoubler" // DiskDoubler archive ("DDAR"/"DDA2") or compressed file (0xABCD0054)
	FormatPackIt      = "packit"      // PackIt archive ("PMag", "PMa4", "PMa5", "PMa6")
	FormatZip         = "zip"         // ZIP archive, including Mac ZIPs with __MACOSX/._ AppleDouble entries
	FormatShrinkIt    = "shrinkit"    // Apple II ShrinkIt / NuFX (.shk, .sdk) archive
	FormatBinaryII    = "binary2"     // Apple II Binary II (.bny, .bqy, .bxy) archive
)

// HeadSize is how many leading bytes Detect needs.
const HeadSize = 8192

// archiveExts are the file extensions treated as Classic Mac archives.
var archiveExts = map[string]bool{".sit": true, ".sitx": true, ".sea": true, ".cpt": true, ".dd": true, ".pit": true, ".shk": true, ".sdk": true, ".bxy": true, ".bny": true, ".bqy": true}

// NeedsUnar reports whether unpacking format uses the external unar tool.
func NeedsUnar(format string) bool { return format != FormatZip && format != FormatShrinkIt && format != FormatBinaryII }

// HasArchiveExt reports whether name has a .sit, .sitx, .sea, or .cpt extension.
func HasArchiveExt(name string) bool {
	return archiveExts[strings.ToLower(filepath.Ext(name))]
}

// DetectName reports the archive format from the file name and leading bytes.
// size is the total file size (used for the Compact Pro header check).
func DetectName(name string, head []byte, size int64) (string, bool) {
	base := filepath.Base(name)
	if strings.HasPrefix(base, "._") {
		return "", false // AppleDouble sidecar, never an archive itself
	}
	if f := DetectMagic(head, size); f != "" {
		return f, true
	}
	if HasArchiveExt(base) {
		switch strings.ToLower(filepath.Ext(base)) {
		case ".cpt":
			return FormatCompact, true
		case ".dd":
			return FormatDiskDoubler, true
		case ".pit":
			return FormatPackIt, true
		case ".shk", ".sdk":
			return FormatShrinkIt, true
		case ".bxy", ".bny", ".bqy":
			return FormatBinaryII, true
		}
		return FormatSEA, true
	}
	// ZIP is recognized by extension plus the local-file/empty-archive
	// signature, so other ZIP-based files (for example Office documents)
	// are not treated as archives.
	if strings.EqualFold(filepath.Ext(base), ".zip") && isZip(head) {
		return FormatZip, true
	}
	return "", false
}

// Detect checks a file on disk.
func Detect(path string) (string, bool) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	buf := make([]byte, HeadSize)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", false
	}
	return DetectName(path, buf[:n], st.Size())
}

// DetectMagic identifies an archive by its magic bytes only. It returns "".
func DetectMagic(head []byte, size int64) string {
	switch {
	case isStuffItClassic(head):
		return FormatStuffIt
	case isStuffIt5(head):
		return FormatStuffIt5
	case len(head) >= 8 && bytes.HasPrefix(head, []byte("StuffIt")) && (head[7] == '!' || head[7] == '?'):
		return FormatStuffItX
	case isCompactPro(head, size):
		return FormatCompact
	case isDiskDoubler(head):
		return FormatDiskDoubler
	case isPackIt(head):
		return FormatPackIt
	case apple2.IsNuFX(head):
		return FormatShrinkIt
	case apple2.IsBinaryII(head):
		return FormatBinaryII
	}
	return ""
}

// isDiskDoubler matches DiskDoubler archives ("DDAR" for 3.x combined
// archives, "DDA2" for DiskDoubler Pro) and individually compressed
// DiskDoubler files (AB CD 00 54).
func isDiskDoubler(d []byte) bool {
	if len(d) < 4 {
		return false
	}
	switch string(d[:4]) {
	case "DDAR", "DDA2":
		return true
	}
	return bytes.Equal(d[:4], []byte{0xAB, 0xCD, 0x00, 0x54})
}

// isPackIt matches the PackIt entry markers "PMag" (stored), "PMa4"
// (Huffman), "PMa5" (XOR encrypted), and "PMa6" (DES encrypted).
func isPackIt(d []byte) bool {
	if len(d) < 4 || string(d[:3]) != "PMa" {
		return false
	}
	return d[3] == 'g' || d[3] == '4' || d[3] == '5' || d[3] == '6'
}

func isZip(d []byte) bool {
	return len(d) >= 4 && d[0] == 'P' && d[1] == 'K' &&
		((d[2] == 3 && d[3] == 4) || (d[2] == 5 && d[3] == 6))
}

// isStuffItClassic matches "SIT!" (and installer variants "STnn", "STin",
// "STiN") with "rLau" at offset 10.
func isStuffItClassic(d []byte) bool {
	if len(d) < 14 || string(d[10:14]) != "rLau" {
		return false
	}
	if string(d[:4]) == "SIT!" {
		return true
	}
	if d[0] == 'S' && d[1] == 'T' {
		if d[2] == 'i' && (d[3] == 'n' || (d[3] >= '0' && d[3] <= '9')) {
			return true
		}
		if d[2] >= '0' && d[2] <= '9' && d[3] >= '0' && d[3] <= '9' {
			return true
		}
	}
	return false
}

func isStuffIt5(d []byte) bool {
	const prefix = "StuffIt (c)1997-"
	return len(d) >= len(prefix) && string(d[:len(prefix)]) == prefix
}

// isCompactPro checks the Compact Pro header the same way The Unarchiver
// does: first byte 1, a catalog offset (big-endian at byte 4) inside the
// file, and a catalog whose stored CRC-32 matches. The CRC can only be
// checked when the whole catalog is inside head; otherwise the header
// sanity check decides.
func isCompactPro(head []byte, size int64) bool {
	if len(head) < 8 || head[0] != 1 {
		return false
	}
	off := int64(binary.BigEndian.Uint32(head[4:8]))
	if off < 8 || off+7 > size {
		return false
	}
	if off+7 > int64(len(head)) {
		return true
	}
	cat := head[off:]
	want := binary.BigEndian.Uint32(cat[0:4])
	n := int(binary.BigEndian.Uint16(cat[4:6]))
	commentLen := int(cat[6])
	p := 7 + commentLen
	if p > len(cat) {
		return false
	}
	crc := crc32.Update(0xffffffff, crc32.IEEETable, cat[4:p])
	for i := 0; i < n; i++ {
		if p >= len(cat) {
			return false
		}
		nameLen := int(cat[p])
		meta := 45
		if nameLen&0x80 != 0 { // directory
			meta = 2
		}
		end := p + 1 + (nameLen & 0x7f) + meta
		if end > len(cat) {
			return false
		}
		crc = crc32.Update(crc, crc32.IEEETable, cat[p:end])
		p = end
	}
	return crc == want || crc^0xffffffff == want
}
