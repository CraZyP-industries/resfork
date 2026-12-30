package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHFSAPIRefusesExistingOutputs(t *testing.T) {
	ts, root, _ := hfsAPIServer(t)
	var got map[string]any
	if st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "synth.hfs", "backend": "appledouble"}, &got); st != 200 {
		t.Fatalf("first extract status %d: %v", st, got)
	}
	out := filepath.Join(root, "synth-extracted")
	marker := filepath.Join(out, "keep-marker")
	if err := os.WriteFile(marker, []byte("marker"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Put a file where an extracted file would go by extracting once, then
	// changing one extracted file and extracting again.
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var victim string
	for _, e := range entries {
		if !e.IsDir() && e.Name()[0] != '.' {
			victim = filepath.Join(out, e.Name())
			break
		}
	}
	if victim == "" {
		t.Fatal("no extracted file found")
	}
	if err := os.WriteFile(victim, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = nil
	st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "synth.hfs", "backend": "appledouble"}, &got)
	if st != 409 {
		t.Fatalf("second extract status %d, want 409: %v", st, got)
	}
	b, _ := os.ReadFile(victim)
	if string(b) != "keep me" {
		t.Fatalf("extracted file replaced: %q", b)
	}
	if st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "synth.hfs", "backend": "appledouble", "overwrite": true}, &got); st != 200 {
		t.Fatalf("overwrite extract status %d: %v", st, got)
	}
	b, _ = os.ReadFile(victim)
	if string(b) == "keep me" {
		t.Fatal("overwrite did not replace extracted file")
	}
}
