package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

func newUploadTestServer(t *testing.T, tweak func(*serverConfig)) (*httptest.Server, string) {
	t.Helper()
	root := t.TempDir()
	cfg := defaultServerConfig()
	cfg.Root = root
	cfg.Backend = "appledouble"
	cfg.MDNS = false
	if tweak != nil {
		tweak(&cfg)
	}
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("newDaemon: %v", err)
	}
	ts := httptest.NewServer(d.routes())
	t.Cleanup(ts.Close)
	return ts, root
}

func TestUploadMultipartAndRaw(t *testing.T) {
	ts, root := newUploadTestServer(t, nil)
	if err := os.MkdirAll(filepath.Join(root, "incoming"), 0755); err != nil {
		t.Fatal(err)
	}

	// 1. Multipart upload with dir field AFTER file part to ensure order independence.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "readme.txt")
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("Hello Classic Mac!")
	if _, err := fw.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = mw.WriteField("dir", "incoming")
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("multipart status=%d body=%s", resp.StatusCode, b)
	}
	var res map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if res["ok"] != true || res["uploaded"] != "incoming/readme.txt" {
		t.Fatalf("unexpected multipart response: %+v", res)
	}
	got, err := os.ReadFile(filepath.Join(root, "incoming", "readme.txt"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("file on disk=%q err=%v", got, err)
	}

	// 2. Raw binary upload with application/octet-stream + X-Filename + ?dir=incoming
	rawPayload := []byte{0x00, 0x01, 0x02, 0x03, 0xfe, 0xff}
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/upload?dir=incoming", bytes.NewReader(rawPayload))
	req2.Header.Set("Content-Type", "application/octet-stream")
	req2.Header.Set("X-Filename", "raw.dsk")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp2.Body)
		t.Fatalf("raw status=%d body=%s", resp2.StatusCode, b)
	}
	var res2 map[string]any
	_ = json.NewDecoder(resp2.Body).Decode(&res2)
	if res2["ok"] != true || res2["uploaded"] != "incoming/raw.dsk" {
		t.Fatalf("unexpected raw response: %+v", res2)
	}
	got2, err := os.ReadFile(filepath.Join(root, "incoming", "raw.dsk"))
	if err != nil || !bytes.Equal(got2, rawPayload) {
		t.Fatalf("raw file on disk=%x err=%v", got2, err)
	}
}

func TestUploadPathTraversalAndSanitization(t *testing.T) {
	ts, root := newUploadTestServer(t, nil)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}

	// Directory traversal -> 403
	for _, badDir := range []string{"../outside", "escape", "/etc"} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/upload?dir="+badDir, bytes.NewReader([]byte("x")))
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("X-Filename", "a.bin")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("dir=%q: got status %d, want 403", badDir, resp.StatusCode)
		}
	}

	// Bad filenames -> 400
	for _, badName := range []string{"", ".", "..", "a/b.bin", "a\\b.bin", "../evil.bin"} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/upload", bytes.NewReader([]byte("x")))
		req.Header.Set("Content-Type", "application/octet-stream")
		if badName != "" {
			req.Header.Set("X-Filename", badName)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("filename=%q: got status %d, want 400", badName, resp.StatusCode)
		}
	}
}

func TestUploadSizeLimit(t *testing.T) {
	ts, _ := newUploadTestServer(t, func(cfg *serverConfig) {
		cfg.maxUploadBytes = 256
	})

	// Raw upload exceeding 256 bytes -> 413
	big := bytes.Repeat([]byte("A"), 512)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/upload", bytes.NewReader(big))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Filename", "big.bin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("raw oversized status=%d, want 413", resp.StatusCode)
	}

	// Multipart upload exceeding 256 bytes -> 413
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "big.bin")
	_, _ = fw.Write(big)
	_ = mw.Close()
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/upload", &body)
	req2.Header.Set("Content-Type", mw.FormDataContentType())
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("multipart oversized status=%d, want 413", resp2.StatusCode)
	}
}

func TestUploadReadOnlyAndAuth(t *testing.T) {
	// Read-only -> 403
	tsRO, _ := newUploadTestServer(t, func(cfg *serverConfig) {
		cfg.ReadOnly = true
	})
	req, _ := http.NewRequest(http.MethodPost, tsRO.URL+"/api/upload", bytes.NewReader([]byte("hi")))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Filename", "test.bin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only upload status=%d, want 403", resp.StatusCode)
	}

	// Auth token -> 401 without token, 200 with Bearer token
	tsAuth, _ := newUploadTestServer(t, func(cfg *serverConfig) {
		cfg.AuthToken = "secret-token-123"
	})
	reqNoAuth, _ := http.NewRequest(http.MethodPost, tsAuth.URL+"/api/upload", bytes.NewReader([]byte("hi")))
	reqNoAuth.Header.Set("Content-Type", "application/octet-stream")
	reqNoAuth.Header.Set("X-Filename", "auth.bin")
	respNoAuth, err := http.DefaultClient.Do(reqNoAuth)
	if err != nil {
		t.Fatal(err)
	}
	respNoAuth.Body.Close()
	if respNoAuth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upload status=%d, want 401", respNoAuth.StatusCode)
	}

	reqAuth, _ := http.NewRequest(http.MethodPost, tsAuth.URL+"/api/upload", bytes.NewReader([]byte("hi")))
	reqAuth.Header.Set("Content-Type", "application/octet-stream")
	reqAuth.Header.Set("X-Filename", "auth.bin")
	reqAuth.Header.Set("Authorization", "Bearer secret-token-123")
	respAuth, err := http.DefaultClient.Do(reqAuth)
	if err != nil {
		t.Fatal(err)
	}
	respAuth.Body.Close()
	if respAuth.StatusCode != http.StatusOK {
		t.Fatalf("authenticated upload status=%d, want 200", respAuth.StatusCode)
	}
}

func TestUploadAutoUnpack(t *testing.T) {
	ts, root := newUploadTestServer(t, nil)

	// Build a valid MacBinary III file in memory.
	var fi fork.FinderInfo
	_ = fi.SetType("TEXT")
	_ = fi.SetCreator("ttxt")
	mb := codec.EncodeMacBinary(&codec.File{
		Name:         "SimpleNote",
		DataFork:     []byte("Classic Mac text"),
		ResourceFork: []byte("fake-rsrc-bytes"),
		HasFinder:    true,
		FinderInfo:   fi.Raw,
	})

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/upload?unpack=true", bytes.NewReader(mb))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Filename", "SimpleNote.bin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("upload+unpack status=%d body=%s", resp.StatusCode, b)
	}

	var out struct {
		OK       bool          `json:"ok"`
		Uploaded string        `json:"uploaded"`
		Unpack   *unpackResult `json:"unpack"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Uploaded != "SimpleNote.bin" || out.Unpack == nil || out.Unpack.Output != "SimpleNote" {
		t.Fatalf("unexpected upload+unpack response: %+v", out)
	}

	// Verify unpacked file and forks on disk.
	unpackedPath := filepath.Join(root, "SimpleNote")
	obj, err := fork.Load(unpackedPath)
	if err != nil {
		t.Fatalf("fork.Load unpacked: %v", err)
	}
	if obj.Meta.FinderInfo.Type() != "TEXT" || obj.Meta.FinderInfo.Creator() != "ttxt" {
		t.Fatalf("got T/C %q/%q, want TEXT/ttxt", obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator())
	}
	if string(obj.Meta.ResourceFork) != "fake-rsrc-bytes" {
		t.Fatalf("got rsrc %q", obj.Meta.ResourceFork)
	}
}

func TestConfigUploadAndMDNS(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	content := "max_upload_mb: 256\nmdns: false\nmdns_name: RetroNAS-Mac\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := defaultServerConfig()
	if cfg.MaxUploadMB != 512 || !cfg.MDNS {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if err := loadConfigFile(cfgPath, &cfg); err != nil {
		t.Fatalf("loadConfigFile: %v", err)
	}
	if cfg.MaxUploadMB != 256 || cfg.MDNS != false || cfg.MDNSName != "RetroNAS-Mac" {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
}
