package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CraZyP-industries/resfork/internal/apple2"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

func makeTestProDOSImage(t *testing.T) []byte {
	t.Helper()
	img := make([]byte, apple2.Size140K)
	vd := make([]byte, apple2.BlockSize)
	vd[4] = (0xF << 4) | 4
	copy(vd[5:], "DEMO")
	vd[0x22] = 0xC3
	vd[0x23] = 0x27
	vd[0x24] = 13
	binary.LittleEndian.PutUint16(vd[0x25:0x27], 1)
	binary.LittleEndian.PutUint16(vd[0x27:0x29], 6)
	binary.LittleEndian.PutUint16(vd[0x29:0x2B], 280)

	// Entry 1: READ.ME (TXT $04/$0000, seedling at block 10)
	off := 4 + 0x27
	vd[off] = (0x1 << 4) | 7
	copy(vd[off+1:], "READ.ME")
	vd[off+0x10] = 0x04
	binary.LittleEndian.PutUint16(vd[off+0x11:off+0x13], 10)
	binary.LittleEndian.PutUint16(vd[off+0x13:off+0x15], 1)
	txt := []byte{'H' | 0x80, 'I' | 0x80, '\r' | 0x80, 'A' | 0x80, '2' | 0x80, '\r' | 0x80}
	vd[off+0x15] = byte(len(txt))
	dt := fork.EncodeProDOSDate(time.Date(1988, 5, 1, 12, 0, 0, 0, time.UTC))
	copy(vd[off+0x18:off+0x1C], dt[:])
	vd[off+0x1E] = 0xC3
	copy(vd[off+0x21:off+0x25], dt[:])

	copy(img[2*apple2.BlockSize:], vd)
	copy(img[10*apple2.BlockSize:], txt)
	return img
}

func TestCLIApple2Commands(t *testing.T) {
	dir := t.TempDir()
	poPath := filepath.Join(dir, "demo.po")
	if err := os.WriteFile(poPath, makeTestProDOSImage(t), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. apple2 ls --json
	var out, errBuf bytes.Buffer
	if code := run([]string{"apple2", "ls", "--json", poPath}, &out, &errBuf); code != 0 {
		t.Fatalf("apple2 ls failed (%d): %s", code, errBuf.String())
	}
	var disk apple2.Disk
	if err := json.Unmarshal(out.Bytes(), &disk); err != nil {
		t.Fatalf("unmarshal ls: %v", err)
	}
	if disk.VolumeName != "DEMO" || len(disk.Entries) != 1 {
		t.Fatalf("ls got vol=%q entries=%d", disk.VolumeName, len(disk.Entries))
	}

	// 2. apple2 preview on disk entry
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"apple2", "preview", poPath, "READ.ME"}, &out, &errBuf); code != 0 {
		t.Fatalf("apple2 preview failed (%d): %s", code, errBuf.String())
	}
	if out.String() != "HI\nA2\n" {
		t.Fatalf("preview = %q, want %q", out.String(), "HI\nA2\n")
	}

	// 3. apple2 extract --naps
	extDir := filepath.Join(dir, "out")
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"apple2", "extract", "--to", extDir, "--naps", "--backend", "dotunderscore", poPath}, &out, &errBuf); code != 0 {
		t.Fatalf("apple2 extract failed (%d): %s", code, errBuf.String())
	}
	napsFile := filepath.Join(extDir, "READ.ME#040000")
	if _, err := os.Stat(napsFile); err != nil {
		t.Fatalf("expected NAPS file %s: %v", napsFile, err)
	}

	// 4. apple2 naps --import --rename
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"apple2", "naps", "--import", "--rename", "--backend", "dotunderscore", napsFile}, &out, &errBuf); code != 0 {
		t.Fatalf("apple2 naps failed (%d): %s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(extDir, "READ.ME")); err != nil {
		t.Fatalf("expected renamed file READ.ME: %v", err)
	}

	// 5. apple2 convert --to 2mg
	mgPath := filepath.Join(dir, "demo.2mg")
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"apple2", "convert", "--to", "2mg", "-o", mgPath, poPath}, &out, &errBuf); code != 0 {
		t.Fatalf("apple2 convert failed (%d): %s", code, errBuf.String())
	}
	d2, err := apple2.Open(mgPath)
	if err != nil || d2.Container != "2mg" || d2.VolumeName != "DEMO" {
		t.Fatalf("reopen 2mg: err=%v container=%q vol=%q", err, d2.Container, d2.VolumeName)
	}

	// 6. apple2 lookup
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"apple2", "lookup", "--json", "S16"}, &out, &errBuf); code != 0 {
		t.Fatalf("apple2 lookup failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "$B3") {
		t.Fatalf("lookup S16 missing $B3: %s", out.String())
	}

	// 7. prodos set with --created and --modified + prodos show warnings
	badNameFile := filepath.Join(dir, "TooLongFileNameForProDOS.txt")
	if err := os.WriteFile(badNameFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"prodos", "set", "--type", "$04", "--aux", "$0000", "--created", "1987-03-20", "--modified", "1991-07-04", "--backend", "dotunderscore", badNameFile}, &out, &errBuf); code != 0 {
		t.Fatalf("prodos set failed (%d): %s", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"prodos", "show", "--json", badNameFile}, &out, &errBuf); code != 0 {
		t.Fatalf("prodos show failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "1987-03-20") || !strings.Contains(out.String(), "ProDOS limit is 15") {
		t.Fatalf("prodos show missing dates or filename warning: %s", out.String())
	}
}

func TestAPIApple2Endpoints(t *testing.T) {
	dir := t.TempDir()
	poPath := filepath.Join(dir, "demo.po")
	if err := os.WriteFile(poPath, makeTestProDOSImage(t), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := serverConfig{Root: dir, Backend: fork.StyleDotUnderscore}
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	h := d.routes()

	// GET /api/apple2/ls
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/apple2/ls?path=demo.po", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "READ.ME") {
		t.Fatalf("ls status=%d body=%s", w.Code, w.Body.String())
	}

	// GET /api/apple2/preview
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/apple2/preview?path=demo.po&entry=READ.ME", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "HI\\nA2\\n") {
		t.Fatalf("preview status=%d body=%s", w.Code, w.Body.String())
	}

	// POST /api/apple2/extract
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/api/apple2/extract", strings.NewReader(`{"path":"demo.po","dest":"ext"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("extract status=%d body=%s", w.Code, w.Body.String())
	}

	// GET /api/prodos
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/prodos?path=ext/READ.ME", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "$04") {
		t.Fatalf("prodos status=%d body=%s", w.Code, w.Body.String())
	}

	// POST /api/apple2/convert
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/api/apple2/convert", strings.NewReader(`{"path":"demo.po","format":"2mg"}`)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "demo.2mg") {
		t.Fatalf("convert status=%d body=%s", w.Code, w.Body.String())
	}

	// PUT & GET /api/apple2/types + /api/apple2/lookup
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/apple2/types", strings.NewReader(`{"overrides":[{"file_type":"$F1","code":"TST","name":"Custom Test"}]}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("put types status=%d body=%s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/apple2/lookup?q=TST", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Custom Test") {
		t.Fatalf("lookup status=%d body=%s", w.Code, w.Body.String())
	}

	// GET /static/apple2.js
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/static/apple2.js", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("static apple2.js status=%d", w.Code)
	}
}
