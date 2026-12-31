package archive

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func TestDetectNewFormats(t *testing.T) {
	cases := []struct {
		name string
		head []byte
		want string
		ok   bool
	}{
		{"a.zip", []byte("PK\x03\x04rest"), FormatZip, true},
		{"a.ZIP", []byte("PK\x05\x06"), FormatZip, true},
		{"a.docx", []byte("PK\x03\x04rest"), "", false},
		{"a.zip", []byte("not a zip"), "", false},
		{"a.dd", []byte("DDAR\x00\x00\x00\x07"), FormatDiskDoubler, true},
		{"noext", []byte("DDA2\x00>"), FormatDiskDoubler, true},
		{"file.txt", []byte{0xAB, 0xCD, 0x00, 0x54, 0, 0}, FormatDiskDoubler, true},
		{"a.pit", []byte("PMag\x07"), FormatPackIt, true},
		{"a.pit", []byte("PMa4"), FormatPackIt, true},
		{"broken.dd", []byte("????"), FormatDiskDoubler, true},
		{"broken.pit", []byte("????"), FormatPackIt, true},
	}
	for _, c := range cases {
		got, ok := DetectName(c.name, c.head, int64(len(c.head)))
		if got != c.want || ok != c.ok {
			t.Errorf("DetectName(%q, %q) = %q,%v want %q,%v", c.name, c.head, got, ok, c.want, c.ok)
		}
	}
	if NeedsUnar(FormatZip) || !NeedsUnar(FormatDiskDoubler) {
		t.Errorf("NeedsUnar wrong")
	}
}

type zipItem struct {
	name string
	data []byte
	mode os.FileMode
}

func makeZip(t *testing.T, path string, items []zipItem) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, it := range items {
		h := &zip.FileHeader{Name: it.name, Method: zip.Deflate}
		if it.mode != 0 {
			h.SetMode(it.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(it.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUnpackMacZip(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "mac.zip")
	makeZip(t, zp, []zipItem{
		{"Docs/", nil, os.ModeDir | 0o755},
		{"Docs/Read Me", []byte("hello mac\r"), 0},
		{"__MACOSX/Docs/._Read Me", sidecar(t, "TEXT", "ttxt", 0, []byte("resource-bytes")), 0},
		{"Picture", nil, 0},
		{"__MACOSX/._Picture", sidecar(t, "PICT", "GKON", 0, []byte("pict-rsrc")), 0},
		{"__MACOSX/._Docs", sidecar(t, "    ", "    ", 0, nil), 0},
		{"__MACOSX/.DS_Store", []byte("junk"), 0},
		{"plain.txt", []byte("plain"), 0},
	})
	out := filepath.Join(dir, "out")
	// ZIP unpacking must not need unar.
	res, err := Unpack(zp, Options{OutDir: out, Backend: "dotunderscore", SidecarStyle: "dotunderscore", Unar: filepath.Join(dir, "no-such-unar")})
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != FormatZip || res.Files != 3 {
		t.Fatalf("result = %+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "Docs", "Read Me")); string(b) != "hello mac\r" {
		t.Errorf("data = %q", b)
	}
	obj, err := fork.Load(filepath.Join(out, "Docs", "Read Me"))
	if err != nil {
		t.Fatal(err)
	}
	if obj.Meta.FinderInfo.Type() != "TEXT" || obj.Meta.FinderInfo.Creator() != "ttxt" || string(obj.Meta.ResourceFork) != "resource-bytes" {
		t.Errorf("Read Me meta = %+v", obj.Meta)
	}
	pic, err := fork.Load(filepath.Join(out, "Picture"))
	if err != nil {
		t.Fatal(err)
	}
	if pic.Meta.FinderInfo.Type() != "PICT" || string(pic.Meta.ResourceFork) != "pict-rsrc" {
		t.Errorf("Picture meta = %+v", pic.Meta)
	}
	for _, bad := range []string{"__MACOSX", ".DS_Store", "Docs/._Read Me"} {
		if _, err := os.Lstat(filepath.Join(out, bad)); err == nil && bad != "Docs/._Read Me" {
			t.Errorf("unexpected %s in output", bad)
		}
	}
}

func TestUnpackMacZipRejectsEscapesAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "evil.zip")
	makeZip(t, zp, []zipItem{{"../escape.txt", []byte("x"), 0}})
	if _, err := Unpack(zp, Options{OutDir: filepath.Join(dir, "o1"), Backend: "dotunderscore"}); err == nil {
		t.Error("zip slip entry accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.txt")); err == nil {
		t.Error("escaped file written")
	}
	zp2 := filepath.Join(dir, "link.zip")
	makeZip(t, zp2, []zipItem{{"link", []byte("/etc/passwd"), os.ModeSymlink | 0o777}})
	if _, err := Unpack(zp2, Options{OutDir: filepath.Join(dir, "o2"), Backend: "dotunderscore"}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("symlink entry: %v", err)
	}
	zp3 := filepath.Join(dir, "meta.zip")
	makeZip(t, zp3, []zipItem{{"__MACOSX/../../._x", sidecar(t, "TEXT", "ttxt", 0, nil), 0}, {"x", []byte("x"), 0}})
	if _, err := Unpack(zp3, Options{OutDir: filepath.Join(dir, "o3"), Backend: "dotunderscore"}); err == nil {
		t.Error("escaping __MACOSX entry accepted")
	}
}

func TestMacZipRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "My Folder")
	if err := os.MkdirAll(filepath.Join(src, "Sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(src, "Sub", "Read Me"), []byte("hello\r"), 0o644)
	os.WriteFile(filepath.Join(src, "Sub", "._Read Me"), sidecar(t, "TEXT", "ttxt", 0x0100, []byte("rsrc")), 0o644)
	os.WriteFile(filepath.Join(src, "App"), []byte("app"), 0o644)
	os.WriteFile(filepath.Join(src, "._App"), sidecar(t, "APPL", "TEST", 0, []byte("app-rsrc")), 0o644)
	os.WriteFile(filepath.Join(src, "plain"), []byte("plain"), 0o644)

	var buf bytes.Buffer
	br, err := WriteMacZip(&buf, src)
	if err != nil {
		t.Fatal(err)
	}
	if br.Files != 3 || br.Folders != 1 || br.ResourceBytes != int64(len("rsrc")+len("app-rsrc")) {
		t.Errorf("bundle = %+v", br)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"My Folder/", "My Folder/Sub/Read Me", "__MACOSX/My Folder/Sub/._Read Me", "__MACOSX/My Folder/._App", "My Folder/plain"} {
		if !names[want] {
			t.Errorf("zip missing %q; got %v", want, names)
		}
	}
	if names["__MACOSX/My Folder/._plain"] {
		t.Error("plain file got an AppleDouble entry")
	}

	zp := filepath.Join(dir, "round.zip")
	os.WriteFile(zp, buf.Bytes(), 0o644)
	out := filepath.Join(dir, "out")
	if _, err := Unpack(zp, Options{OutDir: out, Backend: "dotunderscore", SidecarStyle: "dotunderscore"}); err != nil {
		t.Fatal(err)
	}
	obj, err := fork.Load(filepath.Join(out, "My Folder", "Sub", "Read Me"))
	if err != nil {
		t.Fatal(err)
	}
	if string(obj.Meta.ResourceFork) != "rsrc" || obj.Meta.FinderInfo.Type() != "TEXT" || obj.Meta.FinderInfo.Flags() != 0x0100 {
		t.Errorf("round trip meta = %+v", obj.Meta)
	}
}

func TestUnpackDiskDoublerAndPackIt(t *testing.T) {
	if _, err := exec.LookPath("unar"); err != nil {
		t.Skip("unar not installed")
	}
	dir := t.TempDir()
	dd := filepath.Join(dir, "sample.dd")
	b, err := os.ReadFile(filepath.Join("testdata", "diskdoubler-dda.dd"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(dd, b, 0o644)
	res, err := Unpack(dd, Options{OutDir: filepath.Join(dir, "dd"), Backend: "dotunderscore", SidecarStyle: "dotunderscore"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != FormatDiskDoubler || res.Files != 7 {
		t.Errorf("dd result format=%s files=%d", res.Format, res.Files)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "dd", "testfile.txt")); string(got) != "Hello World\n" && len(got) != 12 {
		t.Errorf("dd testfile.txt = %q", got)
	}
	pic, err := fork.Load(filepath.Join(dir, "dd", "testfile.PICT"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pic.Meta.ResourceFork) == 0 {
		t.Error("dd PICT lost its resource fork")
	}

	pit := filepath.Join(dir, "sample.pit")
	b, err = os.ReadFile(filepath.Join("testdata", "packit-stored.pit"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(pit, b, 0o644)
	res, err = Unpack(pit, Options{OutDir: filepath.Join(dir, "pit"), Backend: "dotunderscore", SidecarStyle: "dotunderscore"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != FormatPackIt || res.Files != 2 {
		t.Errorf("pit result format=%s files=%d", res.Format, res.Files)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "pit", "Read Me")); string(got) != "hello packit\r" {
		t.Errorf("pit Read Me = %q", got)
	}
	app, err := fork.Load(filepath.Join(dir, "pit", "App"))
	if err != nil {
		t.Fatal(err)
	}
	if app.Meta.FinderInfo.Type() != "APPL" || string(app.Meta.ResourceFork) != "\x00\x01\x02rsrc" {
		t.Errorf("pit App meta = %+v rsrc=%q", app.Meta.FinderInfo, app.Meta.ResourceFork)
	}
}
