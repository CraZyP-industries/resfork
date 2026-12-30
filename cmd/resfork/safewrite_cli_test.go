package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/codec"
)

func TestPackRefusesExistingOutput(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "Classic Doc")
	if err := os.WriteFile(live, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "Classic Doc.bin")
	if err := os.WriteFile(out, []byte("keep packed"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errb := cli(t, "pack", live)
	if code == 0 {
		t.Fatal("pack replaced an existing output")
	}
	if !strings.Contains(errb, "already exists") {
		t.Fatalf("stderr %q", errb)
	}
	got, _ := os.ReadFile(out)
	if string(got) != "keep packed" {
		t.Fatalf("packed output changed to %q", got)
	}
	mustCLI(t, "pack", "--force", live)
	got, _ = os.ReadFile(out)
	if string(got) == "keep packed" {
		t.Fatal("--force did not replace packed output")
	}
}

func TestUnpackRefusesExistingSidecar(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "Classic Doc.bin")
	if err := os.WriteFile(src, codec.EncodeMacBinary(sampleFile()), 0o644); err != nil {
		t.Fatal(err)
	}
	sidecar := filepath.Join(dir, "._Classic Doc")
	if err := os.WriteFile(sidecar, []byte("keep sidecar"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errb := cli(t, "unpack", "--backend", "dotunderscore", src)
	if code == 0 {
		t.Fatal("unpack replaced an existing sidecar")
	}
	if !strings.Contains(errb, "already exists") {
		t.Fatalf("stderr %q", errb)
	}
	got, _ := os.ReadFile(sidecar)
	if string(got) != "keep sidecar" {
		t.Fatalf("sidecar changed to %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "Classic Doc")); err == nil {
		t.Fatal("unpack wrote the output despite the sidecar conflict")
	}
}
