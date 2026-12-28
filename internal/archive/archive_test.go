package archive

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func classicSit() []byte {
	b := make([]byte, 22)
	copy(b, "SIT!")
	copy(b[10:], "rLau")
	return b
}

// compactPro builds a minimal Compact Pro archive with one stored file.
func compactPro(name string) []byte {
	data := []byte("hello")
	hdr := make([]byte, 8)
	hdr[0] = 1
	off := 8 + len(data)
	binary.BigEndian.PutUint32(hdr[4:], uint32(off))
	var cat []byte
	cat = append(cat, 0, 1) // one entry
	cat = append(cat, 0)    // no comment
	cat = append(cat, byte(len(name)))
	cat = append(cat, name...)
	meta := make([]byte, 45)
	copy(meta[5:9], "TEXT")
	copy(meta[9:13], "ttxt")
	cat = append(cat, meta...)
	crc := crc32.Update(0xffffffff, crc32.IEEETable, cat) ^ 0xffffffff
	out := append(hdr, data...)
	var c [4]byte
	binary.BigEndian.PutUint32(c[:], crc)
	out = append(out, c[:]...)
	return append(out, cat...)
}

func TestDetectMagic(t *testing.T) {
	st65 := classicSit()
	copy(st65, "ST65")
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"classic", classicSit(), FormatStuffIt},
		{"installer", st65, FormatStuffIt},
		{"sit5", []byte("StuffIt (c)1997-2\x002\x00 Aladdin Systems"), FormatStuffIt5},
		{"sitx", []byte("StuffIt!\xa0\xc9"), FormatStuffItX},
		{"sitx-alt", []byte("StuffIt?\xa0\xc9"), FormatStuffItX},
		{"cpt", compactPro("Read Me"), FormatCompact},
		{"text", []byte("hello world, not an archive"), ""},
		{"macbinary-ish", make([]byte, 128), ""},
		{"short", []byte("SIT!"), ""},
	}
	for _, c := range cases {
		if got := DetectMagic(c.data, int64(len(c.data))); got != c.want {
			t.Errorf("%s: DetectMagic = %q, want %q", c.name, got, c.want)
		}
	}
	// A corrupt Compact Pro catalog fails the CRC check.
	bad := compactPro("Read Me")
	bad[len(bad)-1] ^= 0xff
	if got := DetectMagic(bad, int64(len(bad))); got != "" {
		t.Errorf("corrupt cpt detected as %q", got)
	}
}

func TestDetectNameExtension(t *testing.T) {
	plain := []byte("application code, archive in resource fork")
	for _, n := range []string{"Game.sit", "GAME.SIT", "x.sitx", "Installer.sea", "files.cpt"} {
		if _, ok := DetectName(n, plain, int64(len(plain))); !ok {
			t.Errorf("%s: extension not detected", n)
		}
	}
	for _, n := range []string{"readme.txt", "file.bin", "._archive.sit", "sit"} {
		if f, ok := DetectName(n, plain, int64(len(plain))); ok {
			t.Errorf("%s: wrongly detected as %s", n, f)
		}
	}
	// Magic beats a missing extension.
	if f, ok := DetectName("download", classicSit(), 22); !ok || f != FormatStuffIt {
		t.Errorf("extensionless sit: %q %v", f, ok)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a.sit")
	if err := os.WriteFile(p, classicSit(), 0o644); err != nil {
		t.Fatal(err)
	}
	if f, ok := Detect(p); !ok || f != FormatStuffIt {
		t.Errorf("Detect file = %q %v", f, ok)
	}
	if _, ok := Detect(dir); ok {
		t.Error("directory detected as archive")
	}
}

func TestSafeJoin(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"../evil", "a/../../evil", "/etc/passwd", "..", "a/..", "", ".", "a//b"} {
		if p, err := safeJoin(root, rel); err == nil {
			t.Errorf("safeJoin(%q) = %q, want error", rel, p)
		}
	}
	p, err := safeJoin(root, "Folder/Sub/file.txt")
	if err != nil || p != filepath.Join(root, "Folder", "Sub", "file.txt") {
		t.Errorf("safeJoin good path = %q, %v", p, err)
	}
}

func TestFindUnarMissing(t *testing.T) {
	t.Setenv("RESFORK_UNAR", "")
	t.Setenv("PATH", t.TempDir())
	_, err := FindUnar("")
	if !errors.Is(err, ErrUnarMissing) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "apt install unar") {
		t.Errorf("error not actionable: %v", err)
	}
	if _, err := FindUnar(filepath.Join(t.TempDir(), "nope")); !errors.Is(err, ErrUnarMissing) {
		t.Errorf("bad configured path err = %v", err)
	}
}

// mockUnar writes an executable shell script that imitates unar. body runs
// with $out set to the -o directory and $archive to the last argument.
func mockUnar(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell mock")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "unar")
	script := "#!/bin/sh\n" +
		"out=.\n" +
		"while [ $# -gt 1 ]; do\n" +
		"  case \"$1\" in\n" +
		"    -o) out=\"$2\"; shift;;\n" +
		"    -forks) shift;;\n" +
		"  esac\n" +
		"  shift\n" +
		"done\n" +
		"archive=\"$1\"\n" +
		body + "\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func sidecar(t *testing.T, typ, crea string, flags uint16, rsrc []byte) []byte {
	t.Helper()
	var fi fork.FinderInfo
	if err := fi.SetType(typ); err != nil {
		t.Fatal(err)
	}
	if err := fi.SetCreator(crea); err != nil {
		t.Fatal(err)
	}
	fi.SetFlags(flags)
	return fork.NewSidecar(fi, rsrc).Encode()
}

func writeArchive(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, classicSit(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func TestUnpackImportsAppleDouble(t *testing.T) {
	for _, backend := range []string{"dotunderscore", "appledouble", "xattr"} {
		t.Run(backend, func(t *testing.T) {
			txtAD := sidecar(t, "TEXT", "ttxt", 0x0100, []byte("rsrc-text"))
			imgAD := sidecar(t, "PICT", "GKON", 0x0500, []byte("rsrc-image"))
			mock := mockUnar(t, "mkdir -p \"$out/Folder\"\n"+
				"printf 'hello world\\n' > \"$out/Folder/Read Me\"\n"+
				"printf %s "+b64(txtAD)+" | base64 -d > \"$out/Folder/._Read Me\"\n"+
				"printf %s "+b64(imgAD)+" | base64 -d > \"$out/._Picture\"\n"+
				"printf 'plain' > \"$out/plain.dat\"\n")
			src := t.TempDir()
			arc := writeArchive(t, src, "sample.sit")
			out := filepath.Join(src, "out")
			res, err := Unpack(arc, Options{OutDir: out, Backend: backend, SidecarStyle: backend, Unar: mock})
			if err != nil {
				t.Fatal(err)
			}
			if res.Format != FormatStuffIt || res.Files != 3 || res.Folders != 1 {
				t.Fatalf("result = %+v", res)
			}
			got, _ := os.ReadFile(filepath.Join(out, "Folder", "Read Me"))
			if string(got) != "hello world\n" {
				t.Errorf("data fork = %q", got)
			}
			if _, err := os.Lstat(filepath.Join(out, "Folder", "._Read Me")); err == nil && backend == "xattr" && fork.XattrSupported(out) {
				// Small resource forks fit in xattrs, so no sidecar expected.
				if m, found, _ := fork.ReadXattrMeta(filepath.Join(out, "Folder", "Read Me")); found && m.HasResource {
					t.Errorf("unexpected sidecar alongside xattr metadata")
				}
			}
			check := func(path, typ, crea string, rsrc int) {
				obj, err := fork.Load(path)
				if err != nil {
					t.Fatalf("%s: %v", path, err)
				}
				if !obj.Meta.HasFinder || obj.Meta.FinderInfo.Type() != typ || obj.Meta.FinderInfo.Creator() != crea {
					t.Errorf("%s: finder = %v %q/%q (backend %s)", path, obj.Meta.HasFinder, obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator(), obj.Backend)
				}
				if len(obj.Meta.ResourceFork) != rsrc {
					t.Errorf("%s: resource fork %d bytes, want %d (backend %s)", path, len(obj.Meta.ResourceFork), rsrc, obj.Backend)
				}
				if backend != "xattr" {
					wantStyle := backend
					if obj.Backend != fork.BackendAppleDouble || obj.SidecarStyle != wantStyle {
						t.Errorf("%s: backend %s/%s, want appledouble/%s", path, obj.Backend, obj.SidecarStyle, wantStyle)
					}
				}
			}
			check(filepath.Join(out, "Folder", "Read Me"), "TEXT", "ttxt", len("rsrc-text"))
			// Resource-only file: unar wrote only "._Picture".
			pic := filepath.Join(out, "Picture")
			st, err := os.Stat(pic)
			if err != nil {
				t.Fatalf("resource-only file missing: %v", err)
			}
			if st.Size() != 0 {
				t.Errorf("resource-only data fork size %d", st.Size())
			}
			check(pic, "PICT", "GKON", len("rsrc-image"))
			if _, err := os.Stat(filepath.Join(out, "plain.dat")); err != nil {
				t.Errorf("plain file missing: %v", err)
			}
			// Sidecars from the archive must not be imported as files.
			for _, e := range res.Entries {
				if strings.HasPrefix(filepath.Base(e.Path), "._") {
					t.Errorf("sidecar listed as entry: %s", e.Path)
				}
			}

			// Second run without --force refuses to overwrite.
			if _, err := Unpack(arc, Options{OutDir: out, Backend: backend, SidecarStyle: backend, Unar: mock}); err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Errorf("overwrite without force: %v", err)
			}
			if _, err := Unpack(arc, Options{OutDir: out, Backend: backend, SidecarStyle: backend, Unar: mock, Force: true}); err != nil {
				t.Errorf("force: %v", err)
			}
		})
	}
}

func TestUnpackDryRunWritesNothing(t *testing.T) {
	mock := mockUnar(t, "printf 'x' > \"$out/file.txt\"\n")
	src := t.TempDir()
	arc := writeArchive(t, src, "sample.sit")
	out := filepath.Join(src, "out")
	res, err := Unpack(arc, Options{OutDir: out, Backend: "dotunderscore", DryRun: true, Unar: mock})
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 1 || res.Entries[0].Action != "would_extract" {
		t.Errorf("dry run result %+v", res)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("dry run created output directory")
	}
}

func TestUnpackRejectsSymlinksAndEscapes(t *testing.T) {
	src := t.TempDir()
	arc := writeArchive(t, src, "sample.sit")

	mock := mockUnar(t, "printf 'x' > \"$out/ok.txt\"\nln -s /etc/passwd \"$out/link\"\n")
	out := filepath.Join(src, "out1")
	if _, err := Unpack(arc, Options{OutDir: out, Backend: "dotunderscore", Unar: mock}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("symlink entry: err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "ok.txt")); err == nil {
		t.Error("files written even though archive contained a symlink")
	}

	// Existing symlink inside the output directory must not be followed.
	outside := t.TempDir()
	out2 := filepath.Join(src, "out2")
	if err := os.MkdirAll(out2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(out2, "Folder")); err != nil {
		t.Fatal(err)
	}
	mock2 := mockUnar(t, "mkdir -p \"$out/Folder\"\nprintf 'x' > \"$out/Folder/evil.txt\"\n")
	if _, err := Unpack(arc, Options{OutDir: out2, Backend: "dotunderscore", Unar: mock2}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("symlinked folder: err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "evil.txt")); err == nil {
		t.Error("wrote through symlink outside output directory")
	}

	// unar failure is reported.
	mock3 := mockUnar(t, "echo 'Archive parsing failed!' >&2\nexit 1\n")
	if _, err := Unpack(arc, Options{OutDir: filepath.Join(src, "out3"), Unar: mock3}); err == nil || !strings.Contains(err.Error(), "Archive parsing failed!") {
		t.Errorf("unar failure: err = %v", err)
	}
}

func TestUnpackMissingUnar(t *testing.T) {
	t.Setenv("RESFORK_UNAR", "")
	t.Setenv("PATH", t.TempDir())
	src := t.TempDir()
	arc := writeArchive(t, src, "sample.sit")
	_, err := Unpack(arc, Options{OutDir: filepath.Join(src, "out")})
	if !errors.Is(err, ErrUnarMissing) {
		t.Fatalf("err = %v", err)
	}
}

// TestRealUnar runs the system unar on a real archive when RESFORK_TEST_SIT
// points at one (optional; skipped otherwise).
func TestRealUnar(t *testing.T) {
	sample := os.Getenv("RESFORK_TEST_SIT")
	if sample == "" {
		t.Skip("RESFORK_TEST_SIT not set")
	}
	if _, err := FindUnar(""); err != nil {
		t.Skip("unar not installed")
	}
	out := t.TempDir()
	res, err := Unpack(sample, Options{OutDir: out, Backend: "dotunderscore"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Files == 0 {
		t.Fatal("no files extracted")
	}
}
