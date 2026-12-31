package hfs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func TestIconRPreservationAndRoundTrip(t *testing.T) {
	if got := SanitizeComponent("Icon"); got != "Icon" {
		t.Fatalf("SanitizeComponent(Icon\r) = %q, want %q", got, "Icon")
	}

	// Build a Classic HFS image with a folder that has HasCustomIcon and an Icon file.
	var dirFI [32]byte
	binary.BigEndian.PutUint16(dirFI[8:10], uint16(fork.FlagHasCustomIcon))

	var iconFI [32]byte
	copy(iconFI[0:4], "icon")
	copy(iconFI[4:8], "MACS")
	binary.BigEndian.PutUint16(iconFI[8:10], uint16(fork.FlagIsInvisible))

	rsrcPayload := []byte("FAKE-ICN#-RESOURCE-FORK")
	items := []*srcItem{
		{isDir: true, cnid: rootCNID, parentCNID: 1, name: []byte("IconVol"), valence: 1, created: 1000, modified: 1000},
		{isDir: true, cnid: 16, parentCNID: rootCNID, name: []byte("CustomFolder"), valence: 1, finderInfo: dirFI, created: 1000, modified: 1000},
		{isDir: false, cnid: 17, parentCNID: 16, name: []byte("Icon"), rsrc: rsrcPayload, finderInfo: iconFI, created: 1000, modified: 1000},
	}
	imgBytes, _, err := buildClassicHFS(items, []byte("IconVol"), 18, 0, 1, 1, 1, 400*1024, 1000, 0, 0, false)
	if err != nil {
		t.Fatalf("buildClassicHFS: %v", err)
	}

	dir := t.TempDir()
	imgPath := filepath.Join(dir, "icons.dsk")
	if err := os.WriteFile(imgPath, imgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	v, err := Open(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "extracted")
	if _, err := v.Extract(outDir, "appledouble", ExtractOptions{}); err != nil {
		t.Fatalf("Extract: %v", err)
	}
	v.Close()

	iconPath := filepath.Join(outDir, "CustomFolder", "Icon")
	if _, err := os.Stat(iconPath); err != nil {
		t.Fatalf("Icon\r missing after extract: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "CustomFolder", "Icon_")); err == nil {
		t.Fatalf("Icon_ should not exist")
	}
	iconObj, err := fork.Load(iconPath)
	if err != nil {
		t.Fatalf("Load Icon\r: %v", err)
	}
	if !bytes.Equal(iconObj.Meta.ResourceFork, rsrcPayload) {
		t.Fatalf("Icon\r rsrc = %q, want %q", iconObj.Meta.ResourceFork, rsrcPayload)
	}
	if !iconObj.Meta.FinderInfo.HasFlag(fork.FlagIsInvisible) {
		t.Fatalf("Icon\r missing Invisible flag: 0x%04x", iconObj.Meta.FinderInfo.Flags())
	}

	folderObj, err := fork.Load(filepath.Join(outDir, "CustomFolder"))
	if err != nil {
		t.Fatalf("Load CustomFolder: %v", err)
	}
	if !folderObj.Meta.FinderInfo.HasFlag(fork.FlagHasCustomIcon) {
		t.Fatalf("CustomFolder missing HasCustomIcon flag: 0x%04x", folderObj.Meta.FinderInfo.Flags())
	}

	// Pack back and verify Icon and folder HasCustomIcon survive the round-trip.
	repacked := filepath.Join(dir, "repacked.dsk")
	if _, err := Create(outDir, repacked, CreateOptions{Backend: "appledouble", Size: "400K"}); err != nil {
		t.Fatalf("Create repacked: %v", err)
	}
	rv, err := Open(repacked)
	if err != nil {
		t.Fatal(err)
	}
	defer rv.Close()
	eIcon, ok := rv.FindEntry("CustomFolder/Icon")
	if !ok {
		t.Fatalf("repacked image missing CustomFolder/Icon\r; entries=%v", rv.List())
	}
	gotRsrc, err := rv.ReadFork(eIcon, true)
	if err != nil || !bytes.Equal(gotRsrc, rsrcPayload) {
		t.Fatalf("repacked Icon\r rsrc = %q (%v)", gotRsrc, err)
	}
	eDir, ok := rv.FindEntry("CustomFolder")
	if !ok {
		t.Fatalf("repacked image missing CustomFolder")
	}
	if binary.BigEndian.Uint16(eDir.FinderInfo[8:10])&uint16(fork.FlagHasCustomIcon) == 0 {
		t.Fatalf("repacked CustomFolder lost HasCustomIcon: %x", eDir.FinderInfo[:16])
	}

	// Verify Samba vfs_fruit Icon maps back to Icon when packing.
	sambaDir := filepath.Join(dir, "samba-src")
	if err := os.MkdirAll(filepath.Join(sambaDir, "FruitFolder"), 0o755); err != nil {
		t.Fatal(err)
	}
	fruitIcon := filepath.Join(sambaDir, "FruitFolder", SambaFruitIconName)
	if err := os.WriteFile(fruitIcon, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	sambaImg := filepath.Join(dir, "samba.dsk")
	if _, err := Create(sambaDir, sambaImg, CreateOptions{Backend: "plain", Size: "400K"}); err != nil {
		t.Fatalf("Create samba: %v", err)
	}
	sv, err := Open(sambaImg)
	if err != nil {
		t.Fatal(err)
	}
	defer sv.Close()
	if _, ok := sv.FindEntry("FruitFolder/Icon"); !ok {
		t.Fatalf("Samba Icon\uf00d did not map to Icon\r on pack; entries=%v", sv.List())
	}
}

func TestSelectiveExtract(t *testing.T) {
	img := buildImage("SelVol", sampleNodes())
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "disk.img")
	if err := os.WriteFile(imgPath, img, 0o644); err != nil {
		t.Fatal(err)
	}
	v, err := Open(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	// 1. Single file extraction.
	outFile := filepath.Join(dir, "single-file")
	res, err := v.Extract(outFile, "dotunderscore", ExtractOptions{Paths: []string{"Apps/Docs/Letter"}})
	if err != nil {
		t.Fatalf("Extract single file: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("expected 1 result, got %d", len(res))
	}
	data, err := os.ReadFile(filepath.Join(outFile, "Letter"))
	if err != nil || string(data) != "Dear Paul," {
		t.Fatalf("extracted Letter = %q (%v)", data, err)
	}
	if _, err := os.Stat(filepath.Join(outFile, "Read Me")); err == nil {
		t.Fatalf("unexpected Read Me extracted")
	}

	// 2. Single folder extraction (with nested file).
	outFolder := filepath.Join(dir, "single-folder")
	res, err = v.Extract(outFolder, "dotunderscore", ExtractOptions{Paths: []string{"Apps/Docs"}})
	if err != nil {
		t.Fatalf("Extract folder: %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("expected 2 results (Docs + Letter), got %d", len(res))
	}
	if _, err := os.Stat(filepath.Join(outFolder, "Docs", "Letter")); err != nil {
		t.Fatalf("Docs/Letter missing: %v", err)
	}

	// 3. Missing path returns error.
	if _, err := v.Extract(filepath.Join(dir, "missing"), "dotunderscore", ExtractOptions{Paths: []string{"NoSuch/File"}}); err == nil {
		t.Fatalf("expected error for missing path")
	}
}

func TestEditClassicHFSRaw(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "Orig.txt"), []byte("original data"), 0o644); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(dir, "work.dsk")
	if _, err := Create(srcDir, imgPath, CreateOptions{VolumeName: "WorkDisk", Size: "400K", Backend: "plain"}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Stamp synthetic boot blocks so we verify they are preserved across edits.
	rawBytes, err := os.ReadFile(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	rawBytes[0] = 0x4C // 'L'
	rawBytes[1] = 0x4B // 'K'
	copy(rawBytes[10:20], "BOOTMARKER")
	if err := os.WriteFile(imgPath, rawBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Mkdir nested with Parents.
	mres, err := Mkdir(imgPath, "Tools/Utils", EditOptions{Parents: true})
	if err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if mres.Path != "Tools/Utils" || mres.Folders != 2 {
		t.Fatalf("Mkdir result = %+v", mres)
	}
	// Duplicate mkdir without Parents fails with ErrExists.
	if _, err := Mkdir(imgPath, "Tools", EditOptions{}); !errors.Is(err, fork.ErrExists) {
		t.Fatalf("duplicate Mkdir err = %v, want ErrExists", err)
	}

	// 2. Prepare a local forked file with Type/Creator and Finder flags.
	addSrc := filepath.Join(dir, "MyApp")
	if err := os.WriteFile(addSrc, []byte("APP-DATA-FORK"), 0o644); err != nil {
		t.Fatal(err)
	}
	var fi fork.FinderInfo
	_ = fi.SetType("APPL")
	_ = fi.SetCreator("TEST")
	fi.SetFlags(uint16(fork.FlagHasBundle))
	if err := fork.WriteSidecar(addSrc, fork.StyleDotUnderscore, fork.Meta{
		FinderInfo:   fi,
		HasFinder:    true,
		ResourceFork: []byte("APP-RSRC-FORK"),
		HasResource:  true,
	}); err != nil {
		t.Fatal(err)
	}

	// AddFile into Tools/Utils.
	ares, err := AddFile(imgPath, addSrc, "Tools/Utils/MyApp", EditOptions{Backend: "dotunderscore"})
	if err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	if ares.Action != "added" || ares.Type != "APPL" || ares.Creator != "TEST" || ares.ResourceForkSize != 13 {
		t.Fatalf("AddFile result = %+v", ares)
	}

	// Duplicate AddFile without Overwrite fails with ErrExists.
	if _, err := AddFile(imgPath, addSrc, "Tools/Utils/MyApp", EditOptions{Backend: "dotunderscore"}); !errors.Is(err, fork.ErrExists) {
		t.Fatalf("duplicate AddFile err = %v, want ErrExists", err)
	}

	// Verify readback via Open.
	v, err := Open(imgPath)
	if err != nil {
		t.Fatalf("Open after AddFile: %v", err)
	}
	e, ok := v.FindEntry("Tools/Utils/MyApp")
	if !ok {
		t.Fatalf("added file not found in volume")
	}
	gotData, _ := v.ReadFork(e, false)
	gotRsrc, _ := v.ReadFork(e, true)
	if string(gotData) != "APP-DATA-FORK" || string(gotRsrc) != "APP-RSRC-FORK" || e.Type != "APPL" || e.Creator != "TEST" || e.Flags != uint16(fork.FlagHasBundle) {
		t.Fatalf("readback mismatch: data=%q rsrc=%q %s/%s flags=0x%04x", gotData, gotRsrc, e.Type, e.Creator, e.Flags)
	}
	if _, ok := v.FindEntry("Orig.txt"); !ok {
		t.Fatalf("original file Orig.txt lost")
	}
	v.Close()

	// 3. ReplaceFile.
	repSrc := filepath.Join(dir, "MyAppV2")
	if err := os.WriteFile(repSrc, []byte("APP-DATA-V2"), 0o644); err != nil {
		t.Fatal(err)
	}
	rres, err := ReplaceFile(imgPath, repSrc, "Tools/Utils/MyApp", EditOptions{Backend: "plain"})
	if err != nil {
		t.Fatalf("ReplaceFile: %v", err)
	}
	if rres.Action != "replaced" || rres.DataForkSize != 11 {
		t.Fatalf("ReplaceFile result = %+v", rres)
	}
	// ReplaceFile on nonexistent path returns fs.ErrNotExist.
	if _, err := ReplaceFile(imgPath, repSrc, "NoSuchFile", EditOptions{Backend: "plain"}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReplaceFile missing err = %v, want ErrNotExist", err)
	}

	// 4. Remove non-empty folder without Recursive fails.
	if _, err := Remove(imgPath, "Tools", EditOptions{}); err == nil {
		t.Fatalf("expected error removing non-empty folder without Recursive")
	}
	// Remove with Recursive succeeds.
	rmRes, err := Remove(imgPath, "Tools", EditOptions{Recursive: true})
	if err != nil {
		t.Fatalf("Remove recursive: %v", err)
	}
	if rmRes.Removed != 3 || rmRes.Files != 1 || rmRes.Folders != 0 {
		t.Fatalf("Remove result = %+v", rmRes)
	}

	// Verify boot blocks survived all edits.
	afterBytes, err := os.ReadFile(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if afterBytes[0] != 0x4C || afterBytes[1] != 0x4B || string(afterBytes[10:20]) != "BOOTMARKER" {
		t.Fatalf("boot blocks were not preserved")
	}

	// 5. Out-of-space edit fails cleanly without corrupting image.
	hugeSrc := filepath.Join(dir, "huge.bin")
	if err := os.WriteFile(hugeSrc, make([]byte, 512*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFile(imgPath, hugeSrc, "huge.bin", EditOptions{Backend: "plain"}); err == nil {
		t.Fatalf("expected out-of-space error")
	}
	v2, err := Open(imgPath)
	if err != nil {
		t.Fatalf("image corrupted after failed out-of-space edit: %v", err)
	}
	v2.Close()
}

func TestEditDC42AndAPM(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "Hello"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	// DC42
	dc42Path := filepath.Join(dir, "floppy.dc42")
	if _, err := Create(srcDir, dc42Path, CreateOptions{VolumeName: "Floppy", Size: "400K", Format: FormatDC42, Backend: "plain"}); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(dir, "Extra.txt")
	if err := os.WriteFile(extra, []byte("extra-dc42"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AddFile(dc42Path, extra, "Extra.txt", EditOptions{Backend: "plain"}); err != nil {
		t.Fatalf("AddFile dc42: %v", err)
	}
	dv, err := Open(dc42Path)
	if err != nil {
		t.Fatalf("Open edited dc42: %v", err)
	}
	if dv.Info().Container != ContainerDiskCopy {
		t.Fatalf("dc42 container = %q", dv.Info().Container)
	}
	if _, ok := dv.FindEntry("Extra.txt"); !ok {
		t.Fatalf("dc42 missing Extra.txt")
	}
	dv.Close()

	// APM
	rawVol := buildImage("APMVol", sampleNodes())
	apmBytes := wrapAPM(rawVol)
	apmPath := filepath.Join(dir, "disk.apm")
	if err := os.WriteFile(apmPath, apmBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Mkdir(apmPath, "NewDir", EditOptions{}); err != nil {
		t.Fatalf("Mkdir apm: %v", err)
	}
	av, err := Open(apmPath)
	if err != nil {
		t.Fatalf("Open edited apm: %v", err)
	}
	if av.Info().Container != ContainerAPM {
		t.Fatalf("apm container = %q", av.Info().Container)
	}
	if _, ok := av.FindEntry("NewDir"); !ok {
		t.Fatalf("apm missing NewDir")
	}
	av.Close()
}

func TestEditRejectsHFSPlus(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "plus.hfs")
	img, _, _ := buildSynthHFSPlus(sigHFSP)
	if err := os.WriteFile(p, img, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Mkdir(p, "Nope", EditOptions{}); err == nil {
		t.Fatalf("expected error editing HFS+ image")
	}
}
