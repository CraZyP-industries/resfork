package main

import (
	"bytes"
	"encoding/base64"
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

func TestAPIHFSCreateWebUIOptions(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "SysDisk")
	if err := os.MkdirAll(filepath.Join(src, "CustomSys"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "CustomSys", "System"), []byte("sys"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := &daemon{root: root}
	customDrv := make([]byte, 512)
	copy(customDrv, []byte("TEST-68K-DRIVER"))
	drvB64 := base64.StdEncoding.EncodeToString(customDrv)

	payload, _ := json.Marshal(map[string]any{
		"src":           "SysDisk",
		"out":           "sys_hfsp.hda",
		"filesystem":    "hfs+",
		"format":        "apm",
		"bootable":      true,
		"bless":         "CustomSys",
		"driver_base64": drvB64,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/hfs/create", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	d.handleHFSCreate(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/hfs/create HFS+ bootable with driver_base64 status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["filesystem"] != hfs.FilesystemHFSPlus || resp["format"] != hfs.FormatAPM ||
		resp["partitioned"] != true || resp["bootable"] != true ||
		resp["blessed_folder"] != "CustomSys" || resp["driver_bytes"] != float64(len(customDrv)) {
		t.Fatalf("unexpected API response: %+v", resp)
	}

	v, err := hfs.Open(filepath.Join(root, "sys_hfsp.hda"))
	if err != nil {
		t.Fatalf("hfs.Open created image: %v", err)
	}
	defer v.Close()
	if v.Info().Filesystem != hfs.FilesystemHFSPlus || v.Info().Container != hfs.ContainerAPM {
		t.Fatalf("unexpected opened image info: %+v", v.Info())
	}

	// Reject invalid base64
	badReq := httptest.NewRequest(http.MethodPost, "/api/hfs/create", bytes.NewBufferString(`{"src":"SysDisk","out":"bad.hda","driver_base64":"!!!not-b64!!!"}`))
	badReq.Header.Set("Content-Type", "application/json")
	bw := httptest.NewRecorder()
	d.handleHFSCreate(bw, badReq)
	if bw.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid driver_base64, got %d", bw.Code)
	}

	// Reject both driver and driver_base64
	bothReq := httptest.NewRequest(http.MethodPost, "/api/hfs/create", bytes.NewBufferString(`{"src":"SysDisk","out":"both.hda","driver":"drv.bin","driver_base64":"AAAA"}`))
	bothReq.Header.Set("Content-Type", "application/json")
	bw2 := httptest.NewRecorder()
	d.handleHFSCreate(bw2, bothReq)
	if bw2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when both driver and driver_base64 are provided, got %d", bw2.Code)
	}
}
