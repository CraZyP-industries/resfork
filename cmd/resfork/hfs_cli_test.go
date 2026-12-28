package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

type hfsListJSON struct {
	Volume struct {
		Container   string `json:"container"`
		VolumeName  string `json:"volume_name"`
		FileCount   uint32 `json:"file_count"`
		FolderCount uint32 `json:"folder_count"`
	} `json:"volume"`
	Entries []hfsEntryJSON `json:"entries"`
}

func TestHFSListJSON(t *testing.T) {
	for _, tc := range []struct{ file, container string }{
		{"synth.hfs", "raw"},
		{"synth.dc42", "diskcopy42"},
		{"synth.apm", "apm"},
	} {
		out := mustCLI(t, "hfs", "ls", "--json", filepath.Join("testdata", tc.file))
		var got hfsListJSON
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%s: %v\n%s", tc.file, err, out)
		}
		if got.Volume.Container != tc.container || got.Volume.VolumeName != "Synth Vol" {
			t.Errorf("%s: volume = %+v", tc.file, got.Volume)
		}
		found := false
		for _, e := range got.Entries {
			if e.Path == "Apps/Docs/Letter" {
				found = true
				if e.Type != "WDBN" || e.Creator != "MSWD" || e.DataForkSize != 11 || e.ResourceForkSize != 23 {
					t.Errorf("letter = %+v", e)
				}
			}
		}
		if !found || len(got.Entries) != 8 {
			t.Errorf("%s: entries = %d", tc.file, len(got.Entries))
		}
		// synth images hold 6 files and 2 folders; the builder leaves the
		// MDB count fields at zero, so these must come from the catalog.
		if got.Volume.FileCount != 6 || got.Volume.FolderCount != 2 {
			t.Errorf("%s: file_count=%d folder_count=%d, want 6/2", tc.file, got.Volume.FileCount, got.Volume.FolderCount)
		}
	}
	if out := mustCLI(t, "hfs", "ls", filepath.Join("testdata", "synth.hfs")); !strings.Contains(out, "Read Me") || !strings.Contains(out, "Synth Vol") {
		t.Errorf("text listing: %s", out)
	}
}

func TestHFSExtractRoundTrip(t *testing.T) {
	for _, backend := range []string{"appledouble", "xattr"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			if backend == "xattr" && !fork.XattrSupported(dir) {
				t.Skip("no xattr support")
			}
			out := filepath.Join(dir, "out")
			mustCLI(t, "hfs", "extract", "--out", out, "--backend", backend, "--json", filepath.Join("testdata", "synth.hfs"))
			live := filepath.Join(out, "Read Me")
			data, err := os.ReadFile(live)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != "Hello from a Classic Mac\r" {
				t.Fatalf("data fork = %q", data)
			}
			obj, err := fork.Load(live)
			if err != nil {
				t.Fatal(err)
			}
			if obj.Backend != backend {
				t.Errorf("backend = %s", obj.Backend)
			}
			if obj.Meta.FinderInfo.Type() != "TEXT" || obj.Meta.FinderInfo.Creator() != "ttxt" || obj.Meta.FinderInfo.Flags() != 0x2000 {
				t.Errorf("finder info mismatch")
			}
			if !bytes.Equal(obj.Meta.ResourceFork, bytes.Repeat([]byte{0x00, 0x01, 0x90, 0xff}, 40)) {
				t.Errorf("resource fork mismatch (%d bytes)", len(obj.Meta.ResourceFork))
			}
			if _, err := os.Stat(filepath.Join(out, "a_b")); err != nil {
				t.Errorf("a/b not sanitized: %v", err)
			}
			if _, err := os.Stat(filepath.Join(out, "__")); err != nil {
				t.Errorf(".. not sanitized: %v", err)
			}
		})
	}
}

func TestHFSErrors(t *testing.T) {
	if code, _, _ := cli(t, "hfs"); code != 1 {
		t.Errorf("hfs without subcommand exit = %d", code)
	}
	if code, _, _ := cli(t, "hfs", "ls", "testdata/does-not-exist.img"); code != 1 {
		t.Errorf("missing image exit = %d", code)
	}
	bad := filepath.Join(t.TempDir(), "bad.img")
	if err := os.WriteFile(bad, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errb := cli(t, "hfs", "ls", bad); code != 1 || !strings.Contains(errb, "not an HFS disk image") {
		t.Errorf("bad image: exit %d stderr %s", code, errb)
	}
	if code, _, _ := cli(t, "help"); code != 0 {
		t.Errorf("help exit %d", code)
	}
	if out := mustCLI(t, "help"); !strings.Contains(out, "hfs") {
		t.Errorf("help does not mention hfs")
	}
}

func TestHFSCreateCLI(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "Sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(src, "Sub", "Hello")
	if err := os.WriteFile(f, []byte("hello hfs create"), 0o644); err != nil {
		t.Fatal(err)
	}
	var fi fork.FinderInfo
	fi.SetType("TEXT")
	fi.SetCreator("ttxt")
	fi.SetFlags(0x0010)
	if err := fork.WriteSidecar(f, fork.StyleDotUnderscore, fork.Meta{
		FinderInfo:   fi,
		HasFinder:    true,
		ResourceFork: []byte("rsrc-bytes"),
		HasResource:  true,
	}); err != nil {
		t.Fatal(err)
	}

	outImg := filepath.Join(t.TempDir(), "packed.dc42")
	out := mustCLI(t, "hfs", "create", "--name", "MyFloppy", "--size", "1440K", "--format", "dc42", "--backend", "dotunderscore", "--json", src, outImg)
	var cres struct {
		VolumeName string `json:"volume_name"`
		Format     string `json:"format"`
		ImageSize  int64  `json:"image_size"`
		Files      int    `json:"files"`
		Folders    int    `json:"folders"`
	}
	if err := json.Unmarshal([]byte(out), &cres); err != nil {
		t.Fatalf("parse create json: %v\n%s", err, out)
	}
	if cres.VolumeName != "MyFloppy" || cres.Format != "dc42" || cres.Files != 1 || cres.Folders != 1 {
		t.Fatalf("unexpected create result: %+v", cres)
	}
	if cres.ImageSize != 84+1440*1024 {
		t.Fatalf("dc42 image size = %d, want %d", cres.ImageSize, 84+1440*1024)
	}

	lsOut := mustCLI(t, "hfs", "ls", "--json", outImg)
	var got hfsListJSON
	if err := json.Unmarshal([]byte(lsOut), &got); err != nil {
		t.Fatalf("parse ls json: %v\n%s", err, lsOut)
	}
	if got.Volume.VolumeName != "MyFloppy" || got.Volume.Container != "diskcopy42" {
		t.Errorf("ls volume = %+v", got.Volume)
	}
	if len(got.Entries) != 2 {
		t.Errorf("ls entries = %d, want 2", len(got.Entries))
	}
}
