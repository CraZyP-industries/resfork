package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

func cli(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func mustCLI(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errb := cli(t, args...)
	if code != 0 {
		t.Fatalf("resfork %s: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, out, errb)
	}
	return out
}

func sampleFile() *codec.File {
	f := &codec.File{
		Name:         "Classic Doc",
		Type:         "TEXT",
		Creator:      "ttxt",
		Flags:        0x2000,
		DataFork:     []byte("Hello from a Classic Mac\r"),
		ResourceFork: bytes.Repeat([]byte{0x00, 0x01, 0x90, 0xff}, 64),
	}
	copy(f.FinderInfo[0:4], f.Type)
	copy(f.FinderInfo[4:8], f.Creator)
	binary.BigEndian.PutUint16(f.FinderInfo[8:10], f.Flags)
	f.HasFinder = true
	return f
}

func inspectOne(t *testing.T, path string) inspectJSON {
	t.Helper()
	out := mustCLI(t, "inspect", "--json", path)
	var arr []inspectJSON
	if err := json.Unmarshal([]byte(out), &arr); err != nil {
		t.Fatalf("bad json %q: %v", out, err)
	}
	if len(arr) != 1 {
		t.Fatalf("inspect returned %d items", len(arr))
	}
	return arr[0]
}

func TestVersionAndUsage(t *testing.T) {
	if out := mustCLI(t, "version"); !strings.HasPrefix(out, "resfork ") {
		t.Fatalf("version output %q", out)
	}
	if code, _, _ := cli(t); code != 2 {
		t.Fatalf("no args exit = %d", code)
	}
	if code, _, _ := cli(t, "bogus"); code != 2 {
		t.Fatalf("bogus exit = %d", code)
	}
}

func TestUnpackPackRoundTrip(t *testing.T) {
	want := sampleFile()
	containers := map[string][]byte{
		"Classic Doc.bin": codec.EncodeMacBinary(want),
		"Classic Doc.hqx": codec.EncodeBinHex(want),
		"Classic Doc.as":  codec.EncodeAppleSingle(want),
	}
	for _, backend := range []string{"xattr", "dotunderscore", "appledouble"} {
		for name, data := range containers {
			t.Run(backend+"/"+filepath.Ext(name), func(t *testing.T) {
				dir := t.TempDir()
				src := filepath.Join(dir, name)
				if err := os.WriteFile(src, data, 0o644); err != nil {
					t.Fatal(err)
				}
				outDir := filepath.Join(dir, "out")
				args := []string{"unpack", "--out", outDir, "--backend", backend, src}
				if backend != "xattr" {
					args = []string{"unpack", "--out", outDir, "--backend", backend, src}
				}
				if backend == "xattr" && !fork.XattrSupported(dir) {
					t.Skip("no xattr support")
				}
				mustCLI(t, args...)
				live := filepath.Join(outDir, "Classic Doc")
				got, err := os.ReadFile(live)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, want.DataFork) {
					t.Fatalf("data fork differs")
				}
				j := inspectOne(t, live)
				expectBackend := backend
				if backend == "dotunderscore" {
					expectBackend = "appledouble"
				}
				if backend == "appledouble" {
					expectBackend = "appledouble"
				}
				if j.Backend != expectBackend {
					t.Errorf("backend = %s, want %s", j.Backend, expectBackend)
				}
				if j.Type != "TEXT" || j.Creator != "ttxt" || j.FinderFlags != "0x2000" {
					t.Errorf("metadata = %+v", j)
				}
				if j.ResourceForkSize != int64(len(want.ResourceFork)) || j.DataForkSize != int64(len(want.DataFork)) {
					t.Errorf("sizes = %+v", j)
				}
				// Refuses to overwrite without --force.
				if code, _, _ := cli(t, args...); code == 0 {
					t.Errorf("unpack overwrote without --force")
				}

				packDir := filepath.Join(dir, "packed")
				mustCLI(t, "pack", "--out", packDir, live)
				packed, err := os.ReadFile(filepath.Join(packDir, "Classic Doc.bin"))
				if err != nil {
					t.Fatal(err)
				}
				f, err := codec.DecodeMacBinary(packed)
				if err != nil {
					t.Fatal(err)
				}
				if f.Version != "MacBinary III" || !bytes.Equal(f.DataFork, want.DataFork) ||
					!bytes.Equal(f.ResourceFork, want.ResourceFork) || f.Type != "TEXT" || f.Creator != "ttxt" || f.Flags != 0x2000 {
					t.Fatalf("packed file mismatch: %+v", f.Version)
				}
			})
		}
	}
}

func TestUnpackDryRunAndSidecarInputs(t *testing.T) {
	dir := t.TempDir()
	want := sampleFile()
	src := filepath.Join(dir, "Classic Doc.bin")
	os.WriteFile(src, codec.EncodeMacBinary(want), 0o644)
	out := mustCLI(t, "unpack", "--dry-run", src)
	if !strings.Contains(out, "would unpack") {
		t.Fatalf("dry run output %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "Classic Doc")); err == nil {
		t.Fatal("dry run wrote output")
	}

	// macOS ._ sidecar plus data file.
	live := filepath.Join(dir, "Doc2")
	os.WriteFile(live, want.DataFork, 0o644)
	if err := fork.WriteSidecar(live, fork.StyleDotUnderscore, fork.Meta{
		FinderInfo: fork.FinderInfo{Raw: want.FinderInfo}, HasFinder: true,
		ResourceFork: want.ResourceFork, HasResource: true,
	}); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "fromsidecar")
	mustCLI(t, "unpack", "--out", outDir, "--backend", "appledouble", filepath.Join(dir, "._Doc2"))
	j := inspectOne(t, filepath.Join(outDir, "Doc2"))
	if j.Type != "TEXT" || j.ResourceForkSize != int64(len(want.ResourceFork)) {
		t.Fatalf("sidecar unpack: %+v", j)
	}

	// Corrupt container fails.
	bad := filepath.Join(dir, "bad.bin")
	b := codec.EncodeMacBinary(want)
	b[70] ^= 1
	os.WriteFile(bad, b, 0o644)
	if code, _, _ := cli(t, "unpack", "--out", outDir, bad); code == 0 {
		t.Fatal("corrupt MacBinary unpacked")
	}
}

func TestSetAndFixTC(t *testing.T) {
	dir := t.TempDir()
	if !fork.XattrSupported(dir) {
		t.Skip("no xattr support")
	}
	sit := filepath.Join(dir, "game.sit")
	os.WriteFile(sit, append([]byte("StuffIt (c)1997- Aladdin"), make([]byte, 64)...), 0o644)
	txt := filepath.Join(dir, "Read Me.TXT")
	os.WriteFile(txt, []byte("hello"), 0o644)
	cpt := filepath.Join(dir, "old.cpt")
	os.WriteFile(cpt, []byte{1, 2, 3}, 0o644)
	unknown := filepath.Join(dir, "mystery.zzz")
	os.WriteFile(unknown, []byte("???"), 0o644)

	out := mustCLI(t, "fix-tc", "--dry-run", "-r", dir)
	if !strings.Contains(out, "would fix") {
		t.Fatalf("dry run: %q", out)
	}
	if j := inspectOne(t, sit); j.HasFinderInfo {
		t.Fatal("dry run wrote metadata")
	}

	mustCLI(t, "fix-tc", "-r", dir)
	if j := inspectOne(t, sit); j.Type != "SITD" || j.Creator != "SIT!" {
		t.Fatalf("sit: %+v", j)
	}
	if j := inspectOne(t, txt); j.Type != "TEXT" || j.Creator != "ttxt" {
		t.Fatalf("txt: %+v", j)
	}
	if j := inspectOne(t, cpt); j.Type != "PACT" || j.Creator != "CPCT" {
		t.Fatalf("cpt: %+v", j)
	}
	if j := inspectOne(t, unknown); j.HasFinderInfo {
		t.Fatalf("unknown file was changed: %+v", j)
	}

	// Existing codes are kept unless --force.
	mustCLI(t, "set-tc", "--type", "APPL", "--creator", "aust", "--flags", "0x2000", cpt)
	mustCLI(t, "fix-tc", cpt)
	if j := inspectOne(t, cpt); j.Type != "APPL" || j.Creator != "aust" || j.FinderFlags != "0x2000" {
		t.Fatalf("cpt overwritten without force: %+v", j)
	}
	mustCLI(t, "fix-tc", "--force", cpt)
	if j := inspectOne(t, cpt); j.Type != "PACT" || j.Creator != "CPCT" || j.FinderFlags != "0x2000" {
		t.Fatalf("force did not fix or lost flags: %+v", j)
	}

	// Blank codes count as missing.
	mustCLI(t, "set-tc", "--type", "????", "--creator", "????", txt)
	mustCLI(t, "fix-tc", "--only-missing", txt)
	if j := inspectOne(t, txt); j.Type != "TEXT" {
		t.Fatalf("blank not fixed: %+v", j)
	}

	// Custom rules win.
	rules := filepath.Join(dir, "rules.json")
	os.WriteFile(rules, []byte(`{"rules":[{"extensions":[".zzz"],"type":"ZZZZ","creator":"CUST"}]}`), 0o644)
	mustCLI(t, "fix-tc", "--rules", rules, unknown)
	if j := inspectOne(t, unknown); j.Type != "ZZZZ" || j.Creator != "CUST" {
		t.Fatalf("custom rule: %+v", j)
	}

	if code, _, _ := cli(t, "set-tc", "--type", "TOOLONG", sit); code == 0 {
		t.Fatal("bad type accepted")
	}
	// Flags after paths.
	mustCLI(t, "inspect", sit, "--json")
}

func TestMigrateAndAudit(t *testing.T) {
	for _, style := range []string{fork.StyleDotUnderscore, fork.StyleAppleDouble} {
		t.Run(style, func(t *testing.T) {
			dir := t.TempDir()
			if !fork.XattrSupported(dir) {
				t.Skip("no xattr support")
			}
			sub := filepath.Join(dir, "sub")
			os.MkdirAll(sub, 0o755)
			want := sampleFile()
			a := filepath.Join(dir, "Classic Doc")
			b := filepath.Join(sub, "Nested")
			os.WriteFile(a, want.DataFork, 0o644)
			os.WriteFile(b, want.DataFork, 0o644)
			plain := filepath.Join(dir, "plain.txt")
			os.WriteFile(plain, []byte("no metadata"), 0o644)
			for _, p := range []string{a, b} {
				if err := fork.WriteSidecar(p, style, fork.Meta{
					FinderInfo: fork.FinderInfo{Raw: want.FinderInfo}, HasFinder: true,
					ResourceFork: want.ResourceFork, HasResource: true,
				}); err != nil {
					t.Fatal(err)
				}
			}
			// Orphan sidecar and corrupt sidecar.
			orphan := filepath.Join(dir, "._gone")
			os.WriteFile(orphan, fork.NewSidecar(fork.FinderInfo{}, nil).Encode(), 0o644)
			corrupt := filepath.Join(dir, "._Classic Doc.bad")
			os.WriteFile(corrupt, []byte("\x00\x05\x16\x07garbage"), 0o644)

			from := "auto"
			out := mustCLI(t, "audit", "--json", "-r", dir)
			var rep auditReport
			if err := json.Unmarshal([]byte(out), &rep); err != nil {
				t.Fatal(err)
			}
			if rep.Counts["orphaned_sidecar"] < 2 {
				t.Errorf("orphans = %d, report %+v", rep.Counts["orphaned_sidecar"], rep.Counts)
			}
			if rep.Counts["corrupt_appledouble"] < 1 {
				t.Errorf("corrupt not reported: %+v", rep.Counts)
			}
			if rep.Counts["missing_type_creator"] < 1 {
				t.Errorf("missing type/creator not reported: %+v", rep.Counts)
			}

			out = mustCLI(t, "migrate", "--from", from, "--to", "xattr", "--dry-run", "-r", dir)
			if !strings.Contains(out, "would migrate") {
				t.Fatalf("dry run: %q", out)
			}
			if _, _, ok := fork.FindSidecar(a); !ok {
				t.Fatal("dry run removed sidecar?")
			}
			if j := inspectOne(t, a); j.Backend != "appledouble" {
				t.Fatalf("dry run changed backend: %s", j.Backend)
			}

			mustCLI(t, "migrate", "--from", from, "--to", "xattr", "--cleanup", "-r", dir)
			for _, p := range []string{a, b} {
				j := inspectOne(t, p)
				if j.Backend != "xattr" || j.Type != "TEXT" || j.Creator != "ttxt" || j.ResourceForkSize != int64(len(want.ResourceFork)) {
					t.Fatalf("after migrate %s: %+v", p, j)
				}
				if _, _, ok := fork.FindSidecar(p); ok {
					t.Fatalf("sidecar for %s not cleaned up", p)
				}
			}
			if _, err := os.Stat(orphan); err != nil {
				t.Fatal("orphan sidecar should be left in place")
			}
		})
	}
}

func TestMigrateToAppleDouble(t *testing.T) {
	dir := t.TempDir()
	want := sampleFile()
	p := filepath.Join(dir, "Classic Doc")
	os.WriteFile(p, want.DataFork, 0o644)
	fork.WriteSidecar(p, fork.StyleDotUnderscore, fork.Meta{
		FinderInfo: fork.FinderInfo{Raw: want.FinderInfo}, HasFinder: true,
		ResourceFork: want.ResourceFork, HasResource: true,
	})
	mustCLI(t, "migrate", "--from", "dotunderscore", "--to", "appledouble", "--cleanup", dir)
	if _, err := os.Stat(filepath.Join(dir, ".AppleDouble", "Classic Doc")); err != nil {
		t.Fatalf(".AppleDouble sidecar missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "._Classic Doc")); err == nil {
		t.Fatal("._ sidecar not cleaned up")
	}
	j := inspectOne(t, p)
	if j.Backend != "appledouble" || j.ResourceForkSize != int64(len(want.ResourceFork)) || j.Type != "TEXT" {
		t.Fatalf("inspect: %+v", j)
	}
	mustCLI(t, "audit", "-r", dir)
}

func TestInspectLargeMacBinary(t *testing.T) {
	dir := t.TempDir()
	want := sampleFile()
	want.DataFork = bytes.Repeat([]byte("0123456789abcdef"), 4096) // 64 KiB, well past the 8 KiB probe
	p := filepath.Join(dir, "big.bin")
	os.WriteFile(p, codec.EncodeMacBinary(want), 0o644)
	j := inspectOne(t, p)
	if j.Backend != "macbinary" || j.DataForkSize != int64(len(want.DataFork)) || j.ResourceForkSize != int64(len(want.ResourceFork)) {
		t.Fatalf("inspect: %+v", j)
	}
}

func TestFixTCSidecarBackend(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "disk.dsk")
	d := make([]byte, 4096)
	copy(d[1024:], "BD")
	os.WriteFile(p, d, 0o644)
	mustCLI(t, "fix-tc", "--backend", "dotunderscore", p)
	j := inspectOne(t, p)
	if j.Backend != "appledouble" || j.Type != "dImg" || j.Creator != "ddsk" {
		t.Fatalf("inspect: %+v", j)
	}
	if _, err := os.Stat(filepath.Join(dir, "._disk.dsk")); err != nil {
		t.Fatal("sidecar not written")
	}
}
