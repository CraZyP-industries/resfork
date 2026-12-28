package typecreator

import (
	"encoding/hex"
	"testing"
)

func TestDefaultRulesLoaded(t *testing.T) {
	rules, err := DefaultRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 384 {
		t.Fatalf("default rules: got %d, want 384", len(rules))
	}
	magic, ext := 0, 0
	exts := map[string]bool{}
	for _, r := range rules {
		if r.Magic != "" || r.MagicHex != "" {
			magic++
		} else {
			ext++
		}
		for _, e := range r.Extensions {
			exts[e] = true
		}
	}
	if magic != 21 || ext != 363 || len(exts) != 376 {
		t.Fatalf("magic %d ext %d extensions %d; want 21, 363, 376", magic, ext, len(exts))
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDefaultRuleMatches(t *testing.T) {
	d := New()
	cases := []struct {
		name, file string
		data       []byte
		typ, cre   string
		by         string
	}{
		{"stuffit x", "a.sitx", mustHex(t, "5374756666497421"), "SITX", "SIT!", "magic"},
		{"stuffit x alt", "a", mustHex(t, "537475666649743f"), "SITX", "SIT!", "magic"},
		{"diskdoubler", "a.dd", mustHex(t, "abcd0054"), "DDAR", "DDAP", "magic"},
		{"psd", "a.psd", []byte("8BPS"), "8BPS", "8BIM", "magic"},
		{"midi", "a.mid", []byte("MThd"), "Midi", "TVOD", "magic"},
		{"gzip", "a.gz", mustHex(t, "1f8b0800"), "Gzip", "Gzip", "magic"},
		{"zip", "a.zip", []byte("PK\x03\x04"), "ZIP ", "ZIP ", "magic"},
		{"cwk", "Letter.cwk", nil, "CWWP", "BOBO", "extension"},
		{"fp3", "db.fp3", nil, "FMPR", "FMPR", "extension"},
		{"wps", "doc.WPS", nil, "AWWP", "MSWK", "extension"},
		{"dir", "movie.dir", nil, "MV93", "MD93", "extension"},
		{"p65", "page.p65", nil, "AB65", "AD65", "extension"},
		{"scpt", "script.scpt", nil, "osas", "ToyS", "extension"},
		{"sgi", "image.sgi", nil, "SGI ", "GKON", "extension"},
	}
	for _, c := range cases {
		m, ok := d.Detect(c.file, c.data)
		if !ok {
			t.Errorf("%s: no match", c.name)
			continue
		}
		if m.Type != c.typ || m.Creator != c.cre || m.By != c.by {
			t.Errorf("%s: got %q/%q by %s, want %q/%q by %s", c.name, m.Type, m.Creator, m.By, c.typ, c.cre, c.by)
		}
	}
}

func TestCustomRulesStillOverrideDefaults(t *testing.T) {
	d := New()
	d.AddCustom([]Rule{{Name: "mine", Extensions: []string{".cwk"}, Type: "ZZZZ", Creator: "CUST"}})
	m, ok := d.Detect("a.cwk", nil)
	if !ok || m.Type != "ZZZZ" || m.Creator != "CUST" || m.Rule != "mine" {
		t.Fatalf("custom override: %+v %v", m, ok)
	}
}

func TestCatalogLoaded(t *testing.T) {
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Entries) != 18984 {
		t.Fatalf("catalog entries: got %d, want 18984", len(c.Entries))
	}
}

func TestLookupCodes(t *testing.T) {
	for _, tc := range []struct {
		opts LookupOptions
		min  int
	}{
		{LookupOptions{Creator: "BOBO"}, 1},
		{LookupOptions{Creator: "CARO"}, 1},
		{LookupOptions{Type: "SIT!"}, 1},
	} {
		got, total, err := Lookup(tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		if total < tc.min || len(got) == 0 {
			t.Fatalf("%+v: no matches", tc.opts)
		}
		for _, e := range got {
			if tc.opts.Creator != "" && e.Creator != tc.opts.Creator {
				t.Errorf("creator %q != %q", e.Creator, tc.opts.Creator)
			}
			if tc.opts.Type != "" && e.Type != tc.opts.Type {
				t.Errorf("type %q != %q", e.Type, tc.opts.Type)
			}
		}
	}
	// Case-sensitive by default.
	sens, sensTotal, err := Lookup(LookupOptions{Creator: "bobo"})
	if err != nil {
		t.Fatal(err)
	}
	ins, insTotal, err := Lookup(LookupOptions{Creator: "bobo", IgnoreCase: true})
	if err != nil {
		t.Fatal(err)
	}
	if sensTotal != 0 || len(sens) != 0 {
		t.Fatalf("lowercase bobo matched case-sensitively: %d", sensTotal)
	}
	if insTotal == 0 || len(ins) == 0 {
		t.Fatal("ignore-case bobo found nothing")
	}
}

func TestLookupExtQueryGroupLimit(t *testing.T) {
	for _, ext := range []string{"cwk", ".cwk", ".CWK"} {
		got, total, err := Lookup(LookupOptions{Ext: ext, Limit: 0})
		if err != nil {
			t.Fatal(err)
		}
		if total == 0 {
			t.Fatalf("ext %q: no matches", ext)
		}
		for _, e := range got {
			found := false
			for _, x := range e.Extensions {
				if x == ".cwk" {
					found = true
				}
			}
			if !found {
				t.Errorf("ext %q matched entry without .cwk: %+v", ext, e)
			}
		}
	}
	got, total, err := Lookup(LookupOptions{Query: "Marathon"})
	if err != nil {
		t.Fatal(err)
	}
	if total == 0 || len(got) != total {
		t.Fatalf("limit 0 (unset): returned %d of %d", len(got), total)
	}
	all, allTotal, err := Lookup(LookupOptions{Query: "marathon", Limit: 0})
	if err != nil {
		t.Fatal(err)
	}
	if allTotal != total || len(all) != total {
		t.Fatalf("limit 0: returned %d of %d, want %d", len(all), allTotal, total)
	}
	five, _, err := Lookup(LookupOptions{Query: "Marathon", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(five) != 5 {
		t.Fatalf("limit 5 returned %d", len(five))
	}
	_, gTotal, err := Lookup(LookupOptions{Group: "games", Limit: 0})
	if err != nil {
		t.Fatal(err)
	}
	if gTotal == 0 {
		t.Fatal("group games found nothing")
	}
	if _, _, err := Lookup(LookupOptions{Limit: -1}); err == nil {
		t.Fatal("negative limit accepted")
	}
	// Filters combine with AND.
	both, bothTotal, err := Lookup(LookupOptions{Creator: "BOBO", Ext: ".cwk", Limit: 0})
	if err != nil {
		t.Fatal(err)
	}
	if bothTotal == 0 {
		t.Fatal("BOBO + .cwk found nothing")
	}
	for _, e := range both {
		if e.Creator != "BOBO" {
			t.Errorf("AND filter leaked creator %q", e.Creator)
		}
	}
}
