package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/CraZyP-industries/resfork/internal/hfs"
)

// Matching manuals: suggest Apple II Documentation Project files whose names
// match an Apple II disk's volume name, file names, or file name on the share.

const (
	apple2DocsSuggestMax   = 5
	apple2DocsMaxImageRead = 64 << 20
	apple2DocsMinScore     = 0.6
)

var apple2DiskExts = map[string]bool{
	".dsk": true, ".po": true, ".do": true, ".2mg": true, ".nib": true, ".woz": true, ".shk": true,
}

// apple2OnlyExts are extensions used only for Apple II images.
var apple2OnlyExts = map[string]bool{".po": true, ".do": true, ".2mg": true, ".nib": true, ".woz": true}

type apple2DiskInfo struct {
	Apple2     bool
	Format     string
	VolumeName string
	Files      []string
	Names      []string // names used for matching, most important first
}

var apple2StopWords = map[string]bool{
	"the": true, "a": true, "an": true, "of": true, "and": true, "for": true, "to": true, "in": true,
	"on": true, "with": true, "by": true, "or": true, "apple": true, "ii": true, "iie": true, "iic": true,
	"iigs": true, "disk": true, "disc": true, "diskette": true, "image": true, "images": true,
	"manual": true, "manuals": true, "documentation": true, "guide": true, "pdf": true, "txt": true,
	"version": true, "ver": true, "side": true, "copy": true, "crack": true,
	"cracked": true, "edition": true, "vol": true, "volume": true, "untitled": true, "blank": true,
}

// normalizeApple2Name splits a name into lowercase words, dropping punctuation.
func normalizeApple2Name(s string) []string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Fields(b.String())
}

func apple2Tokens(s string) []string {
	var out []string
	for _, t := range normalizeApple2Name(s) {
		if !apple2StopWords[t] {
			out = append(out, t)
		}
	}
	return out
}

// apple2ModelToken reports a token that mixes letters and digits, like a800 or 65c02.
func apple2ModelToken(t string) bool {
	hasL, hasD := false, false
	for _, r := range t {
		if unicode.IsLetter(r) {
			hasL = true
		}
		if unicode.IsDigit(r) {
			hasD = true
		}
	}
	return hasL && hasD && len(t) >= 3
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func apple2TokenSimilar(a, b string) bool {
	if a == b {
		return true
	}
	short, long := min(len(a), len(b)), max(len(a), len(b))
	if short >= 5 && short*10 >= long*7 && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a)) {
		return true
	}
	n := max(len(a), len(b))
	if n < 5 {
		return false
	}
	d := levenshtein(a, b)
	return d <= 1 || (n >= 8 && d <= 2)
}

// apple2MatchScore is the fraction of the name's meaningful words found in the
// documentation path, with a bonus when those words appear together.
func apple2MatchScore(name string, docTokens []string, docJoined string) float64 {
	want := apple2Tokens(name)
	if len(want) == 0 {
		return 0
	}
	matched := 0
	model := false
	for _, w := range want {
		for _, d := range docTokens {
			if apple2TokenSimilar(w, d) {
				matched++
				if w == d && apple2ModelToken(w) {
					model = true
				}
				break
			}
		}
	}
	score := float64(matched) / float64(len(want))
	if model && score < 0.75 {
		// A shared model number such as a800 is strong evidence on its own.
		score = 0.75
	}
	joined := strings.Join(want, "")
	if len(joined) >= 4 && strings.Contains(docJoined, joined) {
		score += 0.25
		if len(joined) >= 6 && score < 0.85 {
			// The whole name appears together, e.g. PRINTSHOP in Print Shop Manual.
			score = 0.85
		}
	}
	return min(score, 1)
}

type apple2ManualSuggestion struct {
	Record    apple2ManualRecord `json:"record"`
	Score     float64            `json:"score"`
	MatchedOn string             `json:"matched_on"`
	Path      string             `json:"path"`
	Folder    string             `json:"folder"`
}

func suggestApple2Manuals(index []string, names []string, limit int) []apple2ManualSuggestion {
	type cand struct {
		apple2ManualSuggestion
		docPref int
		extra   int
	}
	var cands []cand
	for _, p := range index {
		ext := strings.ToLower(path.Ext(p))
		pref := 0
		switch ext {
		case ".pdf":
			pref = 3
		case ".txt", ".html", ".htm", ".rtf":
			pref = 2
		default:
			continue // documentation files only
		}
		if ext != ".pdf" && ext != ".txt" && apple2InSoftwareFolder(p) {
			continue // Software folders: PDF and TXT manuals only
		}
		stem := strings.TrimSuffix(p, path.Ext(p))
		base := path.Base(stem)
		// Folder names often carry the product name, so match against the whole path.
		toks := normalizeApple2Name(strings.ReplaceAll(stem, "/", " "))
		joined := strings.Join(normalizeApple2Name(base), "")
		best, bestName := 0.0, ""
		for i, n := range names {
			s := apple2MatchScore(n, toks, joined)
			if i > 0 {
				s *= 0.95 // names inside the disk count a little less than the volume or file name
			}
			if s > best {
				best, bestName = s, n
			}
		}
		if best < apple2DocsMinScore {
			continue
		}
		dir := path.Dir(p)
		if dir == "." {
			dir = ""
		}
		extra := 0
		wantSet := map[string]bool{}
		for _, n := range names {
			for _, w := range apple2Tokens(n) {
				wantSet[w] = true
			}
		}
		for _, dtok := range apple2Tokens(base) {
			hit := false
			for w := range wantSet {
				if apple2TokenSimilar(w, dtok) {
					hit = true
					break
				}
			}
			if !hit && !wantSet[dtok] {
				extra++
			}
		}
		cands = append(cands, cand{apple2ManualSuggestion{
			Record: apple2ManualRecord{Title: path.Base(p)}, Path: p, Folder: dir, Score: float64(int(best*100+0.5)) / 100, MatchedOn: bestName,
		}, pref, extra})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Score != cands[j].Score {
			return cands[i].Score > cands[j].Score
		}
		if cands[i].docPref != cands[j].docPref {
			return cands[i].docPref > cands[j].docPref
		}
		if cands[i].extra != cands[j].extra {
			return cands[i].extra < cands[j].extra
		}
		return cands[i].Path < cands[j].Path
	})
	out := []apple2ManualSuggestion{}
	seen := map[string]bool{}
	for _, c := range cands {
		key := strings.ToLower(strings.TrimSuffix(c.Record.Title, path.Ext(c.Record.Title)))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c.apple2ManualSuggestion)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func prodosNameValid(b []byte) bool {
	for i, c := range b {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9', c == '.':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return len(b) > 0
}

// prodosDirHeader reads the volume name from a ProDOS volume directory key block.
func prodosDirHeader(block []byte) (string, bool) {
	if len(block) < 0x2B {
		return "", false
	}
	st := block[4]
	n := int(st & 0x0F)
	if st>>4 != 0xF || n == 0 || !prodosNameValid(block[5:5+n]) {
		return "", false
	}
	return string(block[5 : 5+n]), true
}

func prodosEntries(block []byte, start int, entryLen, perBlock int) []string {
	var out []string
	for i := 0; i < perBlock; i++ {
		off := start + entryLen*i
		if off+entryLen > len(block) {
			break
		}
		e := block[off : off+entryLen]
		st := e[0] >> 4
		n := int(e[0] & 0x0F)
		if st == 0 || st > 0xD || n == 0 || !prodosNameValid(e[1:1+n]) {
			continue
		}
		out = append(out, string(e[1:1+n]))
	}
	return out
}

func prodosDirLayout(key []byte) (int, int) {
	entryLen, perBlock := int(key[0x23]), int(key[0x24])
	if entryLen < 0x27 || perBlock <= 0 || perBlock > 13 {
		return 0x27, 13
	}
	return entryLen, perBlock
}

// dosOrderSector maps a ProDOS-order sector position in a track to the same
// sector's position in a DOS 3.3 ordered image.
func dosOrderSector(prodosPos int) int {
	prodosToPhys := [16]int{0, 2, 4, 6, 8, 10, 12, 14, 1, 3, 5, 7, 9, 11, 13, 15}
	physToDos := [16]int{0, 7, 14, 6, 13, 5, 12, 4, 11, 3, 10, 2, 9, 1, 8, 15}
	return physToDos[prodosToPhys[prodosPos]]
}

// readProDOSBlock returns ProDOS block n from an image in ProDOS or DOS order.
// Blocks past the 5.25" area (3.5" disks, hard disks) are stored in block order.
func readProDOSBlock(img []byte, n int, dosOrder bool) []byte {
	if dosOrder && len(img) == 143360 {
		track := n / 8
		inTrack := (n % 8) * 2
		var out []byte
		for _, s := range []int{inTrack, inTrack + 1} {
			off := (track*16 + dosOrderSector(s)) * 256
			if off+256 > len(img) {
				return nil
			}
			out = append(out, img[off:off+256]...)
		}
		return out
	}
	off := n * 512
	if off+512 > len(img) {
		return nil
	}
	return img[off : off+512]
}

func readProDOSVolume(img []byte, dosOrder bool) (string, []string, bool) {
	key := readProDOSBlock(img, 2, dosOrder)
	name, ok := prodosDirHeader(key)
	if !ok {
		return "", nil, false
	}
	entryLen, perBlock := prodosDirLayout(key)
	files := prodosEntries(key, 4+entryLen, entryLen, perBlock)
	next := int(binary.LittleEndian.Uint16(key[2:4]))
	seen := map[int]bool{2: true}
	for steps := 0; next >= 2 && !seen[next] && steps < 16; steps++ {
		seen[next] = true
		b := readProDOSBlock(img, next, dosOrder)
		if len(b) < 512 {
			break
		}
		files = append(files, prodosEntries(b, 0, entryLen, perBlock)...)
		next = int(binary.LittleEndian.Uint16(b[2:4]))
	}
	return name, files, true
}

func isDOS33(img []byte) bool {
	off := 17 * 16 * 256 // VTOC at track 17 sector 0, same place in both orders
	if off+256 > len(img) {
		return false
	}
	v := img[off:]
	return v[1] == 17 && (v[2] == 15 || v[2] == 13) && v[0x27] == 122 && v[0x34] == 35
}

var apple2SystemFiles = map[string]bool{
	"PRODOS": true, "BASIC.SYSTEM": true, "QUIT.SYSTEM": true, "STARTUP": true, "LOADER.SYSTEM": true,
	"BASIC.SYSTEM ": true,
}

// inspectApple2Disk decides whether a file is an Apple II disk and reads names from it.
func inspectApple2Disk(full string) (apple2DiskInfo, error) {
	var info apple2DiskInfo
	ext := strings.ToLower(filepath.Ext(full))
	base := strings.TrimSuffix(filepath.Base(full), filepath.Ext(full))
	st, err := os.Stat(full)
	if err != nil {
		return info, err
	}
	if st.IsDir() {
		return info, fmt.Errorf("%w: path is a folder", errArchiveBadInput)
	}
	f, err := os.Open(full)
	if err != nil {
		return info, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, apple2DocsMaxImageRead))
	if err != nil {
		return info, err
	}

	img := data
	order := "" // "po", "do", "nib", or ""
	switch {
	case len(data) >= 64 && string(data[:4]) == "2IMG":
		format := binary.LittleEndian.Uint16(data[12:14])
		off := int(binary.LittleEndian.Uint32(data[24:28]))
		length := int(binary.LittleEndian.Uint32(data[28:32]))
		if off >= 64 && length > 0 && off+length <= len(data) {
			img = data[off : off+length]
		}
		switch format {
		case 0:
			order = "do"
		case 1:
			order = "po"
		default:
			order = "nib"
		}
		info.Format = "2mg"
		info.Apple2 = true
	case len(data) >= 4 && (string(data[:4]) == "WOZ1" || string(data[:4]) == "WOZ2"):
		info.Format = "woz"
		info.Apple2 = true
		order = "nib"
	case ext == ".shk" || (len(data) > 5 && string(data[:5]) == "NuFile"):
		info.Format = "shk"
		info.Apple2 = apple2DiskExts[ext]
	}

	if info.Format == "" {
		switch ext {
		case ".po":
			order = "po"
		case ".do":
			order = "do"
		case ".nib":
			order = "nib"
			info.Format = "nib"
		}
		macFS := false
		if !apple2OnlyExts[ext] && apple2DiskExts[ext] {
			if v, err := hfs.Open(full); err == nil {
				macFS = true
				v.Close()
			}
		}
		if apple2DiskExts[ext] && !macFS {
			info.Apple2 = true
		}
	}

	if info.Apple2 && order != "nib" && info.Format != "shk" {
		found := false
		if order != "do" {
			if name, files, ok := readProDOSVolume(img, false); ok {
				info.VolumeName, info.Files, found = name, files, true
			}
		}
		if !found && order != "po" {
			if name, files, ok := readProDOSVolume(img, true); ok {
				info.VolumeName, info.Files, found = name, files, true
			}
		}
		if found && info.Format == "" {
			info.Format = "prodos"
		}
		if !found && info.Format == "" && len(img) == 143360 && isDOS33(img) {
			info.Format = "dos33"
		}
	}
	if info.Format == "" && info.Apple2 {
		info.Format = strings.TrimPrefix(ext, ".")
	}

	if info.Apple2 {
		add := func(n string) {
			n = strings.TrimSpace(n)
			if n == "" || len(apple2Tokens(n)) == 0 {
				return
			}
			for _, e := range info.Names {
				if strings.EqualFold(e, n) {
					return
				}
			}
			info.Names = append(info.Names, n)
		}
		add(info.VolumeName)
		add(base)
		for i, fn := range info.Files {
			if i >= 60 {
				break
			}
			if apple2SystemFiles[strings.ToUpper(fn)] || strings.HasPrefix(strings.ToUpper(fn), "READ.ME") || strings.HasSuffix(strings.ToUpper(fn), ".SYSTEM") {
				continue
			}
			add(fn)
		}
	}
	return info, nil
}

type apple2SuggestResult struct {
	OK          bool                     `json:"ok"`
	Connector   string                   `json:"connector"`
	Path        string                   `json:"path"`
	Apple2      bool                     `json:"apple2"`
	Format      string                   `json:"format,omitempty"`
	VolumeName  string                   `json:"volume_name,omitempty"`
	MatchedFrom []string                 `json:"matched_from"`
	Suggestions []apple2ManualSuggestion `json:"suggestions"`
	Note        string                   `json:"note,omitempty"`
}

func (d *daemon) handleApple2DocsSuggest(w http.ResponseWriter, r *http.Request) {
	c, ok := findConnector(connectorApple2Docs)
	if !ok {
		apiError(w, http.StatusNotFound, fmt.Errorf("unknown archive connector %q", connectorApple2Docs))
		return
	}
	if !c.enabledIn(d.cfg) {
		apiError(w, http.StatusForbidden, connectorDisabledError(c))
		return
	}
	p, err := readParams(r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	rel := strings.TrimSpace(p.str("path"))
	if rel == "" {
		apiError(w, http.StatusBadRequest, fmt.Errorf("%w: path is required", errArchiveBadInput))
		return
	}
	full, err := d.resolve(rel)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	info, err := inspectApple2Disk(full)
	if err != nil {
		apiError(w, statusFor(err), err)
		return
	}
	out := apple2SuggestResult{
		OK: true, Connector: connectorApple2Docs, Path: d.relPath(full), Apple2: info.Apple2,
		Format: info.Format, VolumeName: info.VolumeName, MatchedFrom: info.Names,
		Suggestions: []apple2ManualSuggestion{},
	}
	if out.MatchedFrom == nil {
		out.MatchedFrom = []string{}
	}
	if !info.Apple2 {
		out.Note = "This file doesn't look like an Apple II disk image."
		writeAPIJSON(w, http.StatusOK, out)
		return
	}
	base, err := apple2DocsMirrorBase(d.cfg)
	if err != nil {
		apiError(w, archiveAPIStatus(err), err)
		return
	}
	rt, err := d.archiveRuntimeForConnector(c, false)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	index, _, err := apple2DocsIndex(r.Context(), rt, base)
	if err != nil {
		apiError(w, archiveAPIStatus(err), err)
		return
	}
	out.Suggestions = suggestApple2Manuals(index, info.Names, apple2DocsSuggestMax)
	var rights map[string][]apple2RightsFile
	if len(out.Suggestions) > 0 {
		rights = apple2RightsIndex(index)
	}
	for i := range out.Suggestions {
		rel := out.Suggestions[i].Path
		rec := newApple2ManualRecord(base, rel)
		rec.LicenseNote = apple2LicenseNoteWithRights(rel, rights)
		out.Suggestions[i].Record = rec
	}
	writeAPIJSON(w, http.StatusOK, out)
}
