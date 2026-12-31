package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestApple2ManualIDDerivation(t *testing.T) {
	for rel, want := range map[string]string{
		"Software/Broderbund/Prince of Persia/Manuals/Prince of Persia - Manual.pdf": "mh-aec5d0a5-2edc-828e-93ff-05c934a896d0",
		"Books/Beneath Apple DOS.pdf": "mh-7ba79b18-cc10-8085-ae7e-2f484d14300e",
	} {
		if got := apple2ManualID(rel); got != want {
			t.Errorf("%s: id = %q, want %q", rel, got, want)
		}
	}
	parsed := parseApple2DocsIndex([]byte("\ufeff  ./Books/Beneath Apple DOS.pdf  \r\n"))
	if len(parsed) != 1 || parsed[0] != "Books/Beneath Apple DOS.pdf" {
		t.Fatalf("parsed index = %#v", parsed)
	}
}

func TestApple2SoftwareManualSuggestions(t *testing.T) {
	index := parseApple2DocsIndex([]byte(strings.Join([]string{
		"Software/AppleWorks/AppleWorks Manual.pdf",
		"Software/AppleWorks/AppleWorks Readme.TXT",
		"Software/AppleWorks/AppleWorks.html",
		"Software/AppleWorks/AppleWorks.htm",
		"Software/AppleWorks/AppleWorks.rtf",
		"Software/AppleWorks/AppleWorks.dsk",
		"Software/AppleWorks/AppleWorks.po",
		"Software/AppleWorks/AppleWorks.zip",
		"Software/AppleWorks/AppleWorks.shk",
		"Software/AppleWorks/AppleWorks.bin",
		"Software/AppleWorks/AppleWorks",
		"Computers/Apple IIe/Software/AppleWorks.rtf",
		"Computers/Apple IIe/Documentation/AppleWorks Guide.html",
	}, "\n")))
	got := suggestApple2Manuals(index, []string{"AppleWorks"}, 20)
	var paths []string
	for _, s := range got {
		paths = append(paths, s.Path)
	}
	sort.Strings(paths)
	want := []string{
		"Computers/Apple IIe/Documentation/AppleWorks Guide.html",
		"Software/AppleWorks/AppleWorks Manual.pdf",
		"Software/AppleWorks/AppleWorks Readme.TXT",
	}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("software suggestions = %v, want %v", paths, want)
	}
}

func TestApple2ManualLicenseNotes(t *testing.T) {
	index := parseApple2DocsIndex([]byte(strings.Join([]string{
		"Books/Beneath Apple DOS.pdf",
		"Books/Monitor Peeled.pdf",
		"Books/Monitor Peeled - Authorization.txt",
		"Software/AppleWorks/AppleWorks Manual.pdf",
		"Software/AppleWorks/permission.jpg",
		"Software/AppleWorks/Authorization.txt",
		"Software/AppleWorks/Permission.dsk",
		"Software/AppleWorks/Child/AppleWorks Child.pdf",
		"Software/Gamma/Gamma Manual.pdf",
		"Software/authorization.txt",
		"Root Manual.pdf",
	}, "\n")))
	rights := apple2RightsIndex(index)
	const base = "Apple II Documentation Project; credit the project and the original rights holder. Rights unclear unless this file has a license or permission note."
	for rel, want := range map[string]string{
		"Books/Beneath Apple DOS.pdf":                    base,
		"Books/Monitor Peeled.pdf":                       base + " See Monitor Peeled - Authorization.txt",
		"Books/Monitor Peeled - Authorization.txt":       base,
		"Software/AppleWorks/AppleWorks Manual.pdf":      base + " See Authorization.txt. See permission.jpg",
		"Software/AppleWorks/Child/AppleWorks Child.pdf": base,
		"Software/Gamma/Gamma Manual.pdf":                base,
		"Root Manual.pdf":                                base,
	} {
		if got := apple2LicenseNoteWithRights(rel, rights); got != want {
			t.Errorf("%s: license_note = %q, want %q", rel, got, want)
		}
	}
}

func TestApple2DocsSuggestAuthorization(t *testing.T) {
	sv := loadManualsSchema(t)
	f := &apple2DocsFake{index: "Software/Print Shop/Print Shop Manual.pdf\nSoftware/Print Shop/Permission.txt\n"}
	srv := startApple2DocsFake(t, f)
	d := apple2DocsDaemon(t, srv, true)
	if err := os.WriteFile(filepath.Join(d.root, "Print.po"), makeProDOSImage("PRINTSHOP", nil), 0o644); err != nil {
		t.Fatal(err)
	}
	w := doArchiveReq(d.routes(), "GET", "/api/archive/apple2-docs/suggest?path=Print.po", "", "", nil)
	if w.Code != 200 {
		t.Fatalf("suggest: %d %s", w.Code, w.Body.String())
	}
	var res apple2SuggestResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Suggestions) == 0 {
		t.Fatal("no suggestions")
	}
	var raw struct {
		Suggestions []map[string]any `json:"suggestions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, s := range raw.Suggestions {
		if err := sv.validate(map[string]any{"$ref": "#/$defs/record"}, s["record"], "record"); err != nil {
			t.Error(err)
		}
	}
	rec := res.Suggestions[0].Record
	if rec.Title != "Print Shop Manual" || rec.LicenseNote != apple2ManualLicense+" See Permission.txt" || rec.RightsStatus != "unclear" {
		t.Errorf("unexpected record: %+v", rec)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, req := range f.requests {
		if req != "/robots.txt" && req != "/docs/index.txt" {
			t.Errorf("suggestion fetched more than the index: %s", req)
		}
	}
}
