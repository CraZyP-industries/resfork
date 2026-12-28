package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type lookupResult struct {
	TotalMatches int `json:"total_matches"`
	Returned     int `json:"returned"`
	Entries      []struct {
		Type       string   `json:"type"`
		Creator    string   `json:"creator"`
		Extensions []string `json:"extensions"`
	} `json:"entries"`
}

func lookupJSONOut(t *testing.T, args ...string) lookupResult {
	t.Helper()
	out := mustCLI(t, append([]string{"lookup"}, args...)...)
	var res lookupResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("bad json %q: %v", out, err)
	}
	return res
}

func TestLookupCLI(t *testing.T) {
	res := lookupJSONOut(t, "--creator", "BOBO", "--json")
	if res.TotalMatches == 0 || res.Returned != 25 && res.TotalMatches > 25 {
		t.Fatalf("BOBO: %+v", res)
	}
	if res.TotalMatches > 25 && res.Returned != 25 {
		t.Fatalf("default limit not applied: returned %d of %d", res.Returned, res.TotalMatches)
	}
	for _, e := range res.Entries {
		if e.Creator != "BOBO" {
			t.Errorf("creator %q", e.Creator)
		}
	}

	res = lookupJSONOut(t, "--creator", "CARO", "--limit", "0", "--json")
	if res.TotalMatches == 0 || res.Returned != res.TotalMatches {
		t.Fatalf("CARO all: returned %d of %d", res.Returned, res.TotalMatches)
	}
	for _, e := range res.Entries {
		if e.Creator != "CARO" {
			t.Errorf("creator %q", e.Creator)
		}
	}

	res = lookupJSONOut(t, "--type", "SIT!", "--json")
	if res.TotalMatches == 0 {
		t.Fatal("type SIT! found nothing")
	}
	for _, e := range res.Entries {
		if e.Type != "SIT!" {
			t.Errorf("type %q", e.Type)
		}
	}

	res = lookupJSONOut(t, "--ext", "cwk", "--json")
	if res.TotalMatches == 0 {
		t.Fatal("ext cwk found nothing")
	}

	res = lookupJSONOut(t, "Marathon", "--json")
	if res.TotalMatches == 0 || res.Returned > 25 {
		t.Fatalf("Marathon: returned %d of %d", res.Returned, res.TotalMatches)
	}

	res = lookupJSONOut(t, "--query", "marathon", "--limit", "3", "--json")
	if res.Returned != 3 || res.TotalMatches < 3 {
		t.Fatalf("limit 3: returned %d of %d", res.Returned, res.TotalMatches)
	}

	res = lookupJSONOut(t, "--group", "games", "--limit", "2", "--json")
	if res.TotalMatches == 0 || res.Returned != 2 {
		t.Fatalf("group: returned %d of %d", res.Returned, res.TotalMatches)
	}

	// Human output.
	out := mustCLI(t, "lookup", "--creator", "BOBO", "--limit", "2")
	if !strings.Contains(out, "TYPE") || !strings.Contains(out, "'BOBO'") {
		t.Fatalf("human output: %s", out)
	}

	// Case sensitivity.
	res = lookupJSONOut(t, "--creator", "bobo", "--json")
	if res.TotalMatches != 0 {
		t.Fatalf("lowercase bobo matched: %d", res.TotalMatches)
	}
	res = lookupJSONOut(t, "--creator", "bobo", "--ignore-case", "--json")
	if res.TotalMatches == 0 {
		t.Fatal("ignore-case bobo found nothing")
	}

	if code, _, _ := cli(t, "lookup"); code != 1 {
		t.Fatalf("lookup with no filter: exit %d, want 1", code)
	}
	if code, _, _ := cli(t, "lookup", "--limit", "-1", "Marathon"); code != 1 {
		t.Fatalf("negative limit: exit %d, want 1", code)
	}
	help := mustCLI(t, "help")
	if !strings.Contains(help, "lookup") {
		t.Fatal("help does not list lookup")
	}
}

func TestFixTCUsesDefaultRules(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "letter.cwk")
	if err := os.WriteFile(p, []byte("clarisworks"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustCLI(t, "fix-tc", p)
	if j := inspectOne(t, p); j.Type != "CWWP" || j.Creator != "BOBO" {
		t.Fatalf("default .cwk rule: %+v", j)
	}
	sx := filepath.Join(dir, "archive.dat")
	if err := os.WriteFile(sx, append([]byte("StuffIt!"), make([]byte, 16)...), 0o644); err != nil {
		t.Fatal(err)
	}
	mustCLI(t, "fix-tc", sx)
	if j := inspectOne(t, sx); j.Type != "SITX" || j.Creator != "SIT!" {
		t.Fatalf("default StuffIt X rule: %+v", j)
	}

	// --rules still overrides the embedded defaults.
	rules := filepath.Join(dir, "rules.json")
	os.WriteFile(rules, []byte(`{"rules":[{"extensions":[".cwk"],"type":"ZZZZ","creator":"CUST"}]}`), 0o644)
	q := filepath.Join(dir, "other.cwk")
	os.WriteFile(q, []byte("x"), 0o644)
	mustCLI(t, "fix-tc", "--rules", rules, q)
	if j := inspectOne(t, q); j.Type != "ZZZZ" || j.Creator != "CUST" {
		t.Fatalf("custom override: %+v", j)
	}
}
