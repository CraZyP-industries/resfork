package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path"
	"strings"
)

// apple2ManualRecord is a Manuals Hub version 1 index record.
type apple2ManualRecord struct {
	ID           string  `json:"id"`
	Source       string  `json:"source"`
	SourceURL    string  `json:"source_url"`
	LicenseNote  string  `json:"license_note"`
	RightsStatus string  `json:"rights_status"`
	Platform     string  `json:"platform"`
	Region       string  `json:"region"`
	Serial       *string `json:"serial"`
	Title        string  `json:"title"`
	DocType      string  `json:"doc_type"`
	SHA256       *string `json:"sha256"`
	PageCount    *int    `json:"page_count"`
	Complete     *bool   `json:"complete"`
	DPI          *int    `json:"dpi"`
}

const apple2ManualLicense = "Apple II Documentation Project; credit the project and the original rights holder. Rights unclear unless this file has a license or permission note."

func apple2SourceURL(base *url.URL, rel string) string {
	u := *base
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	segs := strings.Split(rel, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	basePath := strings.TrimRight(u.EscapedPath(), "/")
	u.Path = strings.TrimRight(base.Path, "/") + "/" + rel
	u.RawPath = basePath + "/" + strings.Join(segs, "/")
	return u.String()
}

// apple2ManualID derives a stable UUID from the source and relative path, so
// repeated requests and different mirrors return the same ID.
func apple2ManualID(rel string) string {
	sum := sha256.Sum256([]byte("apple2_docs\x00" + rel))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x80 // custom (version 8) UUID
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return "mh-" + h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func apple2Words(s string) string {
	return " " + strings.Join(normalizeApple2Name(s), " ") + " "
}

func apple2HasWord(words string, phrases ...string) bool {
	for _, p := range phrases {
		if strings.Contains(words, " "+p+" ") {
			return true
		}
	}
	return false
}

func apple2ManualPlatform(rel string) string {
	parts := strings.Split(rel, "/")
	whole := apple2Words(rel)
	if apple2HasWord(whole, "apple ii", "apple 2", "apple iie", "apple iic", "apple iigs") {
		return "apple2"
	}
	candidates := []string{strings.TrimSuffix(parts[len(parts)-1], path.Ext(parts[len(parts)-1]))}
	if len(parts) > 1 {
		candidates = append(candidates, parts[1])
	}
	for _, part := range candidates {
		w := apple2Words(part)
		switch {
		case apple2HasWord(w, "apple iii", "apple 3"):
			return "apple3"
		case apple2HasWord(w, "apple i", "apple 1"):
			return "apple1"
		case w == " macintosh " || w == " apple macintosh ":
			return "mac"
		case w == " apple lisa " || w == " lisa ":
			return "lisa"
		}
	}
	return "apple2"
}

func apple2ManualDocType(rel string) string {
	ext := strings.ToLower(path.Ext(rel))
	name := apple2Words(strings.TrimSuffix(path.Base(rel), path.Ext(rel)))
	dir := apple2Words(path.Dir(rel))
	isText := ext == ".txt" || ext == ".html" || ext == ".htm" || ext == ".rtf"

	switch {
	case apple2HasWord(name, "registration card", "warranty card"):
		return "registration_card"
	case apple2HasWord(name, "poster", "posters"):
		return "poster"
	case apple2HasWord(name, "map", "maps"):
		return "map"
	case apple2HasWord(name, "reference card", "brochure", "brochures", "advertisement", "advert", "flyer"):
		return "insert"
	case apple2HasWord(name, "schematic", "schematics", "datasheet", "datasheets", "data sheet", "technical reference", "reference manual", "specification", "specifications", "programming", "technical manual"):
		return "technical_reference"
	case apple2HasWord(name, "manual", "manuals", "user guide", "users guide", "user s guide", "instructions", "installation", "owner s guide", "owners guide"):
		return "manual"
	case apple2HasWord(name, "magazine", "newsletter"):
		return "magazine"
	}

	switch {
	case apple2HasWord(dir, "schematics", "schematic", "datasheets", "datasheet", "service", "programming"):
		return "technical_reference"
	case apple2HasWord(dir, "manuals", "manual"):
		return "manual"
	case apple2HasWord(dir, "brochures", "advertisements", "ads"):
		return "insert"
	case apple2HasWord(dir, "magazines", "magazine"):
		return "magazine"
	}
	if isText {
		return "text_docs"
	}
	if apple2HasWord(dir, "books") || apple2HasWord(name, "reference") {
		return "technical_reference"
	}
	return "other"
}

func newApple2ManualRecord(base *url.URL, rel string) apple2ManualRecord {
	ext := path.Ext(rel)
	title := strings.TrimSpace(strings.TrimSuffix(path.Base(rel), ext))
	if title == "" {
		title = path.Base(rel)
	}
	if strings.Contains(title, "_") && !strings.Contains(title, " ") {
		title = strings.Join(strings.Fields(strings.ReplaceAll(title, "_", " ")), " ")
	}
	if title == "" {
		title = rel
	}
	return apple2ManualRecord{
		ID:           apple2ManualID(rel),
		Source:       "apple2_docs",
		SourceURL:    apple2SourceURL(base, rel),
		LicenseNote:  apple2ManualLicense,
		RightsStatus: "unclear",
		Platform:     apple2ManualPlatform(rel),
		Region:       "unknown",
		Title:        title,
		DocType:      apple2ManualDocType(rel),
	}
}
