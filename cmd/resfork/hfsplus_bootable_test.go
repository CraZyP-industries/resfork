package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/hfs"
)

func TestCLIHFSCreateHFSPlusAndBootable(t *testing.T) {
	src := t.TempDir()
	sysDir := filepath.Join(src, "System Folder")
	if err := os.MkdirAll(sysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sysDir, "System"), []byte("sys"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "Readme With Long HFS Plus Name Over 31 Chars.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. CLI HFS+ create
	hfspOut := filepath.Join(t.TempDir(), "out.hfsp.img")
	var out, errBuf bytes.Buffer
	if err := cmdHFS([]string{"create", "--fs", "hfs+", "--name", "MyHFSPlus", "--json", src, hfspOut}, &out, &errBuf); err != nil {
		t.Fatalf("hfs create --fs hfs+ failed: %v (stderr: %s)", err, errBuf.String())
	}
	var res hfs.CreateResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal create json: %v", err)
	}
	if res.Filesystem != hfs.FilesystemHFSPlus || res.BlessedFolder != "System Folder" {
		t.Fatalf("unexpected HFS+ create result: %+v", res)
	}

	// 2. CLI hfs fix-icons preserves HFS+
	fixedOut := filepath.Join(t.TempDir(), "fixed.hfsp.img")
	out.Reset()
	errBuf.Reset()
	if err := cmdHFS([]string{"fix-icons", "--json", hfspOut, fixedOut}, &out, &errBuf); err != nil {
		t.Fatalf("hfs fix-icons on HFS+ failed: %v (stderr: %s)", err, errBuf.String())
	}
	var fixRes hfsFixIconsResult
	if err := json.Unmarshal(out.Bytes(), &fixRes); err != nil {
		t.Fatalf("unmarshal fix-icons json: %v", err)
	}
	if fixRes.Filesystem != hfs.FilesystemHFSPlus {
		t.Fatalf("expected fix-icons to preserve HFS+, got %q", fixRes.Filesystem)
	}

	// 3. CLI bootable APM create
	bootOut := filepath.Join(t.TempDir(), "boot.hda")
	out.Reset()
	errBuf.Reset()
	if err := cmdHFS([]string{"create", "--bootable", "--name", "BootVol", "--json", src, bootOut}, &out, &errBuf); err != nil {
		t.Fatalf("hfs create --bootable failed: %v (stderr: %s)", err, errBuf.String())
	}
	var bootRes hfs.CreateResult
	if err := json.Unmarshal(out.Bytes(), &bootRes); err != nil {
		t.Fatalf("unmarshal bootable json: %v", err)
	}
	if !bootRes.Partitioned || !bootRes.Bootable || bootRes.Driver != "builtin-scsi68k" {
		t.Fatalf("unexpected bootable result: %+v", bootRes)
	}
}

func TestAPIHFSCreateHFSPlusAndBootable(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "MacSys")
	if err := os.MkdirAll(filepath.Join(src, "System Folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "System Folder", "System"), []byte("sys"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := &daemon{root: root}
	// POST /api/hfs/create with bootable: true
	body := bytes.NewBufferString(`{"src":"MacSys","out":"boot.hda","bootable":true}`)
	req := httptest.NewRequest(http.MethodPost, "/api/hfs/create", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	d.handleHFSCreate(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/hfs/create bootable status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["bootable"] != true || resp["driver"] != "builtin-scsi68k" || resp["blessed_folder"] != "System Folder" {
		t.Fatalf("unexpected API response: %+v", resp)
	}

	// POST /api/hfs/bluescsi with filesystem: "hfs+" and bootable: true
	body2 := bytes.NewBufferString(`{"src":"MacSys","id":0,"label":"Sys9","filesystem":"hfs+","bootable":true}`)
	req2 := httptest.NewRequest(http.MethodPost, "/api/hfs/bluescsi", body2)
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	d.handleHFSBlueSCSI(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("POST /api/hfs/bluescsi status=%d body=%s", w2.Code, w2.Body.String())
	}
	var resp2 map[string]any
	if err := json.Unmarshal(w2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2["filesystem"] != hfs.FilesystemHFSPlus || resp2["bootable"] != true {
		t.Fatalf("unexpected BlueSCSI API response: %+v", resp2)
	}
}
