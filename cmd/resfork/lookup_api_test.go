package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

func lookupServer(t *testing.T) *httptest.Server {
	t.Helper()
	d := &daemon{}
	ts := httptest.NewServer(d.routes())
	t.Cleanup(ts.Close)
	return ts
}

func TestAPILookup(t *testing.T) {
	ts := lookupServer(t)

	t.Run("query", func(t *testing.T) {
		var got lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?q=Marathon", &got); st != 200 {
			t.Fatalf("status %d", st)
		}
		_, total, err := typecreator.Lookup(typecreator.LookupOptions{Query: "Marathon", Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		if got.TotalMatches != total || total == 0 {
			t.Fatalf("total_matches = %d, want %d", got.TotalMatches, total)
		}
		if got.Returned != len(got.Entries) || got.Returned > 50 {
			t.Fatalf("returned %d, entries %d", got.Returned, len(got.Entries))
		}
		found := false
		for _, e := range got.Entries {
			if e.App == "Marathon" || strings.Contains(e.Description, "Marathon") {
				found = true
			}
		}
		if !found {
			t.Fatalf("Marathon not in results: %+v", got.Entries)
		}
		var alias lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?query=Marathon", &alias); st != 200 || alias.TotalMatches != total {
			t.Fatalf("query alias status %d total %d", st, alias.TotalMatches)
		}
	})

	t.Run("exact type and creator", func(t *testing.T) {
		var got lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?type=SIT%21&creator=SIT%21", &got); st != 200 {
			t.Fatalf("status %d", st)
		}
		if got.TotalMatches == 0 {
			t.Fatal("expected SIT!/SIT! matches")
		}
		for _, e := range got.Entries {
			if e.Type != "SIT!" || e.Creator != "SIT!" {
				t.Fatalf("unexpected entry %q/%q", e.Type, e.Creator)
			}
		}
		var lower lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?type=sit%21&creator=sit%21", &lower); st != 200 {
			t.Fatalf("status %d", st)
		}
		var ci lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?type=sit%21&creator=sit%21&ignore_case=1", &ci); st != 200 || ci.TotalMatches != got.TotalMatches {
			t.Fatalf("ignore_case status %d total %d, want %d", st, ci.TotalMatches, got.TotalMatches)
		}
		if lower.TotalMatches >= got.TotalMatches && lower.TotalMatches != 0 {
			// Case-sensitive by default: lowercase should not return the same set unless the catalog stores lowercase.
			for _, e := range lower.Entries {
				if e.Type != "sit!" || e.Creator != "sit!" {
					t.Fatalf("case-sensitive lookup returned %q/%q", e.Type, e.Creator)
				}
			}
		}
		var creator lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?creator=BOBO", &creator); st != 200 || creator.TotalMatches == 0 {
			t.Fatalf("creator BOBO status %d total %d", st, creator.TotalMatches)
		}
		for _, e := range creator.Entries {
			if e.Creator != "BOBO" {
				t.Fatalf("creator filter returned %q", e.Creator)
			}
		}
	})

	t.Run("ext and group", func(t *testing.T) {
		var got lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?ext=sit", &got); st != 200 || got.TotalMatches == 0 {
			t.Fatalf("ext status %d total %d", st, got.TotalMatches)
		}
		var dotted lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?ext=.SIT", &dotted); st != 200 || dotted.TotalMatches != got.TotalMatches {
			t.Fatalf("dotted ext status %d total %d, want %d", st, dotted.TotalMatches, got.TotalMatches)
		}
		for _, e := range got.Entries {
			ok := false
			for _, x := range e.Extensions {
				if strings.EqualFold(x, ".sit") {
					ok = true
				}
			}
			if !ok {
				t.Fatalf("entry without .sit: %+v", e)
			}
		}
		var grp lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?group=fonts&limit=10", &grp); st != 200 || grp.TotalMatches == 0 || grp.Returned > 10 {
			t.Fatalf("group status %d total %d returned %d", st, grp.TotalMatches, grp.Returned)
		}
	})

	t.Run("limit", func(t *testing.T) {
		var def lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup", &def); st != 200 {
			t.Fatalf("status %d", st)
		}
		if def.TotalMatches < 18000 || def.Returned != 50 {
			t.Fatalf("default limit: total %d returned %d", def.TotalMatches, def.Returned)
		}
		var zero lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?limit=0", &zero); st != 200 || zero.Returned != 500 {
			t.Fatalf("limit=0 status %d returned %d, want 500", st, zero.Returned)
		}
		var big lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?limit=5000", &big); st != 200 || big.Returned != 500 {
			t.Fatalf("limit=5000 status %d returned %d, want 500", st, big.Returned)
		}
		var five lookupJSON
		if st := getJSON(t, ts.URL+"/api/lookup?q=Marathon&limit=5", &five); st != 200 || five.Returned != 5 || five.TotalMatches <= 5 {
			t.Fatalf("limit=5 status %d returned %d total %d", st, five.Returned, five.TotalMatches)
		}
		for _, bad := range []string{"abc", "-1", "1.5"} {
			var e map[string]any
			if st := getJSON(t, ts.URL+"/api/lookup?limit="+bad, &e); st != 400 {
				t.Fatalf("limit=%s status %d, want 400", bad, st)
			}
		}
	})

	t.Run("wrong method", func(t *testing.T) {
		resp, err := http.Post(ts.URL+"/api/lookup?q=Marathon", "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("POST status %d, want 405", resp.StatusCode)
		}
		if allow := resp.Header.Get("Allow"); allow != "GET" {
			t.Fatalf("Allow = %q", allow)
		}
	})

	t.Run("index has lookup tab", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		body := string(b) + webScripts(t)
		if resp.StatusCode != 200 {
			t.Fatalf("index status %d", resp.StatusCode)
		}
		for _, want := range []string{`data-tab="lookup"`, `id="tab-lookup"`, "/api/lookup", "Use for open file"} {
			if !strings.Contains(body, want) {
				t.Fatalf("index missing %s", want)
			}
		}
		if strings.Contains(body, "http://") || strings.Contains(body, "https://") {
			t.Fatal("UI references an external URL")
		}
	})
}
