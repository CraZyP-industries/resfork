package main

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/hfs"
)

func adSidecar(t *testing.T, typ, crea string, rsrc []byte) []byte {
	t.Helper()
	var fi fork.FinderInfo
	if err := fi.SetType(typ); err != nil {
		t.Fatal(err)
	}
	if err := fi.SetCreator(crea); err != nil {
		t.Fatal(err)
	}
	return fork.NewSidecar(fi, rsrc).Encode()
}

// macFolder makes a folder with sidecar metadata (works on any filesystem).
func macFolder(t *testing.T, dir string) string {
	t.Helper()
	src := filepath.Join(dir, "My Folder")
	if err := os.MkdirAll(filepath.Join(src, "Sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"Sub/Read Me":   []byte("hello mac\r"),
		"Sub/._Read Me": adSidecar(t, "TEXT", "ttxt", []byte("read-me-rsrc")),
		"App":           []byte("app-data"),
		"._App":         adSidecar(t, "APPL", "TEST", []byte("app-rsrc")),
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(n)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return src
}

func zipNames(t *testing.T, b []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = data
	}
	return out
}

func checkImage(t *testing.T, img string) {
	t.Helper()
	v, err := hfs.Open(img)
	if err != nil {
		t.Fatalf("open %s: %v", img, err)
	}
	defer v.Close()
	found := map[string]hfs.Entry{}
	for _, e := range v.List() {
		found[e.Path] = e
	}
	var readMe *hfs.Entry
	for p, e := range found {
		if strings.HasSuffix(p, "Read Me") {
			ee := e
			readMe = &ee
		}
	}
	if readMe == nil {
		t.Fatalf("Read Me missing from image; entries %v", found)
	}
	if readMe.RsrcSize != int64(len("read-me-rsrc")) || readMe.Type != "TEXT" {
		t.Errorf("Read Me in image: rsrc=%d type=%q", readMe.RsrcSize, readMe.Type)
	}
}

func TestBundleCLI(t *testing.T) {
	dir := t.TempDir()
	src := macFolder(t, dir)
	mustCLI(t, "bundle", src)
	zb, err := os.ReadFile(src + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	names := zipNames(t, zb)
	if _, ok := names["__MACOSX/My Folder/Sub/._Read Me"]; !ok {
		t.Errorf("zip lacks AppleDouble entry: %v", names)
	}
	if code, _, errb := cli(t, "bundle", src); code == 0 || !strings.Contains(errb, "already exists") {
		t.Errorf("overwrite without force: code %d %s", code, errb)
	}
	mustCLI(t, "bundle", "--force", src)

	mustCLI(t, "bundle", "--format", "hfs", src)
	checkImage(t, src+".dsk")
	mustCLI(t, "bundle", "--format", "hfs", "--image-format", "dc42", "--out", filepath.Join(dir, "x.dc42"), src)
	checkImage(t, filepath.Join(dir, "x.dc42"))

	code, out, _ := cli(t, "bundle", "--out", "-", src)
	if code != 0 || !strings.HasPrefix(out, "PK") {
		t.Errorf("stdout bundle: code %d prefix %q", code, out[:min(4, len(out))])
	}
	if code, _, _ := cli(t, "bundle", "--format", "tar", src); code == 0 {
		t.Error("bad format accepted")
	}
}

func TestRepackCLI(t *testing.T) {
	if _, err := exec.LookPath("unar"); err != nil {
		t.Skip("unar not installed")
	}
	dir := t.TempDir()
	pit, err := os.ReadFile(filepath.Join("..", "..", "internal", "archive", "testdata", "packit-stored.pit"))
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "archive.pit")
	os.WriteFile(src, pit, 0o644)
	mustCLI(t, "repack", src)
	v, err := hfs.Open(filepath.Join(dir, "archive.dsk"))
	if err != nil {
		t.Fatal(err)
	}
	var app *hfs.Entry
	for _, e := range v.List() {
		if e.Name == "App" {
			ee := e
			app = &ee
		}
	}
	v.Close()
	if app == nil || app.RsrcSize != 7 || app.Type != "APPL" {
		t.Errorf("repacked App = %+v", app)
	}

	mustCLI(t, "repack", "--format", "zip", src)
	zb, _ := os.ReadFile(filepath.Join(dir, "archive.zip"))
	names := zipNames(t, zb)
	if _, ok := names["__MACOSX/archive/._App"]; !ok {
		t.Errorf("repacked zip entries: %v", keys(names))
	}

	// Round trip: the Mac ZIP made by bundle can be repacked to HFS.
	folder := macFolder(t, dir)
	mustCLI(t, "bundle", folder)
	mustCLI(t, "repack", "--out", filepath.Join(dir, "fromzip.dsk"), folder+".zip")
	checkImage(t, filepath.Join(dir, "fromzip.dsk"))

	plain := filepath.Join(dir, "plain.txt")
	os.WriteFile(plain, []byte("x"), 0o644)
	if code, _, errb := cli(t, "repack", plain); code == 0 || !strings.Contains(errb, "not a") {
		t.Errorf("non-archive repack: %d %s", code, errb)
	}
}

func keys(m map[string][]byte) []string {
	var k []string
	for s := range m {
		k = append(k, s)
	}
	return k
}

func TestBundleAndRepackAPI(t *testing.T) {
	root := t.TempDir()
	macFolder(t, root)
	rootReal, _ := filepath.EvalSymlinks(root)
	d := &daemon{root: rootReal, cfg: serverConfig{Root: rootReal, Backend: "appledouble", ReadOnly: true}}
	ts := httptest.NewServer(d.routes())
	t.Cleanup(ts.Close)

	get := func(u string) (*http.Response, []byte) {
		resp, err := http.Get(ts.URL + u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, b
	}
	resp, b := get("/api/bundle?path=My%20Folder")
	if resp.StatusCode != 200 || !bytes.HasPrefix(b, []byte("PK")) {
		t.Fatalf("bundle zip: %d %s", resp.StatusCode, b)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "My%20Folder.zip") {
		t.Errorf("content-disposition %q", cd)
	}
	if _, ok := zipNames(t, b)["__MACOSX/My Folder/._App"]; !ok {
		t.Error("API zip lacks AppleDouble entry")
	}
	resp, b = get("/api/bundle?format=hfs&path=My%20Folder")
	if resp.StatusCode != 200 {
		t.Fatalf("bundle hfs: %d %s", resp.StatusCode, b)
	}
	img := filepath.Join(t.TempDir(), "a.dsk")
	os.WriteFile(img, b, 0o644)
	checkImage(t, img)

	if resp, _ := get("/api/bundle?path=My%20Folder/App"); resp.StatusCode != 400 {
		t.Errorf("bundle of file: %d", resp.StatusCode)
	}
	if resp, _ := get("/api/bundle?path=" + url.QueryEscape(filepath.Dir(rootReal))); resp.StatusCode == 200 {
		t.Error("bundle escaped root")
	}

	if _, err := exec.LookPath("unar"); err == nil {
		pit, _ := os.ReadFile(filepath.Join("..", "..", "internal", "archive", "testdata", "packit-stored.pit"))
		os.WriteFile(filepath.Join(rootReal, "a.pit"), pit, 0o644)
		resp, b = get("/api/repack?path=a.pit")
		if resp.StatusCode != 200 {
			t.Fatalf("repack: %d %s", resp.StatusCode, b)
		}
		img := filepath.Join(t.TempDir(), "r.dsk")
		os.WriteFile(img, b, 0o644)
		if v, err := hfs.Open(img); err != nil {
			t.Errorf("repack image: %v", err)
		} else {
			v.Close()
		}
	}
	// Repack downloads leave nothing behind on the share.
	if _, err := os.Stat(filepath.Join(rootReal, "a.dsk")); err == nil {
		t.Error("repack wrote into the share")
	}

}
