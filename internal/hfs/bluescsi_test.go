package hfs

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func TestSanitizeBlueSCSILabelAndFilename(t *testing.T) {
	if got := SanitizeBlueSCSILabel("My Cool Apps! (v1.2)", BlueSCSIKindHD); got != "My_Cool_Apps_v1_2" {
		t.Fatalf("SanitizeBlueSCSILabel = %q", got)
	}
	if got := SanitizeBlueSCSILabel("   ", BlueSCSIKindCD); got != "MacCD" {
		t.Fatalf("empty CD label = %q", got)
	}
	name, sec, _, err := BlueSCSIFilename(BlueSCSIKindHD, 1, "Apps")
	if err != nil || name != "HD10_512_Apps.hda" || sec != 512 {
		t.Fatalf("HD filename = %q sec=%d err=%v", name, sec, err)
	}
	nameCD, secCD, _, err := BlueSCSIFilename(BlueSCSIKindCD, 3, "Disc")
	if err != nil || nameCD != "CD30_2048_Disc.iso" || secCD != 2048 {
		t.Fatalf("CD filename = %q sec=%d err=%v", nameCD, secCD, err)
	}
	for _, badID := range []int{-1, 7, 9} {
		if _, _, _, err := BlueSCSIFilename(BlueSCSIKindHD, badID, "Apps"); err == nil {
			t.Fatalf("expected error for SCSI ID %d", badID)
		}
	}
}

func TestPrepareBlueSCSIFolderRoundTripAndStripDesktop(t *testing.T) {
	srcDir := t.TempDir()
	outDir := t.TempDir()

	appPath := filepath.Join(srcDir, "TeachText")
	if err := os.WriteFile(appPath, []byte("data-fork-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	var fi fork.FinderInfo
	_ = fi.SetType("APPL")
	_ = fi.SetCreator("ttxt")
	if err := fork.StoreMeta(appPath, fork.BackendAppleDouble, fork.StyleDotUnderscore, fork.Meta{
		FinderInfo:   fi,
		HasFinder:    true,
		ResourceFork: []byte("RSRC-BYTES-12345"),
		HasResource:  true,
	}); err != nil {
		t.Fatal(err)
	}
	// Also place stale Desktop DB / Desktop DF at root to verify StripDesktop.
	if err := os.WriteFile(filepath.Join(srcDir, "Desktop DB"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "Desktop DF"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := PrepareBlueSCSI(srcDir, BlueSCSIOptions{
		OutDir:       outDir,
		Kind:         BlueSCSIKindHD,
		SCSIID:       1,
		SCSIIDSet:    true,
		Label:        "Apps",
		StripDesktop: true,
		Backend:      "dotunderscore",
	})
	if err != nil {
		t.Fatalf("PrepareBlueSCSI folder: %v", err)
	}
	if res.Filename != "HD10_512_Apps.hda" {
		t.Fatalf("filename = %q, want HD10_512_Apps.hda", res.Filename)
	}
	if res.ImageSize%512 != 0 {
		t.Fatalf("image size %d not 512-byte aligned", res.ImageSize)
	}

	v, err := Open(res.Output)
	if err != nil {
		t.Fatalf("hfs.Open(%s): %v", res.Output, err)
	}
	defer v.Close()

	entries := v.List()
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry (Desktop DB/DF stripped), got %d: %+v", len(entries), entries)
	}
	e := entries[0]
	if e.Name != "TeachText" || e.Type != "APPL" || e.Creator != "ttxt" || e.DataSize != 15 || e.RsrcSize != 16 {
		t.Fatalf("unexpected HFS entry: %+v", e)
	}
}

func TestPrepareBlueSCSIDC42ToHDAAndCDMode(t *testing.T) {
	work := t.TempDir()
	srcDir := filepath.Join(work, "FloppySrc")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "ReadMe"), []byte("Classic Floppy Content"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build a Disk Copy 4.2 (.dc42) image first.
	dc42Path := filepath.Join(work, "Floppy.dc42")
	if _, err := Create(srcDir, dc42Path, CreateOptions{
		VolumeName: "FloppyVol",
		Size:       "800K",
		Format:     FormatDC42,
	}); err != nil {
		t.Fatalf("Create dc42: %v", err)
	}

	outDir := filepath.Join(work, "sd")
	res, err := PrepareBlueSCSI(dc42Path, BlueSCSIOptions{
		OutDir:    outDir,
		Kind:      BlueSCSIKindHD,
		SCSIID:    2,
		SCSIIDSet: true,
		Label:     "Floppy",
	})
	if err != nil {
		t.Fatalf("PrepareBlueSCSI dc42 -> hda: %v", err)
	}
	if res.Filename != "HD20_512_Floppy.hda" || res.SourceContainer != ContainerDiskCopy {
		t.Fatalf("unexpected dc42 result: %+v", res)
	}
	v, err := Open(res.Output)
	if err != nil {
		t.Fatalf("Open HD20_512_Floppy.hda: %v", err)
	}
	defer v.Close()
	if v.Info().VolumeName != "FloppyVol" || len(v.List()) != 1 || v.List()[0].Name != "ReadMe" {
		t.Fatalf("unexpected HFS contents: vol=%q entries=%+v", v.Info().VolumeName, v.List())
	}

	// CD-ROM mode (.toast -> CD30_2048_Disc.iso, default SCSI ID 3, padded to 2048B sectors).
	toastPath := filepath.Join(work, "Disc.toast")
	rawCD := bytes.Repeat([]byte("CDDATA"), 500) // 3000 bytes -> pads to 4096 bytes
	if err := os.WriteFile(toastPath, rawCD, 0o644); err != nil {
		t.Fatal(err)
	}
	cdRes, err := PrepareBlueSCSI(toastPath, BlueSCSIOptions{
		OutDir: outDir,
		Kind:   BlueSCSIKindCD,
		Label:  "Disc",
	})
	if err != nil {
		t.Fatalf("PrepareBlueSCSI cd: %v", err)
	}
	if cdRes.Filename != "CD30_2048_Disc.iso" || cdRes.SCSIID != 3 || cdRes.SectorSize != 2048 {
		t.Fatalf("unexpected CD result: %+v", cdRes)
	}
	if cdRes.ImageSize != 4096 {
		t.Fatalf("expected 4096 padded CD image size, got %d", cdRes.ImageSize)
	}
}
