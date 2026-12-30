package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func runRF(t *testing.T, args ...string) (string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return out.String() + errb.String(), code
}

func TestProDOSSetAndShow(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "BIN")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runRF(t, "prodos", "set", "--type", "$06", "--aux", "$2000", "--backend", "appledouble", p)
	if code != 0 {
		t.Fatalf("set failed: %s", out)
	}
	ad, err := fork.ReadSidecar(fork.SidecarPathFor(p, fork.StyleAppleDouble))
	if err != nil {
		t.Fatal(err)
	}
	d, ok := ad.Get(fork.IDProDOSInfo)
	if !ok || !bytes.Equal(d, fork.ProDOSInfo{Access: 0xC3, FileType: 6, AuxType: 0x2000}.Encode()) {
		t.Fatalf("entry 11 = %x ok=%v", d, ok)
	}
	fi, _ := ad.FinderInfo()
	if fi.Type() != "p\x06\x20\x00" || fi.Creator() != "pdos" {
		t.Fatalf("finder = %q/%q", fi.Type(), fi.Creator())
	}
	out, code = runRF(t, "prodos", "show", p)
	if code != 0 || !strings.Contains(out, "type $06 aux $2000") {
		t.Fatalf("show: %s", out)
	}
}

func TestProDOSRepairDryRunThenApply(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "ONLY")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Sidecar with entry 11 only.
	ad := fork.NewSidecar(fork.FinderInfo{}, nil)
	ad.Remove(fork.IDFinderInfo)
	rec := fork.ProDOSInfo{Access: 0xC3, FileType: 0xFC, AuxType: 0x1234}
	ad.Set(fork.IDProDOSInfo, rec.Encode())
	sp := fork.SidecarPathFor(p, fork.StyleAppleDouble)
	if err := os.MkdirAll(filepath.Dir(sp), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sp, ad.Encode(), 0o644); err != nil {
		t.Fatal(err)
	}

	out, _ := runRF(t, "audit", dir)
	if !strings.Contains(out, "prodos_record_only") {
		t.Fatalf("audit missed record-only file: %s", out)
	}
	if strings.Contains(out, "missing_type_creator") {
		t.Fatalf("Apple II file reported as missing Type/Creator: %s", out)
	}

	out, code := runRF(t, "prodos", "repair", dir)
	if code != 0 || !strings.Contains(out, "dry run") || !strings.Contains(out, "would add matching pdos Finder info") {
		t.Fatalf("dry run: %s", out)
	}
	ad2, _ := fork.ReadSidecar(sp)
	if _, ok := ad2.FinderInfo(); ok {
		t.Fatal("dry run wrote Finder info")
	}

	out, code = runRF(t, "prodos", "repair", "--apply", dir)
	if code != 0 {
		t.Fatalf("apply: %s", out)
	}
	ad3, _ := fork.ReadSidecar(sp)
	fi, ok := ad3.FinderInfo()
	if !ok || fi.Creator() != "pdos" || !fork.FinderMatchesProDOS(fi, rec) {
		t.Fatalf("repair did not add pdos Finder info: %q/%q", fi.Type(), fi.Creator())
	}
	if _, err := os.Stat(filepath.Join(dir, ".resfork-prodos-backup")); err != nil {
		t.Fatal("no backup written")
	}
	out, _ = runRF(t, "audit", dir)
	if strings.Contains(out, "prodos_") {
		t.Fatalf("audit still reports ProDOS issue: %s", out)
	}
}

func TestProDOSMismatchPrefersFinder(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "DIFF")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := finderPdos(0x06, 0x2000)
	ad := fork.NewSidecar(f, nil)
	ad.Set(fork.IDProDOSInfo, fork.ProDOSInfo{Access: 0xC3, FileType: 0x04, AuxType: 0}.Encode())
	sp := fork.SidecarPathFor(p, fork.StyleDotUnderscore)
	if err := os.WriteFile(sp, ad.Encode(), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _ := runRF(t, "audit", dir)
	if !strings.Contains(out, "prodos_mismatch") {
		t.Fatalf("audit: %s", out)
	}
	if _, code := runRF(t, "prodos", "repair", "--apply", dir); code != 0 {
		t.Fatal("apply failed")
	}
	ad2, _ := fork.ReadSidecar(sp)
	d, _ := ad2.Get(fork.IDProDOSInfo)
	got, _ := fork.DecodeProDOSInfo(d)
	if got.FileType != 0x06 || got.AuxType != 0x2000 || got.Access != 0xC3 {
		t.Fatalf("record = %+v", got)
	}
}

func finderPdos(ft uint16, aux uint32) fork.FinderInfo {
	return fork.ApplyProDOSFinder(fork.FinderInfo{}, fork.ProDOSInfo{FileType: ft, AuxType: aux})
}

func TestFixTCSkipsAppleII(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "TEXT.TXT")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Apple II file whose Finder creator is blank but which has a ProDOS record.
	ad := fork.NewSidecar(fork.FinderInfo{}, nil)
	ad.Set(fork.IDProDOSInfo, fork.ProDOSInfo{Access: 0xC3, FileType: 4}.Encode())
	sp := fork.SidecarPathFor(p, fork.StyleDotUnderscore)
	if err := os.WriteFile(sp, ad.Encode(), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runRF(t, "fix-tc", "--force", p)
	if code != 0 || !strings.Contains(out, "Apple II file") {
		t.Fatalf("fix-tc: %s", out)
	}
	ad2, _ := fork.ReadSidecar(sp)
	if fi, ok := ad2.FinderInfo(); ok && fi.Creator() != "" && fi.Creator() != "\x00\x00\x00\x00" {
		t.Fatalf("fix-tc changed Apple II file: %q/%q", fi.Type(), fi.Creator())
	}
}

func TestMigrateKeepsProDOS(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "MIG")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := fork.ProDOSInfo{Access: 0x21, FileType: 0xB3, AuxType: 0}
	if err := fork.StoreMeta(p, fork.BackendAppleDouble, fork.StyleAppleDouble, fork.Meta{
		FinderInfo: finderPdos(0xB3, 0), HasFinder: true, ProDOS: rec, HasProDOS: true,
	}); err != nil {
		t.Fatal(err)
	}
	if !fork.XattrSupported(p) {
		t.Skip("no xattr")
	}
	out, code := runRF(t, "migrate", "--to", "xattr", "--cleanup", dir)
	if code != 0 {
		t.Fatalf("migrate: %s", out)
	}
	if _, err := os.Stat(fork.SidecarPathFor(p, fork.StyleAppleDouble)); !os.IsNotExist(err) {
		t.Fatal("source sidecar not cleaned up")
	}
	obj, err := fork.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !obj.Meta.HasProDOS || obj.Meta.ProDOS != rec || obj.Meta.ProDOSSource != "xattr" {
		t.Fatalf("migrated record = %+v source %s", obj.Meta.ProDOS, obj.Meta.ProDOSSource)
	}
	md, _, _ := fork.RawMetadataXattr(p)
	if len(md) != fork.NetatalkEASize {
		t.Fatalf("metadata xattr size %d", len(md))
	}
}

func TestAppleSingleKeepsProDOS(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "AS")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := fork.ProDOSInfo{Access: 0xC3, FileType: 0x06, AuxType: 0x0801}
	if err := fork.StoreMeta(p, fork.BackendAppleDouble, fork.StyleDotUnderscore, fork.Meta{
		FinderInfo: finderPdos(0x06, 0x0801), HasFinder: true, ProDOS: rec, HasProDOS: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, code := runRF(t, "pack", "--format", "applesingle", p); code != 0 {
		t.Fatal("pack failed")
	}
	outDir := filepath.Join(dir, "out")
	out, code := runRF(t, "unpack", "--out", outDir, "--backend", "appledouble", "--sidecar-style", "appledouble", p+".as")
	if code != 0 {
		t.Fatalf("unpack: %s", out)
	}
	obj, err := fork.Load(filepath.Join(outDir, "AS"))
	if err != nil {
		t.Fatal(err)
	}
	if !obj.Meta.HasProDOS || obj.Meta.ProDOS != rec {
		t.Fatalf("unpacked record = %+v found=%v", obj.Meta.ProDOS, obj.Meta.HasProDOS)
	}
}
