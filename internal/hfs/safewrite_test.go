package hfs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func TestExtractRefusesExistingFiles(t *testing.T) {
	img := buildImage("Synth Vol", sampleNodes())
	dir := t.TempDir()
	src := filepath.Join(dir, "disk.img")
	if err := os.WriteFile(src, img, 0o644); err != nil {
		t.Fatal(err)
	}
	v, err := Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	out := filepath.Join(dir, "out")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(out, "Read Me")
	if err := os.WriteFile(existing, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = v.Extract(out, "appledouble", ExtractOptions{})
	if !errors.Is(err, fork.ErrExists) {
		t.Fatalf("extract err = %v, want ErrExists", err)
	}
	got, _ := os.ReadFile(existing)
	if string(got) != "keep me" {
		t.Fatalf("existing file changed to %q", got)
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 1 {
		t.Fatalf("refusal wrote other files: %d entries", len(entries))
	}
	if _, err := v.Extract(out, "appledouble", ExtractOptions{Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(existing)
	if string(got) == "keep me" {
		t.Fatal("overwrite did not replace existing file")
	}
}

func TestCreateRefusesExistingImage(t *testing.T) {
	src := makeTestSourceTree(t)
	out := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(out, []byte("keep image"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Create(src, out, CreateOptions{VolumeName: "RetroDisk", Size: "1440K", Format: FormatRaw, Backend: fork.StyleDotUnderscore})
	if !errors.Is(err, fork.ErrExists) {
		t.Fatalf("create err = %v, want ErrExists", err)
	}
	got, _ := os.ReadFile(out)
	if string(got) != "keep image" {
		t.Fatalf("existing image changed to %q", got)
	}
	if _, err := Create(src, out, CreateOptions{VolumeName: "RetroDisk", Size: "1440K", Format: FormatRaw, Backend: fork.StyleDotUnderscore, Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(out)
	if string(got) == "keep image" {
		t.Fatal("overwrite did not replace image")
	}
}

func TestBlueSCSIRefusesExistingImage(t *testing.T) {
	srcDir := t.TempDir()
	outDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "TeachText"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := BlueSCSIOptions{OutDir: outDir, Kind: BlueSCSIKindHD, SCSIID: 1, SCSIIDSet: true, Label: "Apps", Backend: "dotunderscore"}
	res, err := PrepareBlueSCSI(srcDir, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(res.Output, []byte("keep scsi"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = PrepareBlueSCSI(srcDir, opts)
	if !errors.Is(err, fork.ErrExists) {
		t.Fatalf("bluescsi err = %v, want ErrExists", err)
	}
	got, _ := os.ReadFile(res.Output)
	if string(got) != "keep scsi" {
		t.Fatalf("existing BlueSCSI image changed to %q", got)
	}
	opts.Overwrite = true
	if _, err := PrepareBlueSCSI(srcDir, opts); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(res.Output)
	if string(got) == "keep scsi" {
		t.Fatal("overwrite did not replace BlueSCSI image")
	}
}
