package main

import (
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestWebInfoDescriptions(t *testing.T) {
	b, err := webFS.ReadFile("web/info.js")
	if err != nil {
		t.Fatal(err)
	}
	index, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(index)
	if !strings.Contains(page, "/static/app.js") {
		t.Fatal("web UI does not load app.js")
	}
	page += webScripts(t)
	if !strings.Contains(page, "/static/info.js") {
		t.Fatal("web UI does not load info.js")
	}
	rec := httptest.NewRecorder()
	(&daemon{}).routes().ServeHTTP(rec, httptest.NewRequest("GET", "/static/info.js", nil))
	if rec.Code != 200 || rec.Body.String() != string(b) {
		t.Fatalf("GET /static/info.js: status %d", rec.Code)
	}
	nl := string(rune(10))
	_, rest, ok := strings.Cut(string(b), "const INFO = {"+nl)
	if !ok {
		t.Fatal("missing info descriptions")
	}
	body, _, ok := strings.Cut(rest, nl+"};"+nl)
	if !ok {
		t.Fatal("unterminated info descriptions")
	}
	seen, ids := map[string]bool{}, map[string]bool{}
	for _, line := range strings.Split(body, nl) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if !ok || seen[key] {
			t.Fatalf("invalid or duplicate description: %q", line)
		}
		seen[key] = true
		var item struct {
			Name string
			Text string
			At   []json.RawMessage
		}
		if err := json.Unmarshal([]byte(strings.TrimSuffix(value, ",")), &item); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if item.Name == "" || item.Text == "" || len(item.At) == 0 {
			t.Errorf("%s: incomplete description", key)
		}
		for _, raw := range item.At {
			var sel string
			if json.Unmarshal(raw, &sel) == nil {
				if strings.HasPrefix(sel, "#") && !strings.ContainsAny(sel, " >.") {
					ids[sel[1:]] = true
					if !strings.Contains(page, "id="+strconv.Quote(sel[1:])) {
						t.Errorf("%s: missing element %s", key, sel)
					}
				}
			} else {
				var target struct {
					Sel  string
					Text []string
				}
				if err := json.Unmarshal(raw, &target); err != nil || target.Sel == "" || len(target.Text) == 0 {
					t.Errorf("%s: invalid target %s", key, raw)
				}
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("no descriptions found")
	}
	attrs := regexp.MustCompile(`<(?:input|select)[^>]*>`)
	attrID := regexp.MustCompile(`id=.([A-Za-z0-9]+)`)
	for _, tag := range attrs.FindAllString(page, -1) {
		if strings.Contains(tag, "type="+strconv.Quote("file")) {
			continue
		}
		if m := attrID.FindStringSubmatch(tag); m != nil && !ids[m[1]] {
			t.Errorf("field %s has no description", m[1])
		}
	}
}

// webScripts returns the UI scripts that render controls after the page loads,
// so tests can look for elements the scripts create, such as the file details.
func webScripts(t *testing.T) string {
	t.Helper()
	var sb strings.Builder
	for _, name := range []string{"web/app.js"} {
		b, err := webFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(b)
	}
	return sb.String()
}
