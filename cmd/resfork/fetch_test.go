package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

func buildMinimalBNDLResourceFork() []byte {
	// Minimal valid Classic Mac Resource Manager fork with one 'BNDL' resource (ID 128).
	// Header (16 bytes) + padding to 256 (dataOffset=256), data (4-byte len + 4-byte payload = 8 bytes),
	// mapOffset = 264.
	const (
		dataOffset = 256
		dataLen    = 8
		mapOffset  = dataOffset + dataLen
	)
	var b []byte
	hdr := make([]byte, dataOffset)
	binary.BigEndian.PutUint32(hdr[0:4], dataOffset)
	binary.BigEndian.PutUint32(hdr[4:8], mapOffset)
	binary.BigEndian.PutUint32(hdr[8:12], dataLen)
	b = append(b, hdr...)

	// Resource data: 4-byte length (4) + 4-byte dummy BNDL payload.
	rd := make([]byte, 8)
	binary.BigEndian.PutUint32(rd[0:4], 4)
	copy(rd[4:8], []byte("APPL"))
	b = append(b, rd...)

	// Resource map:
	// 0..23: 24 bytes reserved/zeros
	// 24..25: type list offset from map start = 28
	// 26..27: name list offset from map start = 28 + 2 + 8 + 12 = 50
	// 28..29: numTypes - 1 = 0
	// 30..37: type entry: "BNDL", count-1=0, refListOffset from typeList = 10
	// 38..49: ref entry: id=128, nameOff=0xFFFF, attrs=0, dataOff=0 (3 bytes), handle=0
	rm := make([]byte, 50)
	binary.BigEndian.PutUint16(rm[24:26], 28)
	binary.BigEndian.PutUint16(rm[26:28], 50)
	binary.BigEndian.PutUint16(rm[28:30], 0) // 1 type
	copy(rm[30:34], []byte("BNDL"))
	binary.BigEndian.PutUint16(rm[34:36], 0)  // 1 resource
	binary.BigEndian.PutUint16(rm[36:38], 10) // refList offset from type list start (28+10=38)
	binary.BigEndian.PutUint16(rm[38:40], 128)
	binary.BigEndian.PutUint16(rm[40:42], 0xFFFF)
	b = append(b, rm...)
	binary.BigEndian.PutUint32(b[12:16], uint32(len(rm)))
	return b
}

func postJSONAuth(t *testing.T, url string, payload map[string]any, token string) (*http.Response, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	_ = json.Unmarshal(body, &out)
	return resp, out
}

func TestIsBlockedFetchIP(t *testing.T) {
	cases := []struct {
		ip      string
		blocked bool
	}{
		{"127.0.0.1", true},
		{"127.255.255.254", true},
		{"::1", true},
		{"::ffff:127.0.0.1", true},
		{"10.0.0.1", true},
		{"172.16.0.1", true},
		{"192.168.1.209", true},
		{"169.254.169.254", true},
		{"fe80::1", true},
		{"fc00::1", true},
		{"fd12:3456::1", true},
		{"100.64.0.1", true},
		{"0.0.0.0", true},
		{"93.184.216.34", false},
		{"1.1.1.1", false},
		{"2606:2800:220:1:248:1893:25c8:1946", false},
	}
	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if got := isBlockedFetchIP(ip); got != tc.blocked {
			t.Errorf("isBlockedFetchIP(%s) = %v, want %v", tc.ip, got, tc.blocked)
		}
	}
}

func TestFetchSSRFBlockedByDefault(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("secret-internal-data"))
	}))
	defer remote.Close()

	// Default config has AllowPrivateFetch == false.
	ts, _ := newUploadTestServer(t, nil)
	resp, out := postJSONAuth(t, ts.URL+"/api/fetch", map[string]any{
		"url": remote.URL + "/archive.sit",
	}, "")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for loopback SSRF, got %d: %+v", resp.StatusCode, out)
	}
	if !strings.Contains(out["error"].(string), "loopback") {
		t.Fatalf("unexpected error: %v", out["error"])
	}
}

func TestFetchContentDispositionAndSizeCapAndOverwrite(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download":
			w.Header().Set("Content-Disposition", `attachment; filename="../../evil/ClassicApp.txt"`)
			_, _ = w.Write([]byte("Hello Classic Mac OS!"))
		case "/big":
			_, _ = w.Write(bytes.Repeat([]byte("A"), 2048))
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()

	ts, root := newUploadTestServer(t, func(cfg *serverConfig) {
		cfg.AllowPrivateFetch = true
		cfg.maxUploadBytes = 1024
	})
	if err := os.MkdirAll(filepath.Join(root, "incoming"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Content-Disposition path traversal must be sanitized to ClassicApp.txt inside incoming/.
	resp, out := postJSONAuth(t, ts.URL+"/api/fetch", map[string]any{
		"url": remote.URL + "/download",
		"dir": "incoming",
	}, "")
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("fetch failed: status=%d out=%+v", resp.StatusCode, out)
	}
	if out["name"] != "ClassicApp.txt" || out["fetched"] != "incoming/ClassicApp.txt" {
		t.Fatalf("unexpected filename/path: %+v", out)
	}
	data, err := os.ReadFile(filepath.Join(root, "incoming", "ClassicApp.txt"))
	if err != nil || string(data) != "Hello Classic Mac OS!" {
		t.Fatalf("downloaded file mismatch: %q err=%v", data, err)
	}

	// 2. Re-fetching same file without force returns 409 Conflict; with force=true succeeds.
	resp2, _ := postJSONAuth(t, ts.URL+"/api/fetch", map[string]any{
		"url": remote.URL + "/download",
		"dir": "incoming",
	}, "")
	if resp2.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict without force, got %d", resp2.StatusCode)
	}
	resp3, out3 := postJSONAuth(t, ts.URL+"/api/fetch", map[string]any{
		"url":   remote.URL + "/download",
		"dir":   "incoming",
		"force": true,
	}, "")
	if resp3.StatusCode != http.StatusOK || out3["ok"] != true {
		t.Fatalf("expected 200 with force=true, got %d: %+v", resp3.StatusCode, out3)
	}

	// 3. Size cap rejection (413).
	respBig, outBig := postJSONAuth(t, ts.URL+"/api/fetch", map[string]any{
		"url": remote.URL + "/big",
		"dir": "incoming",
	}, "")
	if respBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized fetch, got %d: %+v", respBig.StatusCode, outBig)
	}

	// 4. Explicit traversal filename rejected with 400.
	respBad, _ := postJSONAuth(t, ts.URL+"/api/fetch", map[string]any{
		"url":      remote.URL + "/download",
		"filename": "../escape.bin",
	}, "")
	if respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad explicit filename, got %d", respBad.StatusCode)
	}
}

func TestFetchUnpackAndAutoFix(t *testing.T) {
	// Build a MacBinary III .bin file whose resource fork has a BNDL resource,
	// missing HasBundle (0x2000), and stuck Inited (0x0100), plus blank Type/Creator.
	var fi fork.FinderInfo
	fi.SetFlags(finderFlagInited) // stuck Inited, missing HasBundle
	rsrcFork := buildMinimalBNDLResourceFork()
	binBytes := codec.EncodeMacBinary(&codec.File{
		Name:         "MyApp.txt",
		DataFork:     []byte("Classic Mac app README"),
		ResourceFork: rsrcFork,
		HasFinder:    true,
		FinderInfo:   fi.Raw,
	})

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/macbinary")
		_, _ = w.Write(binBytes)
	}))
	defer remote.Close()

	ts, root := newUploadTestServer(t, func(cfg *serverConfig) {
		cfg.AllowPrivateFetch = true
		cfg.Backend = "appledouble"
	})

	resp, out := postJSONAuth(t, ts.URL+"/api/fetch", map[string]any{
		"url":      remote.URL + "/MyApp.bin",
		"unpack":   true,
		"auto_fix": true,
	}, "")
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("fetch+unpack+fix failed: status=%d out=%+v", resp.StatusCode, out)
	}
	if out["fetched"] != "MyApp.bin" {
		t.Fatalf("expected fetched=MyApp.bin, got %v", out["fetched"])
	}
	if out["unpack"] == nil {
		t.Fatalf("expected unpack result in response: %+v", out)
	}
	fixedCount, ok := out["fixed"].(float64)
	if !ok || fixedCount != 1 {
		t.Fatalf("expected fixed=1, got %+v", out)
	}

	// Verify unpacked file has repaired Type/Creator (TEXT/ttxt for .txt) AND
	// HasBundle set (0x2000) with Inited cleared (0x0100)!
	unpackedPath := filepath.Join(root, "MyApp.txt")
	obj, err := fork.Load(unpackedPath)
	if err != nil {
		t.Fatalf("fork.Load unpacked: %v", err)
	}
	if obj.Meta.FinderInfo.Type() != "TEXT" || obj.Meta.FinderInfo.Creator() != "ttxt" {
		t.Fatalf("expected TEXT/ttxt after auto_fix, got %q/%q", obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator())
	}
	flags := obj.Meta.FinderInfo.Flags()
	if flags&finderFlagHasBundle == 0 {
		t.Fatalf("expected HasBundle (0x2000) set, got flags=0x%04x", flags)
	}
	if flags&finderFlagInited != 0 {
		t.Fatalf("expected Inited (0x0100) cleared, got flags=0x%04x", flags)
	}
}

func TestFetchReadOnlyAndAuth(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer remote.Close()

	// Read-only server must reject POST /api/fetch with 403.
	tsRO, _ := newUploadTestServer(t, func(cfg *serverConfig) {
		cfg.ReadOnly = true
		cfg.AllowPrivateFetch = true
	})
	respRO, _ := postJSONAuth(t, tsRO.URL+"/api/fetch", map[string]any{
		"url": remote.URL + "/a.bin",
	}, "")
	if respRO.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 in read-only mode, got %d", respRO.StatusCode)
	}

	// Auth-protected server must reject unauthenticated with 401 and accept Bearer token.
	tsAuth, _ := newUploadTestServer(t, func(cfg *serverConfig) {
		cfg.AuthToken = "secret-token"
		cfg.AllowPrivateFetch = true
	})
	respNoAuth, _ := postJSONAuth(t, tsAuth.URL+"/api/fetch", map[string]any{
		"url": remote.URL + "/a.bin",
	}, "")
	if respNoAuth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth token, got %d", respNoAuth.StatusCode)
	}
	respOK, outOK := postJSONAuth(t, tsAuth.URL+"/api/fetch", map[string]any{
		"url": remote.URL + "/a.bin",
	}, "secret-token")
	if respOK.StatusCode != http.StatusOK || outOK["ok"] != true {
		t.Fatalf("expected 200 with valid Bearer token, got %d: %+v", respOK.StatusCode, outOK)
	}
}

func TestCLIFetchWithFix(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("Hello from CLI fetch"))
	}))
	defer remote.Close()

	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{"fetch", "--dir", dir, "--allow-private-fetch", "--fix", "--backend", "appledouble", "--json", remote.URL + "/notes.txt"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("resfork fetch exit=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	var out map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, stdout.String())
	}
	if out["ok"] != true || out["fixed"].(float64) != 1 {
		t.Fatalf("unexpected CLI fetch JSON: %+v", out)
	}
}
