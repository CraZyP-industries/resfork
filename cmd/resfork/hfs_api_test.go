package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// hfsAPIServer builds a daemon rooted at a temp dir holding copies of the
// synthetic HFS test images, plus a non-HFS file and escape symlinks.
func hfsAPIServer(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	root := t.TempDir()
	outside := t.TempDir()
	for _, name := range []string{"synth.hfs", "synth.dc42", "synth.apm"} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join("testdata", "synth.hfs"))
	if err := os.WriteFile(filepath.Join(root, "images", "disk.dsk"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("just some text, not a disk image\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Outside copies and symlinks that escape the root.
	if err := os.WriteFile(filepath.Join(outside, "secret.hfs"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.hfs"), filepath.Join(root, "escape.hfs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape-dir")); err != nil {
		t.Fatal(err)
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{root: rootReal, cfg: serverConfig{Root: rootReal, Backend: "appledouble"}}
	ts := httptest.NewServer(d.routes())
	t.Cleanup(ts.Close)
	return ts, rootReal, outside
}

type hfsLSResp struct {
	OK     bool   `json:"ok"`
	Path   string `json:"path"`
	Volume struct {
		Container           string `json:"container"`
		VolumeName          string `json:"volume_name"`
		AllocationBlockSize uint32 `json:"allocation_block_size"`
		FileCount           uint32 `json:"file_count"`
		FolderCount         uint32 `json:"folder_count"`
	} `json:"volume"`
	Entries []struct {
		Path        string `json:"path"`
		IsDir       bool   `json:"is_dir"`
		Type        string `json:"type"`
		Creator     string `json:"creator"`
		FinderFlags string `json:"finder_flags"`
		DataSize    int64  `json:"data_size"`
		RsrcSize    int64  `json:"rsrc_size"`
	} `json:"entries"`
	Error string `json:"error"`
}

type hfsExtractResp struct {
	OK      bool   `json:"ok"`
	Path    string `json:"path"`
	Out     string `json:"out"`
	Output  string `json:"output"`
	Backend string `json:"backend"`
	DryRun  bool   `json:"dry_run"`
	Files   int    `json:"files"`
	Dirs    int    `json:"dirs"`
	Entries []struct {
		Path     string `json:"path"`
		Output   string `json:"output"`
		IsDir    bool   `json:"is_dir"`
		Action   string `json:"action"`
		Type     string `json:"type"`
		Creator  string `json:"creator"`
		DataSize int64  `json:"data_size"`
		RsrcSize int64  `json:"rsrc_size"`
	} `json:"entries"`
	Error string `json:"error"`
}

func postHFSJSON(t *testing.T, u string, body any, v any) int {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(u, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(resp.Body)
	if v != nil && len(rb) > 0 {
		if err := json.Unmarshal(rb, v); err != nil {
			t.Fatalf("POST %s: bad json %q: %v", u, rb, err)
		}
	}
	return resp.StatusCode
}

func TestAPIHFSList(t *testing.T) {
	ts, _, _ := hfsAPIServer(t)
	for _, tc := range []struct{ file, container string }{
		{"synth.hfs", "raw"},
		{"synth.dc42", "diskcopy42"},
		{"synth.apm", "apm"},
		{"images/disk.dsk", "raw"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			var got hfsLSResp
			if st := getJSON(t, ts.URL+"/api/hfs/ls?path="+url.QueryEscape(tc.file), &got); st != 200 {
				t.Fatalf("status %d: %s", st, got.Error)
			}
			if !got.OK || got.Path != tc.file {
				t.Errorf("ok=%v path=%q", got.OK, got.Path)
			}
			if got.Volume.Container != tc.container || got.Volume.VolumeName != "Synth Vol" {
				t.Errorf("volume = %+v", got.Volume)
			}
			if got.Volume.AllocationBlockSize == 0 {
				t.Errorf("volume metadata missing: %+v", got.Volume)
			}
			if len(got.Entries) != 8 {
				t.Fatalf("entries = %d, want 8", len(got.Entries))
			}
			found := false
			for _, e := range got.Entries {
				if e.Path == "Apps/Docs/Letter" {
					found = true
					if e.IsDir || e.Type != "WDBN" || e.Creator != "MSWD" || e.DataSize != 11 || e.RsrcSize != 23 || e.FinderFlags == "" {
						t.Errorf("letter = %+v", e)
					}
				}
			}
			if !found {
				t.Error("Apps/Docs/Letter not listed")
			}
		})
	}
}

func TestAPIHFSListErrors(t *testing.T) {
	ts, root, outside := hfsAPIServer(t)

	t.Run("non-HFS file", func(t *testing.T) {
		var got hfsLSResp
		if st := getJSON(t, ts.URL+"/api/hfs/ls?path=notes.txt", &got); st != 400 {
			t.Fatalf("status %d, want 400", st)
		}
		if got.Error == "" || !strings.Contains(got.Error, "HFS") {
			t.Errorf("error should explain it is not HFS: %q", got.Error)
		}
	})
	t.Run("directory", func(t *testing.T) {
		var got hfsLSResp
		if st := getJSON(t, ts.URL+"/api/hfs/ls?path=images", &got); st != 400 {
			t.Fatalf("status %d, want 400", st)
		}
	})
	t.Run("missing path param", func(t *testing.T) {
		var got hfsLSResp
		if st := getJSON(t, ts.URL+"/api/hfs/ls", &got); st != 400 {
			t.Fatalf("status %d, want 400", st)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		var got hfsLSResp
		if st := getJSON(t, ts.URL+"/api/hfs/ls?path=nope.hfs", &got); st != 404 {
			t.Fatalf("status %d, want 404", st)
		}
	})
	// Relative ".." is clamped to the share root by resolve (same as the
	// other endpoints), so it can never reach the outside copy.
	for _, p := range []string{"../" + filepath.Base(outside) + "/secret.hfs", "images/../../secret.hfs"} {
		var got hfsLSResp
		if st := getJSON(t, ts.URL+"/api/hfs/ls?path="+url.QueryEscape(p), &got); st != 404 {
			t.Errorf("clamped path %q: status %d, want 404 (not found inside root)", p, st)
		}
	}
	for _, p := range []string{
		filepath.Join(outside, "secret.hfs"),
		"escape.hfs",
		"escape-dir/secret.hfs",
	} {
		t.Run("escape "+p, func(t *testing.T) {
			var got hfsLSResp
			if st := getJSON(t, ts.URL+"/api/hfs/ls?path="+url.QueryEscape(p), &got); st != 403 {
				t.Fatalf("path %q: status %d, want 403 (%s)", p, st, got.Error)
			}
		})
	}
	t.Run("wrong method", func(t *testing.T) {
		resp, err := http.Post(ts.URL+"/api/hfs/ls?path=synth.hfs", "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("POST status %d, want 405", resp.StatusCode)
		}
	})
	_ = root
}

func TestAPIHFSExtractDryRun(t *testing.T) {
	ts, root, _ := hfsAPIServer(t)
	var got hfsExtractResp
	st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "synth.hfs", "backend": "appledouble", "dry_run": true}, &got)
	if st != 200 {
		t.Fatalf("status %d: %s", st, got.Error)
	}
	if !got.OK || !got.DryRun || got.Out != "synth-extracted" || got.Backend != "appledouble" {
		t.Errorf("response = %+v", got)
	}
	if got.Files == 0 || len(got.Entries) != got.Files+got.Dirs {
		t.Errorf("counts files=%d dirs=%d entries=%d", got.Files, got.Dirs, len(got.Entries))
	}
	for _, e := range got.Entries {
		if !strings.HasPrefix(e.Action, "would_") {
			t.Errorf("dry-run action %q for %s", e.Action, e.Path)
		}
		if filepath.IsAbs(e.Output) || strings.HasPrefix(e.Output, "..") {
			t.Errorf("output %q is not relative to root", e.Output)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "synth-extracted")); !os.IsNotExist(err) {
		t.Fatalf("dry run created output dir (err=%v)", err)
	}
}

func TestAPIHFSExtractAppleDouble(t *testing.T) {
	ts, root, _ := hfsAPIServer(t)
	var got hfsExtractResp
	st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "images/disk.dsk", "backend": "appledouble"}, &got)
	if st != 200 {
		t.Fatalf("status %d: %s", st, got.Error)
	}
	if got.DryRun || got.Out != "images/disk-extracted" || got.Output != "images/disk-extracted" || got.Backend != "appledouble" {
		t.Errorf("response = %+v", got)
	}
	out := filepath.Join(root, "images", "disk-extracted")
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
	if obj.Backend != "appledouble" {
		t.Errorf("backend = %s", obj.Backend)
	}
	if obj.Meta.FinderInfo.Type() != "TEXT" || obj.Meta.FinderInfo.Creator() != "ttxt" {
		t.Errorf("type/creator = %q/%q", obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator())
	}
	if !bytes.Equal(obj.Meta.ResourceFork, bytes.Repeat([]byte{0x00, 0x01, 0x90, 0xff}, 40)) {
		t.Errorf("resource fork mismatch (%d bytes)", len(obj.Meta.ResourceFork))
	}
	if _, err := os.Stat(filepath.Join(out, "Apps", "Docs", "Letter")); err != nil {
		t.Errorf("nested file missing: %v", err)
	}

	// Explicit out folder, and default backend falls back to the server's.
	var got2 hfsExtractResp
	st = postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "synth.dc42", "out": "custom/out"}, &got2)
	if st != 200 {
		t.Fatalf("explicit out status %d: %s", st, got2.Error)
	}
	if got2.Out != "custom/out" || got2.Backend != "appledouble" {
		t.Errorf("explicit out response = %+v", got2)
	}
	if _, err := os.Stat(filepath.Join(root, "custom", "out", "Read Me")); err != nil {
		t.Errorf("explicit out missing file: %v", err)
	}
}

func TestAPIHFSExtractErrors(t *testing.T) {
	ts, root, outside := hfsAPIServer(t)

	// Relative ".." in out is clamped to the share root, so the output
	// lands inside the root and nothing is written outside.
	var clamped hfsExtractResp
	if st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "synth.hfs", "out": "../escaped", "dry_run": true}, &clamped); st != 200 || clamped.Out != "escaped" {
		t.Errorf("clamped out: status %d out %q", st, clamped.Out)
	}
	for _, out := range []string{
		filepath.Join(outside, "escaped"),
		"escape-dir/out",
		"escape-dir",
	} {
		t.Run("out escape "+out, func(t *testing.T) {
			var got hfsExtractResp
			st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "synth.hfs", "out": out}, &got)
			if st != 403 {
				t.Fatalf("out %q: status %d, want 403 (%s)", out, st, got.Error)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(outside, "escaped")); !os.IsNotExist(err) {
		t.Error("escape wrote outside the root")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 1 {
		t.Errorf("outside dir changed: %d entries", len(ents))
	}

	t.Run("path escape", func(t *testing.T) {
		var got hfsExtractResp
		if st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "escape.hfs"}, &got); st != 403 {
			t.Fatalf("status %d, want 403", st)
		}
		if st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": filepath.Join(outside, "secret.hfs")}, &got); st != 403 {
			t.Fatalf("absolute outside path: status %d, want 403", st)
		}
	})
	t.Run("default out symlink escape", func(t *testing.T) {
		if err := os.Symlink(outside, filepath.Join(root, "synth-extracted")); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(filepath.Join(root, "synth-extracted"))
		var got hfsExtractResp
		if st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "synth.hfs"}, &got); st != 403 {
			t.Fatalf("status %d, want 403 (%s)", st, got.Error)
		}
	})
	t.Run("non-HFS", func(t *testing.T) {
		var got hfsExtractResp
		if st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "notes.txt"}, &got); st != 400 {
			t.Fatalf("status %d, want 400", st)
		}
	})
	t.Run("missing", func(t *testing.T) {
		var got hfsExtractResp
		if st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "missing.img"}, &got); st != 404 {
			t.Fatalf("status %d, want 404", st)
		}
	})
	t.Run("bad backend", func(t *testing.T) {
		var got hfsExtractResp
		if st := postHFSJSON(t, ts.URL+"/api/hfs/extract", map[string]any{"path": "synth.hfs", "backend": "zip"}, &got); st != 400 {
			t.Fatalf("status %d, want 400", st)
		}
	})
	t.Run("bad json", func(t *testing.T) {
		resp, err := http.Post(ts.URL+"/api/hfs/extract", "application/json", strings.NewReader("{bad"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Fatalf("status %d, want 400", resp.StatusCode)
		}
	})
	t.Run("wrong method", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/api/hfs/extract?path=synth.hfs")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET status %d, want 405", resp.StatusCode)
		}
	})
}

func TestAPIHFSIndexTab(t *testing.T) {
	ts, _, _ := hfsAPIServer(t)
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
	for _, want := range []string{`data-tab="hfs"`, `id="tab-hfs"`, "HFS Images", "Inspect HFS Image", "/api/hfs/ls", "/api/hfs/extract", "Preview Extract (Dry Run)", "Extract Image"} {
		if !strings.Contains(body, want) {
			t.Errorf("index missing %s", want)
		}
	}
	if strings.Contains(body, "http://") || strings.Contains(body, "https://") {
		t.Error("UI references an external URL")
	}
}

func TestAPIHFSCreate(t *testing.T) {
	ts, root, outside := hfsAPIServer(t)
	srcDir := filepath.Join(root, "packme")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(srcDir, "App")
	if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	var fi fork.FinderInfo
	fi.SetType("APPL")
	fi.SetCreator("TEST")
	if err := fork.WriteSidecar(f, fork.StyleDotUnderscore, fork.Meta{
		FinderInfo:   fi,
		HasFinder:    true,
		ResourceFork: []byte("rsrc"),
		HasResource:  true,
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("happy path and ls roundtrip", func(t *testing.T) {
		var body map[string]any
		st := postJSON(t, ts.URL+"/api/hfs/create", map[string]any{
			"src": "packme", "out": "out.dsk", "name": "PackedVol", "size": "800K", "format": "raw", "backend": "dotunderscore",
		}, &body)
		if st != 200 || body["ok"] != true {
			t.Fatalf("create status %d body=%v", st, body)
		}
		if body["volume_name"] != "PackedVol" || body["out"] != "out.dsk" {
			t.Errorf("unexpected create response: %v", body)
		}
		var lbody map[string]any
		lst := getJSON(t, ts.URL+"/api/hfs/ls?path=out.dsk", &lbody)
		if lst != 200 || lbody["ok"] != true {
			t.Fatalf("ls created image status %d body=%v", lst, lbody)
		}
	})

	t.Run("outside root and symlink escape rejected", func(t *testing.T) {
		for _, badOut := range []string{filepath.Join(outside, "escape.dsk"), "escape-dir/escape.dsk"} {
			var body map[string]any
			st := postJSON(t, ts.URL+"/api/hfs/create", map[string]any{
				"src": "packme", "out": badOut,
			}, &body)
			if st != 403 {
				t.Fatalf("out %q: status %d, want 403 (body=%v)", badOut, st, body)
			}
		}
		var body map[string]any
		if st := postJSON(t, ts.URL+"/api/hfs/create", map[string]any{
			"src": "escape-dir", "out": "x.dsk",
		}, &body); st != 403 {
			t.Fatalf("escape src: status %d, want 403", st)
		}
	})

	t.Run("output inside source rejected", func(t *testing.T) {
		var body map[string]any
		st := postJSON(t, ts.URL+"/api/hfs/create", map[string]any{
			"src": "packme", "out": "packme/self.dsk",
		}, &body)
		if st != 400 {
			t.Fatalf("self-pack status %d, want 400", st)
		}
	})

	t.Run("wrong method", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/api/hfs/create")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET status %d, want 405", resp.StatusCode)
		}
	})
}
