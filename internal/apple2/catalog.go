package apple2

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// FileTypeEntry describes one Apple II ProDOS or DOS 3.3 file type (and optional aux type).
type FileTypeEntry struct {
	Platform    string `json:"platform"`              // "prodos" or "dos33"
	FileType    uint16 `json:"file_type"`
	FileTypeHex string `json:"file_type_hex"`
	Code        string `json:"code"`                  // e.g. "BIN", "TXT", "S16", or DOS "A", "B"
	AuxType     *uint32 `json:"aux_type,omitempty"`
	AuxTypeHex  string `json:"aux_type_hex,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source,omitempty"`      // "builtin" or "user"
}

// UserTypeOverride is one user-supplied override entry in apple2-types.json.
type UserTypeOverride struct {
	Platform    string `json:"platform,omitempty"` // default "prodos"
	FileType    string `json:"file_type"`          // e.g. "$F1" or "0xF1"
	AuxType     string `json:"aux_type,omitempty"` // optional, e.g. "$0000"
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// UserTypeFile is the JSON file format for user overrides.
type UserTypeFile struct {
	Overrides []UserTypeOverride `json:"overrides"`
}

type prodosTypeDef struct {
	ft   uint16
	code string
	name string
	desc string
}

type prodosAuxDef struct {
	ft   uint16
	aux  uint32
	code string
	name string
	desc string
}

// Built-in ProDOS file type catalog (from Apple II File Type Notes).
var builtinProDOSTypes = []prodosTypeDef{
	{0x00, "UNK", "Unknown", "Typeless or unknown file"},
	{0x01, "BAD", "Bad Blocks", "Bad blocks file"},
	{0x02, "PCD", "Pascal Code", "Apple II Pascal code file"},
	{0x03, "PTX", "Pascal Text", "Apple II Pascal text file"},
	{0x04, "TXT", "ASCII Text", "ProDOS ASCII text file (aux = record length, 0 = sequential)"},
	{0x05, "PDA", "Pascal Data", "Apple II Pascal data file"},
	{0x06, "BIN", "Binary", "Binary file (aux = load address)"},
	{0x07, "FNT", "Font", "Apple III / II font file"},
	{0x08, "FOT", "Graphics", "Apple II Hi-Res / Double Hi-Res graphics image"},
	{0x09, "BA3", "Business BASIC", "Apple III Business BASIC program"},
	{0x0A, "DA3", "Business BASIC Data", "Apple III Business BASIC data"},
	{0x0B, "WPF", "Word Processor", "Generic word processor document"},
	{0x0C, "SOS", "SOS System", "Apple III SOS system file"},
	{0x0F, "DIR", "Directory", "ProDOS subdirectory"},
	{0x10, "RPD", "RPS Data", "RPS data file"},
	{0x11, "RPI", "RPS Index", "RPS index file"},
	{0x12, "AFD", "AppleFile Discard", "AppleFile discard file"},
	{0x13, "AFM", "AppleFile Model", "AppleFile model file"},
	{0x14, "AFR", "AppleFile Report", "AppleFile report format"},
	{0x15, "SCL", "Screen Library", "Screen library file"},
	{0x16, "PFS", "PFS Document", "PFS:File/Write/Plan document"},
	{0x19, "ADB", "AppleWorks Database", "AppleWorks database file"},
	{0x1A, "AWP", "AppleWorks Word Processor", "AppleWorks word processor document"},
	{0x1B, "ASP", "AppleWorks Spreadsheet", "AppleWorks spreadsheet file"},
	{0x20, "TDM", "Desktop Manager", "Desktop Manager document"},
	{0x2A, "8SC", "Source Code", "Apple IIe/IIc source code"},
	{0x2B, "8OB", "Object Code", "Apple IIe/IIc object code"},
	{0x2C, "8IC", "Interpreted Code", "Apple IIe/IIc interpreted code"},
	{0x2D, "8LD", "Language Data", "Apple IIe/IIc language data"},
	{0x2E, "P8C", "ProDOS 8 Code", "ProDOS 8 code module"},
	{0x41, "OCR", "Optical Character Recognition", "OCR document"},
	{0x42, "FTD", "File Type Descriptors", "GS/OS Finder file type descriptor table"},
	{0x50, "GWP", "Apple IIgs Word Processor", "GS/OS word processor document (e.g. AppleWorks GS, Teach)"},
	{0x51, "GSS", "Apple IIgs Spreadsheet", "GS/OS spreadsheet document"},
	{0x52, "GDB", "Apple IIgs Database", "GS/OS database document"},
	{0x53, "DRW", "Object-Oriented Graphics", "GS/OS drawing document"},
	{0x54, "GDP", "Desktop Publishing", "GS/OS desktop publishing document"},
	{0x55, "HMD", "HyperMedia", "HyperCard IIGS / HyperStudio stack"},
	{0x56, "EDU", "Educational Data", "Educational software data"},
	{0x57, "STN", "Stationery", "Document template/stationery"},
	{0x58, "HLP", "Help File", "Online help file"},
	{0x59, "COM", "Communications", "Communications settings/capture"},
	{0x5A, "CFG", "Configuration", "Application configuration file"},
	{0x5B, "ANM", "Animation", "Animation file"},
	{0x5C, "MUM", "Multimedia", "Multimedia document"},
	{0x5D, "ENT", "Entertainment", "Game data / saved game"},
	{0x5E, "DVU", "Development Utility", "Development utility file"},
	{0x60, "PRE", "PC Pre-Boot", "PC Transporter pre-boot"},
	{0x6B, "BIO", "PC BIOS", "PC Transporter BIOS"},
	{0x6D, "DVR", "PC Driver", "PC Transporter driver"},
	{0x6E, "PRE", "PC Pre-Boot", "PC Transporter pre-boot"},
	{0x6F, "HDV", "PC Hard Disk", "PC Transporter hard disk image"},
	{0xAB, "GSB", "GS BASIC", "Apple IIgs BASIC program"},
	{0xAC, "TDF", "GS BASIC TDF", "Apple IIgs BASIC tool definition"},
	{0xAD, "BDF", "GS BASIC Data", "Apple IIgs BASIC data file"},
	{0xB0, "SRC", "APW Source", "Apple IIgs APW / ORCA source code"},
	{0xB1, "OBJ", "APW Object", "Apple IIgs APW / ORCA object code"},
	{0xB2, "LIB", "APW Library", "Apple IIgs APW / ORCA library"},
	{0xB3, "S16", "GS/OS Application", "Apple IIgs 16-bit application"},
	{0xB4, "RTL", "Runtime Library", "GS/OS runtime library"},
	{0xB5, "EXE", "GS/OS Shell Application", "APW / ORCA / GNO shell executable"},
	{0xB6, "PIF", "Permanent Init", "GS/OS permanent initialization file"},
	{0xB7, "TIF", "Temporary Init", "GS/OS temporary initialization file"},
	{0xB8, "NDA", "New Desk Accessory", "Apple IIgs New Desk Accessory"},
	{0xB9, "CDA", "Classic Desk Accessory", "Apple IIgs Classic Desk Accessory"},
	{0xBA, "TOL", "Tool", "Apple IIgs RAM-based toolset"},
	{0xBB, "DRV", "Device Driver", "GS/OS device driver"},
	{0xBC, "LDF", "Load File", "Generic GS/OS load file"},
	{0xBD, "FST", "File System Translator", "GS/OS File System Translator"},
	{0xBF, "DOC", "GS/OS Document", "Generic GS/OS document"},
	{0xC0, "PNT", "Packed Super Hi-Res", "Apple IIgs packed Super Hi-Res graphics"},
	{0xC1, "PIC", "Super Hi-Res", "Apple IIgs unpacked Super Hi-Res graphics"},
	{0xC2, "ANI", "PaintWorks Animation", "PaintWorks animation file"},
	{0xC3, "PAL", "PaintWorks Palette", "PaintWorks color palette"},
	{0xC5, "OOG", "Object-Oriented Graphics", "Object-oriented graphics"},
	{0xC6, "SCR", "Script", "Script file"},
	{0xC7, "CDV", "Control Panel", "Apple IIgs Control Panel CDev"},
	{0xC8, "FON", "GS/OS Font", "Apple IIgs QuickDraw II font"},
	{0xC9, "FND", "Finder Data", "GS/OS Finder data file"},
	{0xCA, "ICN", "Finder Icons", "GS/OS Finder icon file"},
	{0xD5, "MUS", "Music Sequence", "Apple IIgs music sequence"},
	{0xD6, "INS", "Instrument", "Apple IIgs sound instrument"},
	{0xD7, "MDI", "MIDI", "MIDI sequence data"},
	{0xD8, "SND", "Sampled Sound", "Apple IIgs sampled audio (AIFF / rSoundSample)"},
	{0xDB, "DBM", "DB Master", "DB Master document"},
	{0xE0, "LBR", "Archive / Library", "ShrinkIt (NuFX), Binary II, ACU, or ALU archive"},
	{0xE2, "ATK", "AppleTalk Data", "AppleTalk data file"},
	{0xEE, "R16", "EDASM 816 Relocatable", "EDASM 816 relocatable code"},
	{0xEF, "PAS", "Pascal Area", "ProDOS Pascal area"},
	{0xF0, "CMD", "ProDOS Command", "BASIC.SYSTEM external command"},
	{0xF1, "U01", "User Defined 1", "User-defined ProDOS file type $F1"},
	{0xF2, "U02", "User Defined 2", "User-defined ProDOS file type $F2"},
	{0xF3, "U03", "User Defined 3", "User-defined ProDOS file type $F3"},
	{0xF4, "U04", "User Defined 4", "User-defined ProDOS file type $F4"},
	{0xF5, "U05", "User Defined 5", "User-defined ProDOS file type $F5"},
	{0xF6, "U06", "User Defined 6", "User-defined ProDOS file type $F6"},
	{0xF7, "U07", "User Defined 7", "User-defined ProDOS file type $F7"},
	{0xF8, "U08", "User Defined 8", "User-defined ProDOS file type $F8"},
	{0xF9, "OS ", "GS/OS System", "GS/OS system file"},
	{0xFA, "INT", "Integer BASIC", "Integer BASIC program"},
	{0xFB, "IVR", "Integer BASIC Variables", "Integer BASIC variable file"},
	{0xFC, "BAS", "Applesoft BASIC", "Applesoft BASIC program (aux = load address, usually $0801)"},
	{0xFD, "VAR", "Applesoft Variables", "Applesoft BASIC variable file"},
	{0xFE, "REL", "Relocatable Code", "EDASM relocatable object module"},
	{0xFF, "SYS", "ProDOS 8 System", "ProDOS 8 system program (loads at $2000)"},
}

var builtinProDOSAuxTypes = []prodosAuxDef{
	{0x50, 0x5445, "GWP", "Teach Document", "Apple IIgs Teach styled text document"},
	{0x50, 0x8010, "GWP", "AppleWorks GS WP", "AppleWorks GS word processor document"},
	{0xB0, 0x0001, "SRC", "APW Text", "APW generic text source"},
	{0xB0, 0x0003, "SRC", "65816 Assembly", "APW / ORCA/M 65816 assembly source"},
	{0xB0, 0x0005, "SRC", "ORCA/Pascal Source", "Apple IIgs Pascal source code"},
	{0xB0, 0x0008, "SRC", "ORCA/C Source", "Apple IIgs C source code"},
	{0xB0, 0x000A, "SRC", "APW C Source", "APW C source code"},
	{0xC0, 0x0000, "PNT", "PaintWorks Packed", "PaintWorks packed Super Hi-Res image"},
	{0xC0, 0x0001, "PNT", "PackBytes SHR", "Packed Super Hi-Res screen"},
	{0xC0, 0x0002, "PNT", "Apple Preferred Format", "Apple Preferred Format (APF) Super Hi-Res"},
	{0xC1, 0x0000, "PIC", "Super Hi-Res Screen", "Unpacked 32K Super Hi-Res screen ($2000-$9FFF)"},
	{0xC1, 0x0001, "PIC", "QuickDraw PICT", "Apple IIgs QuickDraw II PICT"},
	{0xC1, 0x0002, "PIC", "3200-Color SHR", "Brooks 3200-color Super Hi-Res image"},
	{0xD8, 0x0000, "SND", "AIFF Sound", "Audio Interchange File Format"},
	{0xD8, 0x0001, "SND", "AIFF-C Sound", "Compressed Audio Interchange File Format"},
	{0xE0, 0x0005, "LBR", "DiskCopy 4.2", "Apple Disk Copy 4.2 disk image"},
	{0xE0, 0x8000, "LBR", "Binary II", "Binary II (.bny/.bqy) archive"},
	{0xE0, 0x8002, "LBR", "ShrinkIt (NuFX)", "ShrinkIt / GS-ShrinkIt NuFX (.shk/.sdk) archive"},
}

var builtinDOS33Types = []prodosTypeDef{
	{0x00, "T", "DOS 3.3 Text", "Sequential or random-access ASCII text file"},
	{0x01, "I", "Integer BASIC", "Integer BASIC program"},
	{0x02, "A", "Applesoft BASIC", "Applesoft BASIC program"},
	{0x04, "B", "DOS 3.3 Binary", "Binary file (4-byte load address + length header)"},
	{0x08, "S", "DOS 3.3 S-Type", "Special / S-type file"},
	{0x10, "R", "DOS 3.3 Relocatable", "Relocatable object module"},
	{0x20, "a", "DOS 3.3 A-Type (new)", "Extended A-type file"},
	{0x40, "b", "DOS 3.3 B-Type (new)", "Extended B-type file"},
}

// Catalog holds the built-in Apple II file type catalog plus optional user overrides.
type Catalog struct {
	entries []FileTypeEntry
}

// DefaultCatalog returns the built-in Apple II file type catalog without user overrides.
func DefaultCatalog() *Catalog {
	return NewCatalog(nil)
}

// NewCatalog creates a Catalog with optional user overrides applied on top of built-ins.
func NewCatalog(overrides []UserTypeOverride) *Catalog {
	var list []FileTypeEntry
	for _, t := range builtinProDOSTypes {
		list = append(list, FileTypeEntry{
			Platform:    "prodos",
			FileType:    t.ft,
			FileTypeHex: fmt.Sprintf("$%02X", t.ft),
			Code:        t.code,
			Name:        t.name,
			Description: t.desc,
			Source:      "builtin",
		})
	}
	for _, a := range builtinProDOSAuxTypes {
		aux := a.aux
		list = append(list, FileTypeEntry{
			Platform:    "prodos",
			FileType:    a.ft,
			FileTypeHex: fmt.Sprintf("$%02X", a.ft),
			Code:        a.code,
			AuxType:     &aux,
			AuxTypeHex:  fmt.Sprintf("$%04X", aux),
			Name:        a.name,
			Description: a.desc,
			Source:      "builtin",
		})
	}
	for _, t := range builtinDOS33Types {
		list = append(list, FileTypeEntry{
			Platform:    "dos33",
			FileType:    t.ft,
			FileTypeHex: fmt.Sprintf("$%02X", t.ft),
			Code:        t.code,
			Name:        t.name,
			Description: t.desc,
			Source:      "builtin",
		})
	}

	c := &Catalog{entries: list}
	for _, ov := range overrides {
		c.applyOverride(ov)
	}
	return c
}

func (c *Catalog) applyOverride(ov UserTypeOverride) {
	plat := strings.ToLower(strings.TrimSpace(ov.Platform))
	if plat == "" {
		plat = "prodos"
	}
	ft, err := parseHexOrDec(ov.FileType)
	if err != nil || ft > 0xFFFF {
		return
	}
	var auxPtr *uint32
	auxHex := ""
	if strings.TrimSpace(ov.AuxType) != "" {
		av, err := parseHexOrDec(ov.AuxType)
		if err != nil {
			return
		}
		a32 := uint32(av)
		auxPtr = &a32
		auxHex = fmt.Sprintf("$%04X", a32)
	}
	ent := FileTypeEntry{
		Platform:    plat,
		FileType:    uint16(ft),
		FileTypeHex: fmt.Sprintf("$%02X", ft),
		Code:        ov.Code,
		AuxType:     auxPtr,
		AuxTypeHex:  auxHex,
		Name:        ov.Name,
		Description: ov.Description,
		Source:      "user",
	}
	// Replace matching existing entry if present.
	for i := range c.entries {
		e := &c.entries[i]
		if e.Platform == ent.Platform && e.FileType == ent.FileType {
			sameAux := (e.AuxType == nil && ent.AuxType == nil) ||
				(e.AuxType != nil && ent.AuxType != nil && *e.AuxType == *ent.AuxType)
			if sameAux {
				c.entries[i] = ent
				return
			}
		}
	}
	c.entries = append(c.entries, ent)
}

// LoadUserOverrides reads user Apple II file type overrides from a JSON file.
// Missing files return nil, nil.
func LoadUserOverrides(path string) ([]UserTypeOverride, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var f UserTypeFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return f.Overrides, nil
}

// SaveUserOverrides writes user Apple II file type overrides to path.
func SaveUserOverrides(path string, overrides []UserTypeOverride) error {
	f := UserTypeFile{Overrides: overrides}
	if f.Overrides == nil {
		f.Overrides = []UserTypeOverride{}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(path, b, 0o644)
}

// LookupProDOS finds the best match for a ProDOS file type and aux type
// (preferring an exact aux-type match, then falling back to the base file type).
func (c *Catalog) LookupProDOS(fileType uint16, auxType uint32) (FileTypeEntry, bool) {
	var base *FileTypeEntry
	for i := range c.entries {
		e := &c.entries[i]
		if e.Platform != "prodos" || e.FileType != fileType {
			continue
		}
		if e.AuxType != nil && *e.AuxType == auxType {
			return *e, true
		}
		if e.AuxType == nil {
			base = e
		}
	}
	if base != nil {
		return *base, true
	}
	return FileTypeEntry{}, false
}

// LookupDOS33 finds the catalog entry for a DOS 3.3 type code (e.g. "A", "B", "T")
// or raw byte value.
func (c *Catalog) LookupDOS33(codeOrHex string) (FileTypeEntry, bool) {
	q := strings.TrimSpace(codeOrHex)
	for _, e := range c.entries {
		if e.Platform != "dos33" {
			continue
		}
		if e.Code == q || strings.EqualFold(e.FileTypeHex, q) {
			return e, true
		}
	}
	if v, err := parseHexOrDec(q); err == nil {
		for _, e := range c.entries {
			if e.Platform == "dos33" && e.FileType == uint16(v&0x7F) {
				return e, true
			}
		}
	}
	return FileTypeEntry{}, false
}

// Search searches the catalog by hex code (e.g. "$06", "0xB3", "c0"),
// mnemonic ("BIN", "S16", "TXT"), or substring of name/description.
// platform may be "", "prodos", or "dos33".
func (c *Catalog) Search(query, platform string) []FileTypeEntry {
	q := strings.TrimSpace(query)
	ql := strings.ToLower(q)
	plat := strings.ToLower(strings.TrimSpace(platform))

	var hexVal uint64
	hasHex := false
	if q != "" {
		if v, err := parseHexOrDec(q); err == nil {
			hexVal = v
			hasHex = true
		}
	}

	var out []FileTypeEntry
	for _, e := range c.entries {
		if plat != "" && e.Platform != plat {
			continue
		}
		if q == "" {
			out = append(out, e)
			continue
		}
		if hasHex && uint64(e.FileType) == hexVal {
			out = append(out, e)
			continue
		}
		if hasHex && e.AuxType != nil && uint64(*e.AuxType) == hexVal {
			out = append(out, e)
			continue
		}
		if strings.EqualFold(e.Code, q) ||
			strings.Contains(strings.ToLower(e.Name), ql) ||
			strings.Contains(strings.ToLower(e.Description), ql) ||
			strings.Contains(strings.ToLower(e.FileTypeHex), ql) ||
			strings.Contains(strings.ToLower(e.AuxTypeHex), ql) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Platform != out[j].Platform {
			return out[i].Platform < out[j].Platform
		}
		if out[i].FileType != out[j].FileType {
			return out[i].FileType < out[j].FileType
		}
		var ai, aj int64 = -1, -1
		if out[i].AuxType != nil {
			ai = int64(*out[i].AuxType)
		}
		if out[j].AuxType != nil {
			aj = int64(*out[j].AuxType)
		}
		return ai < aj
	})
	return out
}

// ProDOSFileTypeCode returns the 3-character mnemonic for a ProDOS file type
// (e.g. "BIN", "TXT", "S16"), or "$XX" if unknown.
func ProDOSFileTypeCode(ft uint16) string {
	for _, t := range builtinProDOSTypes {
		if t.ft == ft {
			return t.code
		}
	}
	return fmt.Sprintf("$%02X", ft)
}

func parseHexOrDec(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty number")
	}
	if strings.HasPrefix(s, "$") {
		return strconv.ParseUint(s[1:], 16, 32)
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		return strconv.ParseUint(s[2:], 16, 32)
	}
	// If it's 2 or 4 hex digits with letters A-F, parse as hex.
	if len(s) == 2 || len(s) == 4 {
		if v, err := strconv.ParseUint(s, 16, 32); err == nil {
			return v, nil
		}
	}
	return strconv.ParseUint(s, 10, 32)
}
