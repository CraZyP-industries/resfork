// Package rsrc parses Classic Mac OS Resource Manager forks and renders
// Classic Mac icon resources (ICN#, ics#, icl8) to PNG data URLs.
package rsrc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/hfs"
)

// Fork represents a parsed Macintosh Resource Manager fork.
type Fork struct {
	Attributes uint16
	Resources  []Resource
}

// Resource is a single entry in a resource fork.
type Resource struct {
	Type       string
	ID         int16
	Name       string
	Attributes uint8
	Data       []byte
}

// ByType returns all resources of the given 4-character type.
func (f *Fork) ByType(typ string) []Resource {
	if f == nil {
		return nil
	}
	var out []Resource
	for _, r := range f.Resources {
		if r.Type == typ {
			out = append(out, r)
		}
	}
	return out
}

// Find returns the first resource matching type and ID.
func (f *Fork) Find(typ string, id int16) (*Resource, bool) {
	if f == nil {
		return nil, false
	}
	for i := range f.Resources {
		if f.Resources[i].Type == typ && f.Resources[i].ID == id {
			return &f.Resources[i], true
		}
	}
	return nil, false
}

// Parse decodes a raw Macintosh Resource Manager fork with strict bounds
// checking. Corrupt or truncated forks return an error rather than panicking.
func Parse(b []byte) (*Fork, error) {
	if len(b) < 16 {
		return nil, errors.New("rsrc: fork too short for header")
	}
	dataOff := uint64(binary.BigEndian.Uint32(b[0:4]))
	mapOff := uint64(binary.BigEndian.Uint32(b[4:8]))
	dataLen := uint64(binary.BigEndian.Uint32(b[8:12]))
	mapLen := uint64(binary.BigEndian.Uint32(b[12:16]))

	total := uint64(len(b))
	if dataOff > total || dataLen > total-dataOff {
		return nil, fmt.Errorf("rsrc: data section [%d:%d] out of bounds (len %d)", dataOff, dataOff+dataLen, total)
	}
	if mapOff > total || mapLen > total-mapOff {
		return nil, fmt.Errorf("rsrc: map section [%d:%d] out of bounds (len %d)", mapOff, mapOff+mapLen, total)
	}
	if mapLen < 30 {
		return nil, fmt.Errorf("rsrc: resource map too short (%d bytes)", mapLen)
	}

	rmap := b[mapOff : mapOff+mapLen]
	rdata := b[dataOff : dataOff+dataLen]

	attrs := binary.BigEndian.Uint16(rmap[22:24])
	typeListOff := uint64(binary.BigEndian.Uint16(rmap[24:26]))
	nameListOff := uint64(binary.BigEndian.Uint16(rmap[26:28]))

	if typeListOff+2 > mapLen {
		return nil, fmt.Errorf("rsrc: type list offset %d out of map bounds (%d)", typeListOff, mapLen)
	}
	if nameListOff > mapLen {
		return nil, fmt.Errorf("rsrc: name list offset %d out of map bounds (%d)", nameListOff, mapLen)
	}

	fork := &Fork{Attributes: attrs}

	numTypesM1 := binary.BigEndian.Uint16(rmap[typeListOff : typeListOff+2])
	if numTypesM1 == 0xFFFF {
		// Valid empty resource fork.
		return fork, nil
	}
	numTypes := int(numTypesM1) + 1
	typeEntriesEnd := typeListOff + 2 + uint64(numTypes)*8
	if typeEntriesEnd > mapLen {
		return nil, fmt.Errorf("rsrc: type list (%d types) exceeds map bounds", numTypes)
	}

	for i := 0; i < numTypes; i++ {
		off := typeListOff + 2 + uint64(i)*8
		typ := hfs.DecodeMacRoman(rmap[off : off+4])
		countM1 := binary.BigEndian.Uint16(rmap[off+4 : off+6])
		refOffRel := uint64(binary.BigEndian.Uint16(rmap[off+6 : off+8]))
		count := int(countM1) + 1

		refStart := typeListOff + refOffRel
		refEnd := refStart + uint64(count)*12
		if refStart > mapLen || refEnd > mapLen {
			return nil, fmt.Errorf("rsrc: reference list for %q exceeds map bounds", typ)
		}

		for j := 0; j < count; j++ {
			ro := refStart + uint64(j)*12
			id := int16(binary.BigEndian.Uint16(rmap[ro : ro+2]))
			nameOff := binary.BigEndian.Uint16(rmap[ro+2 : ro+4])
			rAttrs := rmap[ro+4]
			dOff := uint64(rmap[ro+5])<<16 | uint64(rmap[ro+6])<<8 | uint64(rmap[ro+7])

			var name string
			if nameOff != 0xFFFF {
				no := nameListOff + uint64(nameOff)
				if no >= mapLen {
					return nil, fmt.Errorf("rsrc: name offset for %q #%d out of bounds", typ, id)
				}
				nlen := uint64(rmap[no])
				if no+1+nlen > mapLen {
					return nil, fmt.Errorf("rsrc: name length for %q #%d out of bounds", typ, id)
				}
				name = hfs.DecodeMacRoman(rmap[no+1 : no+1+nlen])
			}

			if dOff+4 > dataLen {
				return nil, fmt.Errorf("rsrc: data offset for %q #%d out of bounds", typ, id)
			}
			dlen := uint64(binary.BigEndian.Uint32(rdata[dOff : dOff+4]))
			if dOff+4+dlen > dataLen {
				return nil, fmt.Errorf("rsrc: data length %d for %q #%d out of bounds", dlen, typ, id)
			}
			payload := make([]byte, dlen)
			copy(payload, rdata[dOff+4:dOff+4+dlen])

			fork.Resources = append(fork.Resources, Resource{
				Type:       typ,
				ID:         id,
				Name:       name,
				Attributes: rAttrs,
				Data:       payload,
			})
		}
	}

	return fork, nil
}

// ---------- Decoded preview types ----------

// TypeCount summarizes how many resources of a given type exist.
type TypeCount struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// ResourceInfo is the JSON-friendly summary of a single resource.
type ResourceInfo struct {
	Type       string `json:"type"`
	ID         int16  `json:"id"`
	Name       string `json:"name,omitempty"`
	Size       int    `json:"size"`
	Attributes uint8  `json:"attributes"`
	Preview    string `json:"preview,omitempty"`
}

// VersionInfo represents a decoded 'vers' resource (ID 1 = file, ID 2 = package).
type VersionInfo struct {
	ID         int16  `json:"id"`
	Major      int    `json:"major"`
	Minor      int    `json:"minor"`
	Bugfix     int    `json:"bugfix"`
	Stage      string `json:"stage"`
	NonFinal   uint8  `json:"non_final,omitempty"`
	RegionCode uint16 `json:"region_code"`
	Short      string `json:"short"`
	Long       string `json:"long"`
}

// StringInfo represents a decoded 'STR ' resource.
type StringInfo struct {
	ID    int16  `json:"id"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value"`
}

// StringListInfo represents a decoded 'STR#' resource.
type StringListInfo struct {
	ID     int16    `json:"id"`
	Name   string   `json:"name,omitempty"`
	Values []string `json:"values"`
}

// BundleMapping maps a local ID to a resource ID inside a 'BNDL' resource.
type BundleMapping struct {
	LocalID    int16 `json:"local_id"`
	ResourceID int16 `json:"resource_id"`
}

// BundleTypeEntry lists local->resource ID mappings for one type in a 'BNDL'.
type BundleTypeEntry struct {
	Type     string          `json:"type"`
	Mappings []BundleMapping `json:"mappings"`
}

// BundleInfo represents a decoded 'BNDL' resource.
type BundleInfo struct {
	ID        int16             `json:"id"`
	Owner     string            `json:"owner"`
	OwnerID   int16             `json:"owner_id"`
	Types     []BundleTypeEntry `json:"types"`
	FileTypes []string          `json:"file_types,omitempty"`
}

// FREFInfo represents a decoded 'FREF' resource.
type FREFInfo struct {
	ID       int16  `json:"id"`
	FileType string `json:"file_type"`
	LocalID  int16  `json:"local_id"`
	FileName string `json:"file_name,omitempty"`
}

// IconInfo represents a rendered Classic Mac icon resource as a PNG data URL.
type IconInfo struct {
	Type    string `json:"type"`
	ID      int16  `json:"id"`
	Name    string `json:"name,omitempty"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	DataURL string `json:"data_url"`
}

// InspectResult holds the full parsed summary of a resource fork.
type InspectResult struct {
	Attributes  uint16           `json:"attributes"`
	Count       int              `json:"count"`
	Types       []TypeCount      `json:"types"`
	Resources   []ResourceInfo   `json:"resources"`
	Versions    []VersionInfo    `json:"versions,omitempty"`
	Strings     []StringInfo     `json:"strings,omitempty"`
	StringLists []StringListInfo `json:"string_lists,omitempty"`
	Bundles     []BundleInfo     `json:"bundles,omitempty"`
	FileRefs    []FREFInfo       `json:"file_refs,omitempty"`
	Icons       []IconInfo       `json:"icons,omitempty"`
	Sounds      []SoundInfo      `json:"sounds,omitempty"`
	Texts       []TextInfo       `json:"texts,omitempty"`
}

// Inspect produces a structured summary of a parsed resource fork, including
// decoded vers/STR /STR#/BNDL/FREF metadata and base64 PNG icon previews.
func Inspect(f *Fork) *InspectResult {
	res := &InspectResult{
		Attributes: f.Attributes,
		Count:      len(f.Resources),
		Types:      []TypeCount{},
		Resources:  make([]ResourceInfo, 0, len(f.Resources)),
		Icons:      []IconInfo{},
		Sounds:     []SoundInfo{},
		Texts:      []TextInfo{},
	}

	typeCounts := map[string]int{}
	frefByID := map[int16]FREFInfo{}

	for _, r := range f.Resources {
		typeCounts[r.Type]++
		if r.Type == "FREF" {
			if fr, ok := DecodeFREF(r.ID, r.Data); ok {
				res.FileRefs = append(res.FileRefs, fr)
				frefByID[r.ID] = fr
			}
		}
	}

	for t, c := range typeCounts {
		res.Types = append(res.Types, TypeCount{Type: t, Count: c})
	}
	sort.Slice(res.Types, func(i, j int) bool { return res.Types[i].Type < res.Types[j].Type })

	icnMasks := map[int16][]byte{}
	stylIDs := map[int16]bool{}
	for _, r := range f.Resources {
		if r.Type == "ICN#" && len(r.Data) >= 256 {
			icnMasks[r.ID] = r.Data[128:256]
		}
		if r.Type == "styl" {
			stylIDs[r.ID] = true
		}
	}

	for _, r := range f.Resources {
		info := ResourceInfo{
			Type:       r.Type,
			ID:         r.ID,
			Name:       r.Name,
			Size:       len(r.Data),
			Attributes: r.Attributes,
		}
		switch r.Type {
		case "vers":
			if v, ok := DecodeVers(r.ID, r.Data); ok {
				res.Versions = append(res.Versions, v)
				if v.Long != "" {
					info.Preview = v.Long
				} else if v.Short != "" {
					info.Preview = v.Short
				} else {
					info.Preview = fmt.Sprintf("%d.%d.%d (%s)", v.Major, v.Minor, v.Bugfix, v.Stage)
				}
			}
		case "STR ":
			if s, ok := DecodeSTR(r.Data); ok {
				res.Strings = append(res.Strings, StringInfo{ID: r.ID, Name: r.Name, Value: s})
				info.Preview = truncatePreview(s, 80)
			}
		case "STR#":
			if list, ok := DecodeSTRList(r.Data); ok {
				res.StringLists = append(res.StringLists, StringListInfo{ID: r.ID, Name: r.Name, Values: list})
				if len(list) > 0 {
					info.Preview = fmt.Sprintf("%d string(s): %s", len(list), truncatePreview(strings.Join(list, " | "), 72))
				} else {
					info.Preview = "0 strings"
				}
			}
		case "BNDL":
			if b, ok := DecodeBNDL(r.ID, r.Data, frefByID); ok {
				res.Bundles = append(res.Bundles, b)
				if len(b.FileTypes) > 0 {
					info.Preview = fmt.Sprintf("owner %s (%s)", b.Owner, strings.Join(b.FileTypes, ", "))
				} else {
					info.Preview = fmt.Sprintf("owner %s", b.Owner)
				}
			}
		case "FREF":
			if fr, ok := frefByID[r.ID]; ok {
				info.Preview = fmt.Sprintf("type %s (local %d)", fr.FileType, fr.LocalID)
			}
		case "ICN#":
			if du, err := RenderICNHash(r.Data); err == nil {
				res.Icons = append(res.Icons, IconInfo{Type: r.Type, ID: r.ID, Name: r.Name, Width: 32, Height: 32, DataURL: du})
				info.Preview = "32x32 1-bit icon"
			}
		case "ics#":
			if du, err := RenderICSHash(r.Data); err == nil {
				res.Icons = append(res.Icons, IconInfo{Type: r.Type, ID: r.ID, Name: r.Name, Width: 16, Height: 16, DataURL: du})
				info.Preview = "16x16 1-bit icon"
			}
		case "icl8":
			if du, err := RenderICL8(r.Data, icnMasks[r.ID]); err == nil {
				res.Icons = append(res.Icons, IconInfo{Type: r.Type, ID: r.ID, Name: r.Name, Width: 32, Height: 32, DataURL: du})
				info.Preview = "32x32 8-bit color icon"
			}
		case "snd ":
			if snd, err := DecodeSound(r.ID, r.Name, r.Data); err == nil {
				res.Sounds = append(res.Sounds, snd)
				if snd.Note != "" {
					info.Preview = snd.Note
				} else {
					ch := "mono"
					if snd.Channels == 2 {
						ch = "stereo"
					}
					info.Preview = fmt.Sprintf("%d Hz %d-bit %s (%dms)", snd.SampleRate, snd.BitsPerSample, ch, snd.DurationMS)
				}
			}
		case "TEXT":
			txt := DecodeTEXT(r.ID, r.Name, r.Data, stylIDs[r.ID])
			res.Texts = append(res.Texts, txt)
			info.Preview = truncatePreview(txt.Text, 80)
		}
		res.Resources = append(res.Resources, info)
	}

	iconRank := func(t string) int {
		switch t {
		case "icl8":
			return 0
		case "ICN#":
			return 1
		case "ics#":
			return 2
		default:
			return 3
		}
	}
	sort.Slice(res.Icons, func(i, j int) bool {
		if res.Icons[i].ID != res.Icons[j].ID {
			return res.Icons[i].ID < res.Icons[j].ID
		}
		return iconRank(res.Icons[i].Type) < iconRank(res.Icons[j].Type)
	})
	sort.Slice(res.Sounds, func(i, j int) bool {
		return res.Sounds[i].ID < res.Sounds[j].ID
	})
	sort.Slice(res.Texts, func(i, j int) bool {
		return res.Texts[i].ID < res.Texts[j].ID
	})

	return res
}

func truncatePreview(s string, max int) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func decodeBCD(b byte) int {
	hi := int(b >> 4)
	lo := int(b & 0x0F)
	if hi <= 9 && lo <= 9 {
		return hi*10 + lo
	}
	return int(b)
}

func stageName(s byte) string {
	switch s {
	case 0x20:
		return "development"
	case 0x40:
		return "alpha"
	case 0x60:
		return "beta"
	case 0x80:
		return "final"
	default:
		return fmt.Sprintf("0x%02x", s)
	}
}

// DecodeVers decodes a Classic Mac 'vers' resource payload.
func DecodeVers(id int16, data []byte) (VersionInfo, bool) {
	if len(data) < 7 {
		return VersionInfo{}, false
	}
	v := VersionInfo{
		ID:         id,
		Major:      decodeBCD(data[0]),
		Minor:      int(data[1] >> 4),
		Bugfix:     int(data[1] & 0x0F),
		Stage:      stageName(data[2]),
		NonFinal:   data[3],
		RegionCode: binary.BigEndian.Uint16(data[4:6]),
	}
	shortLen := int(data[6])
	pos := 7
	if pos+shortLen > len(data) {
		shortLen = len(data) - pos
	}
	v.Short = hfs.DecodeMacRoman(data[pos : pos+shortLen])
	pos += shortLen
	if pos < len(data) {
		longLen := int(data[pos])
		pos++
		if pos+longLen > len(data) {
			longLen = len(data) - pos
		}
		v.Long = hfs.DecodeMacRoman(data[pos : pos+longLen])
	}
	return v, true
}

// DecodeSTR decodes a Classic Mac 'STR ' Pascal string resource.
func DecodeSTR(data []byte) (string, bool) {
	if len(data) < 1 {
		return "", false
	}
	n := int(data[0])
	if 1+n > len(data) {
		n = len(data) - 1
	}
	return hfs.DecodeMacRoman(data[1 : 1+n]), true
}

// DecodeSTRList decodes a Classic Mac 'STR#' Pascal string list resource.
func DecodeSTRList(data []byte) ([]string, bool) {
	if len(data) < 2 {
		return nil, false
	}
	count := int(binary.BigEndian.Uint16(data[0:2]))
	out := make([]string, 0, count)
	pos := 2
	for i := 0; i < count && pos < len(data); i++ {
		n := int(data[pos])
		pos++
		if pos+n > len(data) {
			n = len(data) - pos
		}
		out = append(out, hfs.DecodeMacRoman(data[pos:pos+n]))
		pos += n
	}
	return out, true
}

// DecodeFREF decodes a Classic Mac 'FREF' resource.
func DecodeFREF(id int16, data []byte) (FREFInfo, bool) {
	if len(data) < 6 {
		return FREFInfo{}, false
	}
	fr := FREFInfo{
		ID:       id,
		FileType: hfs.DecodeMacRoman(data[0:4]),
		LocalID:  int16(binary.BigEndian.Uint16(data[4:6])),
	}
	if len(data) > 6 {
		n := int(data[6])
		if 7+n <= len(data) && n > 0 {
			fr.FileName = hfs.DecodeMacRoman(data[7 : 7+n])
		}
	}
	return fr, true
}

// DecodeBNDL decodes a Classic Mac 'BNDL' resource and cross-references any
// FREF entries to list supported file types.
func DecodeBNDL(id int16, data []byte, frefs map[int16]FREFInfo) (BundleInfo, bool) {
	if len(data) < 8 {
		return BundleInfo{}, false
	}
	b := BundleInfo{
		ID:      id,
		Owner:   hfs.DecodeMacRoman(data[0:4]),
		OwnerID: int16(binary.BigEndian.Uint16(data[4:6])),
	}
	typeCountM1 := binary.BigEndian.Uint16(data[6:8])
	if typeCountM1 == 0xFFFF {
		return b, true
	}
	typeCount := int(typeCountM1) + 1
	pos := 8
	seenFT := map[string]bool{}
	for i := 0; i < typeCount; i++ {
		if pos+6 > len(data) {
			break
		}
		typ := hfs.DecodeMacRoman(data[pos : pos+4])
		mapCountM1 := binary.BigEndian.Uint16(data[pos+4 : pos+6])
		pos += 6
		entry := BundleTypeEntry{Type: typ}
		if mapCountM1 != 0xFFFF {
			mc := int(mapCountM1) + 1
			for j := 0; j < mc && pos+4 <= len(data); j++ {
				localID := int16(binary.BigEndian.Uint16(data[pos : pos+2]))
				resID := int16(binary.BigEndian.Uint16(data[pos+2 : pos+4]))
				pos += 4
				entry.Mappings = append(entry.Mappings, BundleMapping{LocalID: localID, ResourceID: resID})
				if typ == "FREF" && frefs != nil {
					if fr, ok := frefs[resID]; ok && fr.FileType != "" && !seenFT[fr.FileType] {
						seenFT[fr.FileType] = true
						b.FileTypes = append(b.FileTypes, fr.FileType)
					}
				}
			}
		}
		b.Types = append(b.Types, entry)
	}
	return b, true
}
