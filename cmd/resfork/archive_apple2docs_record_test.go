package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

type manualsSchemaValidator struct {
	root map[string]any
}

func loadManualsSchema(t *testing.T) *manualsSchemaValidator {
	t.Helper()
	data, err := os.ReadFile("testdata/manuals-hub-index.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	return &manualsSchemaValidator{root: root}
}

func schemaTypeMatches(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		n, ok := v.(float64)
		return ok && n == float64(int64(n))
	}
	return false
}

// validate checks the JSON Schema keywords used by the BookletVault schema.
// Unsupported keywords fail the test rather than being silently ignored.
func (sv *manualsSchemaValidator) validate(schema any, v any, loc string) error {
	if b, ok := schema.(bool); ok {
		if b {
			return nil
		}
		return fmt.Errorf("%s: not allowed", loc)
	}
	s, ok := schema.(map[string]any)
	if !ok {
		return fmt.Errorf("%s: invalid schema", loc)
	}
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%s: %s", loc, fmt.Sprintf(format, args...))
	}
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		arg := s[k]
		switch k {
		case "$schema", "$defs", "title", "description":
		case "$ref":
			ref := arg.(string)
			if !strings.HasPrefix(ref, "#/$defs/") {
				return fail("unsupported reference %q", ref)
			}
			target, ok := sv.root["$defs"].(map[string]any)[strings.TrimPrefix(ref, "#/$defs/")]
			if !ok {
				return fail("missing reference %q", ref)
			}
			if err := sv.validate(target, v, loc); err != nil {
				return err
			}
		case "type":
			var types []string
			switch t := arg.(type) {
			case string:
				types = []string{t}
			case []any:
				for _, x := range t {
					types = append(types, x.(string))
				}
			}
			match := false
			for _, t := range types {
				match = match || schemaTypeMatches(t, v)
			}
			if !match {
				return fail("expected %v, got %#v", arg, v)
			}
		case "enum":
			match := false
			for _, x := range arg.([]any) {
				match = match || reflect.DeepEqual(x, v)
			}
			if !match {
				return fail("%#v is not an allowed value", v)
			}
		case "const":
			if !reflect.DeepEqual(arg, v) {
				return fail("expected %#v, got %#v", arg, v)
			}
		case "allOf":
			for _, sub := range arg.([]any) {
				if err := sv.validate(sub, v, loc); err != nil {
					return err
				}
			}
		case "anyOf":
			match := false
			for _, sub := range arg.([]any) {
				if sv.validate(sub, v, loc) == nil {
					match = true
				}
			}
			if !match {
				return fail("%#v matches none of the alternatives", v)
			}
		case "not":
			if sv.validate(arg, v, loc) == nil {
				return fail("%#v matches a forbidden schema", v)
			}
		case "if":
			branch := "else"
			if sv.validate(arg, v, loc) == nil {
				branch = "then"
			}
			if sub, ok := s[branch]; ok {
				if err := sv.validate(sub, v, loc); err != nil {
					return err
				}
			}
		case "then", "else":
			// Applied by "if".
		case "required":
			if obj, ok := v.(map[string]any); ok {
				for _, r := range arg.([]any) {
					if _, ok := obj[r.(string)]; !ok {
						return fail("missing required field %q", r)
					}
				}
			}
		case "properties":
			if obj, ok := v.(map[string]any); ok {
				for name, sub := range arg.(map[string]any) {
					if val, ok := obj[name]; ok {
						if err := sv.validate(sub, val, loc+"."+name); err != nil {
							return err
						}
					}
				}
			}
		case "additionalProperties":
			if obj, ok := v.(map[string]any); ok {
				props, _ := s["properties"].(map[string]any)
				for name, val := range obj {
					if _, ok := props[name]; !ok {
						if err := sv.validate(arg, val, loc+"."+name); err != nil {
							return err
						}
					}
				}
			}
		case "items":
			if arr, ok := v.([]any); ok {
				for i, val := range arr {
					if err := sv.validate(arg, val, fmt.Sprintf("%s[%d]", loc, i)); err != nil {
						return err
					}
				}
			}
		case "pattern":
			if str, ok := v.(string); ok {
				if !regexp.MustCompile(arg.(string)).MatchString(str) {
					return fail("%q doesn't match %s", str, arg)
				}
			}
		case "minLength":
			if str, ok := v.(string); ok && float64(utf8.RuneCountInString(str)) < arg.(float64) {
				return fail("string is too short")
			}
		case "minimum":
			if n, ok := v.(float64); ok && n < arg.(float64) {
				return fail("number is too small")
			}
		case "format":
			if str, ok := v.(string); ok && arg == "uri" {
				u, err := url.Parse(str)
				if err != nil || !u.IsAbs() {
					return fail("%q is not an absolute URI", str)
				}
			} else if arg != "uri" {
				return fail("unsupported format %v", arg)
			}
		default:
			return fail("unsupported schema keyword %q", k)
		}
	}
	return nil
}

func TestApple2DocsSuggestionsMatchManualsSchema(t *testing.T) {
	sv := loadManualsSchema(t)
	f := &apple2DocsFake{robots: "User-agent: *\nAllow: /\n"}
	srv := startApple2DocsFake(t, f)
	d := apple2DocsDaemon(t, srv, true)
	if err := os.WriteFile(filepath.Join(d.root, "Prince.po"), makeProDOSImage("PRINCE", []string{"PRINTSHOP"}), 0o644); err != nil {
		t.Fatal(err)
	}
	h := d.routes()

	fetch := func() []map[string]any {
		t.Helper()
		w := doArchiveReq(h, "GET", "/api/archive/apple2-docs/suggest?path=Prince.po", "", "", nil)
		if w.Code != 200 {
			t.Fatalf("suggest: %d %s", w.Code, w.Body.String())
		}
		var res struct {
			Suggestions []map[string]any `json:"suggestions"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if len(res.Suggestions) == 0 {
			t.Fatal("no suggestions")
		}
		return res.Suggestions
	}
	suggestions := fetch()
	recordSchema := map[string]any{"$ref": "#/$defs/record"}

	var records []any
	ids := map[string]bool{}
	for _, outer := range suggestions {
		keys := make([]string, 0, len(outer))
		for k := range outer {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if want := []string{"folder", "matched_on", "path", "record", "score"}; !reflect.DeepEqual(keys, want) {
			t.Errorf("suggestion fields = %v, want %v", keys, want)
		}
		if _, ok := outer["score"].(float64); !ok {
			t.Errorf("score missing: %v", outer)
		}
		if matched, _ := outer["matched_on"].(string); matched == "" {
			t.Errorf("matched_on missing: %v", outer)
		}
		rel, _ := outer["path"].(string)
		if rel == "" {
			t.Errorf("path missing: %v", outer)
			continue
		}
		wantFolder := path.Dir(rel)
		if wantFolder == "." {
			wantFolder = ""
		}
		if outer["folder"] != wantFolder {
			t.Errorf("folder = %v, want %q", outer["folder"], wantFolder)
		}
		s, ok := outer["record"].(map[string]any)
		if !ok {
			t.Fatalf("record missing: %v", outer)
		}
		if err := sv.validate(recordSchema, outer["record"], "suggestion.record"); err != nil {
			t.Errorf("%v", err)
		}
		if s["source"] != "apple2_docs" || s["platform"] != "apple2" {
			t.Errorf("unexpected source or platform: %v", s)
		}
		if s["license_note"] != apple2ManualLicense || s["rights_status"] != "unclear" {
			t.Errorf("unexpected rights: %v", s)
		}
		segs := strings.Split(rel, "/")
		for i := range segs {
			segs[i] = url.PathEscape(segs[i])
		}
		if want := srv.URL + "/docs/" + strings.Join(segs, "/"); s["source_url"] != want {
			t.Errorf("source_url = %v, want %s", s["source_url"], want)
		}
		id, _ := s["id"].(string)
		if ids[id] {
			t.Errorf("duplicate id %q", id)
		}
		ids[id] = true
		records = append(records, s)
	}
	shard := map[string]any{"schema_version": float64(1), "platform": "apple2", "records": records}
	if err := sv.validate(sv.root, shard, "shard"); err != nil {
		t.Error(err)
	}
	for _, outer := range fetch() {
		rec, ok := outer["record"].(map[string]any)
		if !ok {
			t.Fatalf("record missing: %v", outer)
		}
		if id, _ := rec["id"].(string); !ids[id] {
			t.Errorf("id changed between requests: %q", id)
		}
	}

	// Make sure the validator rejects invalid records.
	bad := cloneManualRecord(t, records[0].(map[string]any))
	bad["source"] = "a2docproject"
	if sv.validate(recordSchema, bad, "bad") == nil {
		t.Error("invalid source accepted")
	}
	bad = cloneManualRecord(t, records[0].(map[string]any))
	delete(bad, "license_note")
	if sv.validate(recordSchema, bad, "bad") == nil {
		t.Error("missing required field accepted")
	}
	bad = cloneManualRecord(t, records[0].(map[string]any))
	bad["unexpected"] = true
	if sv.validate(recordSchema, bad, "bad") == nil {
		t.Error("unexpected field accepted")
	}
}

func cloneManualRecord(t *testing.T, in map[string]any) map[string]any {
	t.Helper()
	out := map[string]any{}
	for k, v := range in {
		out[k] = v
	}
	return out
}

func TestApple2ManualRecordMetadata(t *testing.T) {
	sv := loadManualsSchema(t)
	base, err := url.Parse("https://user:pass@example.org/Apple%20II%20Documentation%20Project/")
	if err != nil {
		t.Fatal(err)
	}
	check := func(rec apple2ManualRecord) {
		t.Helper()
		data, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(data, &v); err != nil {
			t.Fatal(err)
		}
		if err := sv.validate(map[string]any{"$ref": "#/$defs/record"}, v, rec.SourceURL); err != nil {
			t.Error(err)
		}
	}
	for _, tc := range []struct {
		rel, title, docType, platform string
	}{
		{"Software/Games/Print Shop/Manuals/Print Shop Manual.pdf", "Print Shop Manual", "manual", "apple2"},
		{"Chips/IWM/Photos/test.txt", "test", "text_docs", "apple2"},
		{"Chips/IWM/Datasheets/iwm_spec.pdf", "iwm spec", "technical_reference", "apple2"},
		{"Peripherals/A800/Schematics/vista_a800_schem.pdf", "vista a800 schem", "technical_reference", "apple2"},
		{"Software/AppleWorks/Documentation/AppleWorks Quick Reference Card.pdf", "AppleWorks Quick Reference Card", "insert", "apple2"},
		{"Computers/Apple III/Manuals/Apple III Guide.pdf", "Apple III Guide", "manual", "apple3"},
		{"Magazines/Call Apple.pdf", "Call Apple", "magazine", "apple2"},
		{"Books/Beneath Apple DOS.pdf", "Beneath Apple DOS", "technical_reference", "apple2"},
		{"Books/Beneath Apple ProDOS.txt", "Beneath Apple ProDOS", "technical_reference", "apple2"},
		{"Reference/Beneath Apple DOS.pdf", "Beneath Apple DOS", "technical_reference", "apple2"},
		{"Books/General Books/Growing Up in California.pdf", "Growing Up in California", "magazine", "apple2"},
		{"Books/History of Computing.pdf", "History of Computing", "magazine", "apple2"},
		{"Books/Non-Technical Books/A Story.txt", "A Story", "magazine", "apple2"},
		{"Magazines/Monthly Technical Reference.pdf", "Monthly Technical Reference", "magazine", "apple2"},
		{"Companies/Apple/Documentation/Contact User Group Newsletter/Contact 1.pdf", "Contact 1", "magazine", "apple2"},
	} {
		rec := newApple2ManualRecord(base, tc.rel)
		check(rec)
		if rec.Title != tc.title || rec.DocType != tc.docType || rec.Platform != tc.platform {
			t.Errorf("%s: got title=%q doc_type=%q platform=%q", tc.rel, rec.Title, rec.DocType, rec.Platform)
		}
		if rec.RightsStatus != "unclear" || rec.Region != "unknown" {
			t.Errorf("%s: unknown rights or region should stay unknown: %+v", tc.rel, rec)
		}
	}

	rel := "Software/Bits & Pieces/Café #2? 100%.pdf"
	rec := newApple2ManualRecord(base, rel)
	check(rec)
	want := "https://example.org/Apple%20II%20Documentation%20Project/Software/Bits%20&%20Pieces/Caf%C3%A9%20%232%3F%20100%25.pdf"
	if rec.SourceURL != want {
		t.Errorf("source_url = %q, want %q", rec.SourceURL, want)
	}
	u, err := url.Parse(rec.SourceURL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/Apple II Documentation Project/"+rel {
		t.Errorf("decoded path = %q", u.Path)
	}
	other, _ := url.Parse("https://mirror.example.net/docs/")
	if id := newApple2ManualRecord(other, rel).ID; id != rec.ID {
		t.Errorf("id changed with mirror: %q != %q", id, rec.ID)
	}
}
