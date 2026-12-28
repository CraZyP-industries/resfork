package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/hfs"
)

func TestAPIBlueSCSIAndConfinement(t *testing.T) {
	ts, root := newUploadTestServer(t, nil)

	appsDir := filepath.Join(root, "Apps")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appsDir, "Hello.txt"), []byte("BlueSCSI!"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Folder -> HD10_512_Apps.hda
	resp, out := postJSONAuth(t, ts.URL+"/api/hfs/bluescsi", map[string]any{
		"src":   "Apps",
		"kind":  "hd",
		"id":    1,
		"label": "Apps",
	}, "")
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("bluescsi folder failed: status=%d out=%+v", resp.StatusCode, out)
	}
	if out["filename"] != "HD10_512_Apps.hda" || out["out"] != "HD10_512_Apps.hda" {
		t.Fatalf("unexpected bluescsi output: %+v", out)
	}
	v, err := hfs.Open(filepath.Join(root, "HD10_512_Apps.hda"))
	if err != nil {
		t.Fatalf("Open HD10_512_Apps.hda: %v", err)
	}
	v.Close()

	// 2. Invalid SCSI ID rejected with 400.
	respBadID, _ := postJSONAuth(t, ts.URL+"/api/hfs/bluescsi", map[string]any{
		"src": "Apps",
		"id":  7,
	}, "")
	if respBadID.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for SCSI ID 7, got %d", respBadID.StatusCode)
	}

	// 3. Confinement: src outside root -> 403.
	respSrcEsc, _ := postJSONAuth(t, ts.URL+"/api/hfs/bluescsi", map[string]any{
		"src": "../outside",
	}, "")
	if respSrcEsc.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for src outside root, got %d", respSrcEsc.StatusCode)
	}

	// 4. Confinement: out_dir outside root -> 403.
	respOutEsc, _ := postJSONAuth(t, ts.URL+"/api/hfs/bluescsi", map[string]any{
		"src":     "Apps",
		"out_dir": "../outside",
	}, "")
	if respOutEsc.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for out_dir outside root, got %d", respOutEsc.StatusCode)
	}

	// 5. Confinement: out_dir inside src folder -> 400.
	respInside, _ := postJSONAuth(t, ts.URL+"/api/hfs/bluescsi", map[string]any{
		"src":     "Apps",
		"out_dir": "Apps",
	}, "")
	if respInside.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for out_dir inside src, got %d", respInside.StatusCode)
	}

	// 6. Read-only mode -> 403.
	tsRO, rootRO := newUploadTestServer(t, func(cfg *serverConfig) {
		cfg.ReadOnly = true
	})
	_ = os.MkdirAll(filepath.Join(rootRO, "Apps"), 0o755)
	respRO, _ := postJSONAuth(t, tsRO.URL+"/api/hfs/bluescsi", map[string]any{"src": "Apps"}, "")
	if respRO.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 in read-only mode, got %d", respRO.StatusCode)
	}

	// 7. Auth token -> 401 without token.
	tsAuth, rootAuth := newUploadTestServer(t, func(cfg *serverConfig) {
		cfg.AuthToken = "tok123"
	})
	_ = os.MkdirAll(filepath.Join(rootAuth, "Apps"), 0o755)
	respAuth, _ := postJSONAuth(t, tsAuth.URL+"/api/hfs/bluescsi", map[string]any{"src": "Apps"}, "")
	if respAuth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth token, got %d", respAuth.StatusCode)
	}
}

func TestCLIHFSBlueSCSI(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(work, "Games")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "Tetris"), []byte("blocks"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"hfs", "bluescsi", "--id", "4", "--label", "Games", "--json", src}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("hfs bluescsi exit=%d stderr=%s", code, stderr.String())
	}
	var out map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	if out["filename"] != "HD40_512_Games.hda" {
		t.Fatalf("unexpected CLI bluescsi result: %+v", out)
	}
}
