package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/hfs"
)

func TestCLISetCommentAndInspect(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "readme.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"set-comment", "--backend", "dotunderscore", "--comment", "Saved from Mac", "--json", p}, &out, &errBuf); code != 0 {
		t.Fatalf("set-comment failed (%d): %s", code, errBuf.String())
	}
	out.Reset()
	if code := run([]string{"inspect", "--json", p}, &out, &errBuf); code != 0 {
		t.Fatalf("inspect failed (%d): %s", code, errBuf.String())
	}
	var items []inspectJSON
	if err := json.Unmarshal(out.Bytes(), &items); err != nil || len(items) != 1 || items[0].Comment != "Saved from Mac" {
		t.Fatalf("inspect JSON = %s (err=%v)", out.String(), err)
	}

	// Clear comment.
	out.Reset()
	if code := run([]string{"set-comment", "--backend", "dotunderscore", "--clear", p}, &out, &errBuf); code != 0 {
		t.Fatalf("set-comment --clear failed (%d): %s", code, errBuf.String())
	}
	out.Reset()
	if code := run([]string{"inspect", "--json", p}, &out, &errBuf); code != 0 {
		t.Fatalf("inspect failed (%d): %s", code, errBuf.String())
	}
	items = nil
	if err := json.Unmarshal(out.Bytes(), &items); err != nil || items[0].Comment != "" {
		t.Fatalf("expected cleared comment, got %s", out.String())
	}
}

func TestCLIHFSSelectiveExtractAndEdit(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "Keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(dir, "test.dsk")
	if _, err := hfs.Create(srcDir, img, hfs.CreateOptions{VolumeName: "EditTest", Size: "400K", Backend: "plain"}); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"hfs", "mkdir", "-p", img, "Apps/Games"}, &out, &errBuf); code != 0 {
		t.Fatalf("hfs mkdir failed: %s", errBuf.String())
	}
	localFile := filepath.Join(dir, "NewFile.txt")
	if err := os.WriteFile(localFile, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"hfs", "add", "--backend", "plain", img, localFile, "Apps/Games/NewFile.txt"}, &out, &errBuf); code != 0 {
		t.Fatalf("hfs add failed: %s", errBuf.String())
	}
	localV2 := filepath.Join(dir, "NewFileV2.txt")
	if err := os.WriteFile(localV2, []byte("v2-updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"hfs", "replace", "--backend", "plain", img, localV2, "Apps/Games/NewFile.txt"}, &out, &errBuf); code != 0 {
		t.Fatalf("hfs replace failed: %s", errBuf.String())
	}

	// Selective extract of just Apps/Games/NewFile.txt.
	selOut := filepath.Join(dir, "sel")
	if code := run([]string{"hfs", "extract", "--out", selOut, "--backend", "dotunderscore", img, "Apps/Games/NewFile.txt"}, &out, &errBuf); code != 0 {
		t.Fatalf("hfs extract selective failed: %s", errBuf.String())
	}
	got, err := os.ReadFile(filepath.Join(selOut, "NewFile.txt"))
	if err != nil || string(got) != "v2-updated" {
		t.Fatalf("selective extract = %q (%v)", got, err)
	}
	if _, err := os.Stat(filepath.Join(selOut, "Keep.txt")); err == nil {
		t.Fatalf("unexpected Keep.txt extracted")
	}

	// Remove Apps recursively.
	if code := run([]string{"hfs", "rm", "-r", img, "Apps"}, &out, &errBuf); code != 0 {
		t.Fatalf("hfs rm failed: %s", errBuf.String())
	}
	v, err := hfs.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if len(v.List()) != 1 || v.List()[0].Name != "Keep.txt" {
		t.Fatalf("unexpected remaining entries: %+v", v.List())
	}
}

func TestAPICommentAndHFSEdit(t *testing.T) {
	root := t.TempDir()
	fPath := filepath.Join(root, "doc.txt")
	if err := os.WriteFile(fPath, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	srcDir := filepath.Join(root, "seed")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "A.txt"), []byte("aaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(root, "disk.dsk")
	if _, err := hfs.Create(srcDir, imgPath, hfs.CreateOptions{VolumeName: "APIVol", Size: "400K", Backend: "plain"}); err != nil {
		t.Fatal(err)
	}

	d := newTestDaemon(t, root, false, "")
	mux := d.routes()

	postJSON := func(url, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Set and inspect Finder comment.
	rec := postJSON("/api/set-comment", `{"path":"doc.txt","comment":"API comment","backend":"dotunderscore"}`)
	if rec.Code != 200 {
		t.Fatalf("set-comment status %d: %s", rec.Code, rec.Body.String())
	}
	ireq := httptest.NewRequest(http.MethodGet, "/api/inspect?path=doc.txt", nil)
	irec := httptest.NewRecorder()
	mux.ServeHTTP(irec, ireq)
	if irec.Code != 200 || !strings.Contains(irec.Body.String(), "API comment") {
		t.Fatalf("inspect after set-comment (%d): %s", irec.Code, irec.Body.String())
	}

	// 2. HFS mkdir, add, conflict, replace, selective extract, rm.
	if rec := postJSON("/api/hfs/mkdir", `{"path":"disk.dsk","entry":"Sub/Deep","parents":true}`); rec.Code != 200 {
		t.Fatalf("hfs/mkdir (%d): %s", rec.Code, rec.Body.String())
	}
	if rec := postJSON("/api/hfs/add", `{"path":"disk.dsk","src":"doc.txt","dst":"Sub/Deep/doc.txt","backend":"dotunderscore"}`); rec.Code != 200 {
		t.Fatalf("hfs/add (%d): %s", rec.Code, rec.Body.String())
	}
	if rec := postJSON("/api/hfs/add", `{"path":"disk.dsk","src":"doc.txt","dst":"Sub/Deep/doc.txt","backend":"dotunderscore"}`); rec.Code != 409 {
		t.Fatalf("hfs/add duplicate status = %d, want 409", rec.Code)
	}
	if rec := postJSON("/api/hfs/replace", `{"path":"disk.dsk","src":"doc.txt","dst":"Sub/Deep/doc.txt","backend":"plain"}`); rec.Code != 200 {
		t.Fatalf("hfs/replace (%d): %s", rec.Code, rec.Body.String())
	}
	if rec := postJSON("/api/hfs/extract", `{"path":"disk.dsk","entry":"Sub/Deep/doc.txt","out":"picked","backend":"dotunderscore"}`); rec.Code != 200 {
		t.Fatalf("hfs/extract single (%d): %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "picked", "doc.txt")); err != nil {
		t.Fatalf("picked/doc.txt missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "picked", "A.txt")); err == nil {
		t.Fatalf("unexpected A.txt in selective extract")
	}
	if rec := postJSON("/api/hfs/rm", `{"path":"disk.dsk","entry":"Sub","recursive":false}`); rec.Code != 400 {
		t.Fatalf("hfs/rm non-empty without recursive = %d, want 400", rec.Code)
	}
	if rec := postJSON("/api/hfs/rm", `{"path":"disk.dsk","entry":"Sub","recursive":true}`); rec.Code != 200 {
		t.Fatalf("hfs/rm recursive (%d): %s", rec.Code, rec.Body.String())
	}

	// 3. Read-only mode blocks comment & HFS edit endpoints.
	ro := newTestDaemon(t, root, true, "")
	roMux := ro.routes()
	for _, tc := range []struct{ url, body string }{
		{"/api/set-comment", `{"path":"doc.txt","comment":"blocked"}`},
		{"/api/hfs/mkdir", `{"path":"disk.dsk","entry":"Blocked"}`},
		{"/api/hfs/add", `{"path":"disk.dsk","src":"doc.txt","dst":"blocked.txt"}`},
		{"/api/hfs/rm", `{"path":"disk.dsk","entry":"A.txt"}`},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.url, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		roMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("read-only %s = %d, want 403", tc.url, rec.Code)
		}
	}
}
