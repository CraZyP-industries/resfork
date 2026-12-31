package hfs

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func TestCreateHFSPlusRoundTrip(t *testing.T) {
	src := t.TempDir()
	sub := filepath.Join(src, "Subfolder With A Long Name Exceeding Thirty One Characters")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	// File 1: root file with data fork, resource fork, Type/Creator, and Finder flags.
	f1 := filepath.Join(src, "MacApp With Long Filename Beyond 31 Bytes.txt")
	data1 := []byte("Hello from ResFork HFS+ writer!\n")
	rsrc1 := bytes.Repeat([]byte{0xDE, 0xAD, 0xBE, 0xEF}, 64)
	if err := os.WriteFile(f1, data1, 0o644); err != nil {
		t.Fatal(err)
	}
	var fi fork.FinderInfo
	fi.SetType("TEXT")
	fi.SetCreator("ttxt")
	fi.SetFlags(0x0100)
	if err := fork.WriteSidecar(f1, fork.StyleDotUnderscore, fork.Meta{
		HasFinder:    true,
		FinderInfo:   fi,
		HasResource:  true,
		ResourceFork: rsrc1,
	}); err != nil {
		t.Fatal(err)
	}

	// File 2: nested file with only data fork.
	f2 := filepath.Join(sub, "Notes.md")
	data2 := []byte("Nested HFS+ file content")
	if err := os.WriteFile(f2, data2, 0o644); err != nil {
		t.Fatal(err)
	}

	outImg := filepath.Join(t.TempDir(), "test.hfsp.img")
	res, err := Create(src, outImg, CreateOptions{
		VolumeName: "ResFork HFS+ Volume",
		Filesystem: CreateFSHFSPlus,
		Backend:    fork.StyleDotUnderscore,
	})
	if err != nil {
		t.Fatalf("Create HFS+ failed: %v", err)
	}
	if res.Filesystem != FilesystemHFSPlus {
		t.Fatalf("expected filesystem %q, got %q", FilesystemHFSPlus, res.Filesystem)
	}
	if res.Files != 2 || res.Folders != 1 {
		t.Fatalf("unexpected counts: %+v", res)
	}

	// Read back with ResFork's own HFS+ reader.
	v, err := Open(outImg)
	if err != nil {
		t.Fatalf("Open HFS+ failed: %v", err)
	}
	defer v.Close()
	info := v.Info()
	if info.Filesystem != FilesystemHFSPlus {
		t.Fatalf("reader got filesystem %q, want %q", info.Filesystem, FilesystemHFSPlus)
	}
	if info.VolumeName != "ResFork HFS+ Volume" {
		t.Fatalf("volume name = %q, want %q", info.VolumeName, "ResFork HFS+ Volume")
	}

	entries := v.List()
	var foundF1, foundF2 bool
	for _, e := range entries {
		if !e.IsDir && e.Name == "MacApp With Long Filename Beyond 31 Bytes.txt" {
			foundF1 = true
			if e.Type != "TEXT" || e.Creator != "ttxt" || e.Flags != 0x0100 {
				t.Fatalf("f1 meta mismatch: type=%q creator=%q flags=0x%04x", e.Type, e.Creator, e.Flags)
			}
			gotData, err := v.ReadFork(e, false)
			if err != nil || !bytes.Equal(gotData, data1) {
				t.Fatalf("f1 data fork mismatch: err=%v len=%d", err, len(gotData))
			}
			gotRsrc, err := v.ReadFork(e, true)
			if err != nil || !bytes.Equal(gotRsrc, rsrc1) {
				t.Fatalf("f1 rsrc fork mismatch: err=%v len=%d", err, len(gotRsrc))
			}
		}
		if !e.IsDir && e.Name == "Notes.md" {
			foundF2 = true
			gotData, err := v.ReadFork(e, false)
			if err != nil || !bytes.Equal(gotData, data2) {
				t.Fatalf("f2 data fork mismatch: err=%v", err)
			}
		}
	}
	if !foundF1 || !foundF2 {
		t.Fatalf("missing files in HFS+ listing: foundF1=%v foundF2=%v entries=%d", foundF1, foundF2, len(entries))
	}

	// Independent check with hpfsck if installed.
	if fls, err := exec.LookPath("fls"); err == nil {
		out, err := exec.Command(fls, "-r", outImg).CombinedOutput()
		if err != nil {
			t.Fatalf("sleuthkit fls failed on created HFS+ image: %v\n%s", err, string(out))
		}
		if !strings.Contains(string(out), "MacApp With Long Filename Beyond 31 Bytes.txt") || !strings.Contains(string(out), "Notes.md") {
			t.Fatalf("sleuthkit fls missing expected files:\n%s", string(out))
		}
	}
	if sevenZ, err := exec.LookPath("7z"); err == nil {
		out, err := exec.Command(sevenZ, "t", outImg).CombinedOutput()
		if err != nil {
			t.Fatalf("7z test failed on created HFS+ image: %v\n%s", err, string(out))
		}
	}
}

func TestCreateHFSPlusMultiNodeBTree(t *testing.T) {
	src := t.TempDir()
	// 120 files => 240+ catalog records => forces multi-level HFS+ Catalog B-tree (>1 4KB leaf node).
	for i := 0; i < 120; i++ {
		p := filepath.Join(src, fmt.Sprintf("File_%03d_LongerNameToFillLeafNodes.bin", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("payload-%03d", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outImg := filepath.Join(t.TempDir(), "multi.hfsp.img")
	res, err := Create(src, outImg, CreateOptions{
		VolumeName: "MultiNode",
		Filesystem: CreateFSHFSPlus,
		Size:       "2M",
	})
	if err != nil {
		t.Fatalf("Create multi-node HFS+ failed: %v", err)
	}
	if res.Files != 120 {
		t.Fatalf("expected 120 files, got %d", res.Files)
	}
	v, err := Open(outImg)
	if err != nil {
		t.Fatalf("Open multi-node HFS+ failed: %v", err)
	}
	defer v.Close()
	if got := len(v.List()); got != 120 {
		t.Fatalf("expected 120 entries, got %d", got)
	}
	if fls, err := exec.LookPath("fls"); err == nil {
		out, err := exec.Command(fls, "-r", outImg).CombinedOutput()
		if err != nil {
			t.Fatalf("sleuthkit fls failed on multi-node HFS+ image: %v\n%s", err, string(out))
		}
		if !strings.Contains(string(out), "File_000_LongerNameToFillLeafNodes.bin") || !strings.Contains(string(out), "File_119_LongerNameToFillLeafNodes.bin") {
			t.Fatalf("sleuthkit fls missing expected files:\n%s", string(out))
		}
	}
	if sevenZ, err := exec.LookPath("7z"); err == nil {
		out, err := exec.Command(sevenZ, "t", outImg).CombinedOutput()
		if err != nil {
			t.Fatalf("7z test failed on multi-node HFS+ image: %v\n%s", err, string(out))
		}
	}
}

func TestAPMDriverChecksum(t *testing.T) {
	// Empty / all-zero input produces 0xFFFF per Apple Tech Note DV12.
	if got := APMDriverChecksum(make([]byte, 16)); got != 0xFFFF {
		t.Fatalf("all-zero checksum = 0x%04x, want 0xFFFF", got)
	}
	// Single byte 0x01: (0 + 1) rol 1 = 2.
	if got := APMDriverChecksum([]byte{0x01}); got != 0x0002 {
		t.Fatalf("single byte 0x01 checksum = 0x%04x, want 0x0002", got)
	}
	// Two bytes 0x80, 0x00:
	// step 1: 0x0080 rol 1 = 0x0100
	// step 2: 0x0100 rol 1 = 0x0200
	if got := APMDriverChecksum([]byte{0x80, 0x00}); got != 0x0200 {
		t.Fatalf("checksum = 0x%04x, want 0x0200", got)
	}
}

func TestCreateAPMBootableAndBlessed(t *testing.T) {
	src := t.TempDir()
	sysDir := filepath.Join(src, "System Folder")
	if err := os.MkdirAll(sysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sysDir, "System"), []byte("fake system"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sysDir, "Finder"), []byte("fake finder"), 0o644); err != nil {
		t.Fatal(err)
	}
	customDrv := filepath.Join(t.TempDir(), "custom.drv")
	drvPayload := []byte{0x60, 0x00, 0x00, 0x04, 0x4E, 0x75, 0x4E, 0x75}
	if err := os.WriteFile(customDrv, drvPayload, 0o644); err != nil {
		t.Fatal(err)
	}

	outImg := filepath.Join(t.TempDir(), "bootable.hda")
	res, err := Create(src, outImg, CreateOptions{
		VolumeName: "MacHD",
		Format:     FormatAPM,
		DriverPath: customDrv,
	})
	if err != nil {
		t.Fatalf("Create APM failed: %v", err)
	}
	if !res.Partitioned || !res.Bootable || res.Driver != "custom" || res.DriverBytes != len(drvPayload) {
		t.Fatalf("unexpected APM result: %+v", res)
	}
	if res.BlessedFolder != "System Folder" || res.BlessedCNID == 0 {
		t.Fatalf("expected System Folder to be blessed, got %+v", res)
	}

	// Verify raw APM structures on disk.
	raw, err := os.ReadFile(outImg)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint16(raw[0:2]) != 0x4552 {
		t.Fatalf("bad DDM sig: 0x%04x", binary.BigEndian.Uint16(raw[0:2]))
	}
	if binary.BigEndian.Uint16(raw[16:18]) != 1 {
		t.Fatalf("expected sbDrvrCount=1, got %d", binary.BigEndian.Uint16(raw[16:18]))
	}
	pmDrv := raw[2*512 : 3*512]
	if got := strings.TrimRight(string(pmDrv[48:80]), "\x00"); got != "Apple_Driver" {
		t.Fatalf("expected Apple_Driver partition, got %q", got)
	}
	if got := binary.BigEndian.Uint32(pmDrv[116:120]); got != APMDriverChecksum(drvPayload) {
		t.Fatalf("pmBootCksum mismatch: got 0x%x, want 0x%x", got, APMDriverChecksum(drvPayload))
	}

	// Read back through ResFork's APM + HFS reader.
	v, err := Open(outImg)
	if err != nil {
		t.Fatalf("Open APM image failed: %v", err)
	}
	defer v.Close()
	if v.Info().Container != ContainerAPM {
		t.Fatalf("container = %q, want %q", v.Info().Container, ContainerAPM)
	}
	// Verify Classic HFS boot blocks ("LK") and blessed CNID in MDB.
	hfsOff := v.Info().PartitionOffset
	if binary.BigEndian.Uint16(raw[hfsOff:hfsOff+2]) != 0x4C4B {
		t.Fatalf("expected LK boot block signature at offset %d", hfsOff)
	}
	mdbOff := hfsOff + mdbOffset
	if got := binary.BigEndian.Uint32(raw[mdbOff+92 : mdbOff+96]); got != res.BlessedCNID {
		t.Fatalf("MDB drFndrInfo[0] = %d, want blessed CNID %d", got, res.BlessedCNID)
	}
}


func TestBuiltinSCSI68kDriverStructure(t *testing.T) {
	drv := BuiltinSCSI68kDriver()
	if len(drv) < 512 || len(drv) > 8192 {
		t.Fatalf("unexpected builtin driver size %d", len(drv))
	}
	// Offset 0 must be bra.w (0x6000) for classic 68k Start Manager.
	if got := binary.BigEndian.Uint16(drv[0:2]); got != 0x6000 {
		t.Fatalf("offset 0 = 0x%04X, want 0x6000 (bra.w classic)", got)
	}
	// Offset 8 must be bra.w (0x6000) for SCSI Manager 4.3 (PowerPC) Start Manager.
	if got := binary.BigEndian.Uint16(drv[8:10]); got != 0x6000 {
		t.Fatalf("offset 8 = 0x%04X, want 0x6000 (bra.w SM4.3)", got)
	}
	// Offset 12 is DRVR header: drvrFlags = 0x4F00 (Read|Write|Ctl|Stat|NeedLock).
	if got := binary.BigEndian.Uint16(drv[12:14]); got != 0x4F00 {
		t.Fatalf("drvrFlags = 0x%04X, want 0x4F00", got)
	}
	const hdrOff = 12
	for _, field := range []struct {
		name string
		off  int
	}{
		{"drvrOpen", hdrOff + 8},
		{"drvrPrime", hdrOff + 10},
		{"drvrCtl", hdrOff + 12},
		{"drvrStatus", hdrOff + 14},
		{"drvrClose", hdrOff + 16},
	} {
		rel := int(binary.BigEndian.Uint16(drv[field.off : field.off+2]))
		if rel == 0 || rel%2 != 0 || hdrOff+rel >= len(drv) {
			t.Fatalf("%s offset 0x%x is invalid (binary len %d)", field.name, rel, len(drv))
		}
	}
	// Driver name Pascal string at offset 12+18 = 30.
	nameLen := int(drv[hdrOff+18])
	if nameLen != 13 || string(drv[hdrOff+19:hdrOff+19+nameLen]) != ".ResForkSCSI0" {
		t.Fatalf("driver name = %q (len %d), want .ResForkSCSI0", string(drv[hdrOff+19:hdrOff+19+nameLen]), nameLen)
	}
	// Verify embedded binary stays in sync with drivers/scsi68k/scsi68k.bin.
	repoBin := filepath.Join("..", "..", "drivers", "scsi68k", "scsi68k.bin")
	diskBytes, err := os.ReadFile(repoBin)
	if err != nil {
		t.Fatalf("read %s: %v", repoBin, err)
	}
	if !bytes.Equal(drv, diskBytes) {
		t.Fatalf("embedded scsi68k.bin (%d bytes) differs from %s (%d bytes)", len(drv), repoBin, len(diskBytes))
	}
}

func TestCreateBootableBuiltinDriver(t *testing.T) {
	src := t.TempDir()
	sysDir := filepath.Join(src, "System Folder")
	if err := os.MkdirAll(sysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sysDir, "System"), []byte("system"), 0o644); err != nil {
		t.Fatal(err)
	}

	outImg := filepath.Join(t.TempDir(), "boot-builtin.hda")
	res, err := Create(src, outImg, CreateOptions{
		VolumeName: "BootHD",
		Bootable:   true,
	})
	if err != nil {
		t.Fatalf("Create bootable failed: %v", err)
	}
	if !res.Partitioned || !res.Bootable || res.Driver != "builtin-scsi43" || res.DriverBytes != len(BuiltinSCSI68kDriver()) {
		t.Fatalf("unexpected bootable result: %+v", res)
	}
	if res.BlessedFolder != "System Folder" || res.BlessedCNID == 0 {
		t.Fatalf("expected blessed System Folder, got %+v", res)
	}

	// Verify via SleuthKit mmls if installed.
	if mmls, err := exec.LookPath("mmls"); err == nil {
		out, err := exec.Command(mmls, "-t", "mac", outImg).CombinedOutput()
		if err != nil {
			t.Fatalf("mmls failed on bootable APM image: %v\n%s", err, string(out))
		}
		if !strings.Contains(string(out), "Apple_Driver") || !strings.Contains(string(out), "Apple_HFS") {
			t.Fatalf("mmls missing expected partitions:\n%s", string(out))
		}
	}

	v, err := Open(outImg)
	if err != nil {
		t.Fatalf("Open bootable APM image failed: %v", err)
	}
	defer v.Close()
	if v.Info().Container != ContainerAPM || v.Info().Filesystem != FilesystemHFS {
		t.Fatalf("unexpected opened info: %+v", v.Info())
	}
}

func TestCreateHFSPlusAPMAndExplicitBless(t *testing.T) {
	src := t.TempDir()
	customSys := filepath.Join(src, "CustomSys")
	if err := os.MkdirAll(customSys, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customSys, "Note.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	outImg := filepath.Join(t.TempDir(), "hfsp-apm.hda")
	res, err := Create(src, outImg, CreateOptions{
		VolumeName: "MacOS9",
		Filesystem: CreateFSHFSPlus,
		Format:     FormatAPM,
		Bless:      "CustomSys",
	})
	if err != nil {
		t.Fatalf("Create HFS+ APM failed: %v", err)
	}
	if !res.Partitioned || res.Filesystem != FilesystemHFSPlus || res.BlessedFolder != "CustomSys" || res.BlessedCNID == 0 {
		t.Fatalf("unexpected result: %+v", res)
	}

	v, err := Open(outImg)
	if err != nil {
		t.Fatalf("Open HFS+ APM failed: %v", err)
	}
	defer v.Close()
	raw, err := os.ReadFile(outImg)
	if err != nil {
		t.Fatal(err)
	}
	vhOff := v.Info().PartitionOffset + mdbOffset
	if got := binary.BigEndian.Uint32(raw[vhOff+80 : vhOff+84]); got != res.BlessedCNID {
		t.Fatalf("HFS+ finderInfo[0] = %d, want %d", got, res.BlessedCNID)
	}
	if got := binary.BigEndian.Uint32(raw[vhOff+92 : vhOff+96]); got != res.BlessedCNID {
		t.Fatalf("HFS+ finderInfo[3] = %d, want %d", got, res.BlessedCNID)
	}
}

func TestBlueSCSIBootableAndHFSPlus(t *testing.T) {
	src := t.TempDir()
	sysDir := filepath.Join(src, "System Folder")
	if err := os.MkdirAll(sysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sysDir, "System"), []byte("sys"), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	res, err := PrepareBlueSCSI(src, BlueSCSIOptions{
		OutDir:    outDir,
		Kind:      BlueSCSIKindHD,
		SCSIID:    0,
		SCSIIDSet: true,
		Label:     "Boot68k",
		Bootable:  true,
	})
	if err != nil {
		t.Fatalf("PrepareBlueSCSI bootable failed: %v", err)
	}
	if !res.Partitioned || !res.Bootable || res.Driver != "builtin-scsi43" || res.BlessedCNID == 0 {
		t.Fatalf("unexpected BlueSCSI bootable result: %+v", res)
	}
	if res.Filename != "HD00_512_Boot68k.hda" {
		t.Fatalf("unexpected filename %q", res.Filename)
	}
}

func TestPowerPCDriver43AndNewWorldTBXI(t *testing.T) {
	// Verify dual-entry built-in clean-room driver binary structure:
	// Offset 0: bra.w (0x6000) classic 68k entry
	// Offset 4..7: nop; nop (0x4E71 0x4E71)
	// Offset 8: bra.w (0x6000) SCSI Manager 4.3 (PowerPC) entry
	// Offset 12: DRVR header flags (0x4F00)
	drv := BuiltinSCSI68kDriver()
	if len(drv) < 32 {
		t.Fatalf("driver too short: %d", len(drv))
	}
	if got := binary.BigEndian.Uint16(drv[0:2]); got != 0x6000 {
		t.Fatalf("offset 0 opcode = 0x%04X, want 0x6000 (bra.w classic)", got)
	}
	if got := binary.BigEndian.Uint32(drv[4:8]); got != 0x4E714E71 {
		t.Fatalf("offset 4..7 = 0x%08X, want 0x4E714E71 (nop; nop)", got)
	}
	if got := binary.BigEndian.Uint16(drv[8:10]); got != 0x6000 {
		t.Fatalf("offset 8 opcode = 0x%04X, want 0x6000 (bra.w SM4.3)", got)
	}
	if got := binary.BigEndian.Uint16(drv[12:14]); got != 0x4F00 {
		t.Fatalf("offset 12 drvrFlags = 0x%04X, want 0x4F00", got)
	}

	// Build an HFS+ New World bootable image with a 'tbxi' Mac OS ROM file
	// inside System Folder (using AppleDouble sidecar so Finder type is 'tbxi').
	src := t.TempDir()
	sysDir := filepath.Join(src, "System Folder")
	if err := os.MkdirAll(sysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	romPath := filepath.Join(sysDir, "Mac OS ROM")
	if err := os.WriteFile(romPath, []byte("<CHRP-BOOT>test</CHRP-BOOT>"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Write AppleDouble ._%s sidecar with Finder type 'tbxi' / creator 'chrp'.
	ad := &fork.AppleDouble{Magic: fork.MagicAppleDouble, Version: fork.Version2}
	var fi fork.FinderInfo
	copy(fi.Raw[0:4], "tbxi")
	copy(fi.Raw[4:8], "chrp")
	ad.SetFinderInfo(fi)
	adBytes := ad.Encode()
	if err := os.WriteFile(filepath.Join(sysDir, "._Mac OS ROM"), adBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	outImg := filepath.Join(t.TempDir(), "newworld-ppc.hda")
	res, err := Create(src, outImg, CreateOptions{
		VolumeName: "MacOS9PPC",
		Filesystem: CreateFSHFSPlus,
		Bootable:   true,
		Backend:    "dotunderscore",
	})
	if err != nil {
		t.Fatalf("Create PPC HFS+ bootable failed: %v", err)
	}
	if !res.Partitioned || !res.Bootable || res.Driver != "builtin-scsi43" || res.DriverPartitionType != APMDriverTypeSCSI43 {
		t.Fatalf("unexpected PPC bootable result: %+v", res)
	}
	if res.BlessedFolder != "System Folder" || res.BlessedCNID == 0 || res.BlessedTBXICNID == 0 {
		t.Fatalf("expected System Folder + tbxi blessing, got %+v", res)
	}

	raw, err := os.ReadFile(outImg)
	if err != nil {
		t.Fatal(err)
	}
	// APM Entry 1 (Block 2) must be Apple_Driver43 with valid checksum.
	pmDrv := raw[2*sectorSize : 3*sectorSize]
	parType := strings.TrimRight(string(pmDrv[48:80]), "\x00")
	if parType != "Apple_Driver43" {
		t.Fatalf("APM driver pmParType = %q, want Apple_Driver43", parType)
	}
	if got := binary.BigEndian.Uint32(pmDrv[116:120]); got != APMDriverChecksum(drv) {
		t.Fatalf("pmBootCksum = 0x%X, want 0x%X", got, APMDriverChecksum(drv))
	}

	// Verify HFS+ Volume Header finderInfo[0], finderInfo[1] (tbxi), finderInfo[3].
	v, err := Open(outImg)
	if err != nil {
		t.Fatalf("Open PPC HFS+ APM failed: %v", err)
	}
	defer v.Close()
	vhOff := v.Info().PartitionOffset + mdbOffset
	if got := binary.BigEndian.Uint32(raw[vhOff+80 : vhOff+84]); got != res.BlessedCNID {
		t.Fatalf("HFS+ finderInfo[0] = %d, want %d", got, res.BlessedCNID)
	}
	if got := binary.BigEndian.Uint32(raw[vhOff+84 : vhOff+88]); got != res.BlessedTBXICNID {
		t.Fatalf("HFS+ finderInfo[1] (tbxi) = %d, want %d", got, res.BlessedTBXICNID)
	}
	if got := binary.BigEndian.Uint32(raw[vhOff+92 : vhOff+96]); got != res.BlessedCNID {
		t.Fatalf("HFS+ finderInfo[3] = %d, want %d", got, res.BlessedCNID)
	}

	// Verify --driver-type 68k produces classic Apple_Driver partition type.
	out68k := filepath.Join(t.TempDir(), "classic68k.hda")
	res68k, err := Create(src, out68k, CreateOptions{
		VolumeName: "Classic68k",
		Bootable:   true,
		DriverType: "68k",
		Backend:    "dotunderscore",
	})
	if err != nil {
		t.Fatalf("Create 68k driver-type failed: %v", err)
	}
	if res68k.Driver != "builtin-scsi68k" || res68k.DriverPartitionType != APMDriverType68k {
		t.Fatalf("unexpected 68k driver-type result: %+v", res68k)
	}
	raw68k, err := os.ReadFile(out68k)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimRight(string(raw68k[2*sectorSize+48 : 2*sectorSize+80]), "\x00"); got != "Apple_Driver" {
		t.Fatalf("68k pmParType = %q, want Apple_Driver", got)
	}
}
