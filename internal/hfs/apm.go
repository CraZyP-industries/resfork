package hfs

import (
	"fmt"
	"strings"
)

const (
	apmMapBlocks        = 63
	apmMinDriverBlocks  = 32 // 16 KiB standard driver partition size
	apmMaxDriverBytes   = 512 * 1024
	apmStatusMap        = 0x00000003 // valid | allocated
	apmStatusDriver     = 0x0000007F // valid | allocated | in-use | boot-info | readable | writable | PIC
	apmStatusHFS        = 0x40000033 // valid | allocated | readable | writable | automount
	ddmDriverTypeMac68k = 0x0001

	// APM driver partition types.
	APMDriverType68k    = "Apple_Driver"
	APMDriverTypeSCSI43 = "Apple_Driver43"
)

// resolveDriverPartitionType maps user-facing driver-type flags to an APM
// partition type. When builtin is true and spec is "" / "auto", returns
// Apple_Driver43 (dual-entry 68k + PowerPC SCSI Manager 4.3, compatible with
// both classic 68k and PowerPC Start Managers per IM: Devices Ch. 4).
// For custom external drivers with "" / "auto", defaults to Apple_Driver so
// classic 68k-only binaries are not invoked at offset 8.
func resolveDriverPartitionType(spec string, builtin bool) (string, error) {
	switch strings.ToLower(strings.TrimSpace(spec)) {
	case "", "auto":
		if builtin {
			return APMDriverTypeSCSI43, nil
		}
		return APMDriverType68k, nil
	case "68k", "classic", "apple_driver":
		return APMDriverType68k, nil
	case "ppc", "powerpc", "scsi43", "sm43", "43", "universal", "apple_driver43":
		return APMDriverTypeSCSI43, nil
	default:
		return "", fmt.Errorf("unsupported driver type %q (expected auto, 68k, or ppc)", spec)
	}
}

// APMDriverChecksum computes the 16-bit rotate-left-1-and-add checksum defined
// in Inside Macintosh, Volume V (p. V-580) and Apple Technical Note DV12
// ("Our Checksum Bounced").
func APMDriverChecksum(driver []byte) uint32 {
	var sum uint32
	for _, b := range driver {
		sum += uint32(b)
		sum = ((sum << 1) & 0xFFFE) | ((sum >> 15) & 0x0001)
	}
	if sum == 0 {
		sum = 0xFFFF
	}
	return sum
}

// writeClassicBootBlocks writes a standard Classic HFS BootBlkHdr (Inside
// Macintosh: Files, Chapter 2) into sectors 0..1 (bytes 0..1023) of an HFS
// volume. Using bbVersion 0x0018 tells 128K+ Macintosh ROMs to use their
// built-in ROM boot code (bit 7 clear, low byte 0x18 != 0x0D) and allocate
// bbSysHeapSize for the System heap.
func writeClassicBootBlocks(dst []byte) {
	if len(dst) < mdbOffset {
		return
	}
	put16(dst[0:2], 0x4C4B)       // bbID = "LK"
	put32(dst[2:6], 0)            // bbEntry (unused when ROM boot code runs)
	put16(dst[6:8], 0x0018)       // bbVersion (ROM boot code, classic System 6/7 compatible)
	put16(dst[8:10], 0)           // bbPageFlags
	putStr15(dst[10:26], "System")
	putStr15(dst[26:42], "Finder")
	putStr15(dst[42:58], "MacsBug")
	putStr15(dst[58:74], "Disassembler")
	putStr15(dst[74:90], "StartUpScreen")
	putStr15(dst[90:106], "Finder")
	putStr15(dst[106:122], "Clipboard File")
	put16(dst[122:124], 10)         // bbCntFCBs
	put16(dst[124:126], 20)         // bbCntEvts
	put32(dst[126:130], 0x00004300) // bb128KSHeap
	put32(dst[130:134], 0x00008000) // bb256KSHeap
	put32(dst[134:138], 0x00020000) // bbSysHeapSize (128 KiB)
}

func putStr15(dst []byte, s string) {
	if len(s) > 15 {
		s = s[:15]
	}
	dst[0] = byte(len(s))
	copy(dst[1:], s)
}

func putAPMString(dst []byte, s string) {
	for i := range dst {
		dst[i] = 0
	}
	if len(s) > len(dst)-1 {
		s = s[:len(dst)-1]
	}
	copy(dst, s)
}

// buildAPMImage wraps a raw HFS or HFS+ volume image in an Apple Partition Map
// container (Block 0 DDM + Blocks 1..63 Partition Map + optional Apple_Driver /
// Apple_Driver43 partition + Apple_HFS partition).
func buildAPMImage(volName string, volImg []byte, driver []byte, driverParType string) ([]byte, error) {
	if len(volImg) == 0 || len(volImg)%sectorSize != 0 {
		return nil, fmt.Errorf("APM volume image length %d must be a positive multiple of %d", len(volImg), sectorSize)
	}
	if len(driver) > apmMaxDriverBytes {
		return nil, fmt.Errorf("SCSI driver is %d bytes (max %d)", len(driver), apmMaxDriverBytes)
	}

	volBlocks := uint32(len(volImg) / sectorSize)
	hasDriver := len(driver) > 0
	if hasDriver && driverParType == "" {
		driverParType = APMDriverType68k
	}

	var driverBlocks uint32
	var driverPartBlocks uint32
	var mapEntries uint32 = 2 // Apple_partition_map + Apple_HFS
	hfsStart := uint32(1 + apmMapBlocks)
	if hasDriver {
		driverBlocks = uint32((len(driver) + sectorSize - 1) / sectorSize)
		driverPartBlocks = driverBlocks
		if driverPartBlocks < apmMinDriverBlocks {
			driverPartBlocks = apmMinDriverBlocks
		}
		mapEntries = 3 // Apple_partition_map + Apple_Driver[43] + Apple_HFS
		hfsStart = 1 + apmMapBlocks + driverPartBlocks
	}
	totalBlocks := hfsStart + volBlocks

	out := make([]byte, int64(totalBlocks)*sectorSize)

	// Block 0: Driver Descriptor Map (Block0).
	ddm := out[0:sectorSize]
	put16(ddm[0:2], 0x4552)
	put16(ddm[2:4], sectorSize)
	put32(ddm[4:8], totalBlocks)
	put16(ddm[8:10], 1)  // sbDevType
	put16(ddm[10:12], 1) // sbDevId
	put32(ddm[12:16], 0) // sbData
	if hasDriver {
		put16(ddm[16:18], 1)                    // sbDrvrCount
		put32(ddm[18:22], 1+apmMapBlocks)       // ddBlock = 64
		put16(ddm[22:24], uint16(driverBlocks)) // ddSize in 512-byte blocks
		put16(ddm[24:26], ddmDriverTypeMac68k)  // ddType = 1 (Mac OS 68k / SCSI Manager 4.3)
	}

	// Entry 0 (Block 1): Apple_partition_map.
	pm0 := out[1*sectorSize : 2*sectorSize]
	put16(pm0[0:2], sigPM)
	put32(pm0[4:8], mapEntries)
	put32(pm0[8:12], 1)
	put32(pm0[12:16], apmMapBlocks)
	putAPMString(pm0[16:48], "Apple")
	putAPMString(pm0[48:80], "Apple_partition_map")
	put32(pm0[80:84], 0)
	put32(pm0[84:88], apmMapBlocks)
	put32(pm0[88:92], apmStatusMap)

	nextEntryBlock := 2

	// Entry 1 (Block 2): Apple_Driver or Apple_Driver43 (when driver is provided).
	if hasDriver {
		pmDrv := out[nextEntryBlock*sectorSize : (nextEntryBlock+1)*sectorSize]
		put16(pmDrv[0:2], sigPM)
		put32(pmDrv[4:8], mapEntries)
		put32(pmDrv[8:12], 1+apmMapBlocks)
		put32(pmDrv[12:16], driverPartBlocks)
		putAPMString(pmDrv[16:48], "Macintosh")
		putAPMString(pmDrv[48:80], driverParType)
		put32(pmDrv[80:84], 0)
		put32(pmDrv[84:88], driverBlocks)
		put32(pmDrv[88:92], apmStatusDriver)
		put32(pmDrv[92:96], 0)                           // pmLgBootStart
		put32(pmDrv[96:100], uint32(len(driver)))        // pmBootSize
		put32(pmDrv[100:104], 0)                         // pmBootAddr
		put32(pmDrv[104:108], 0)                         // pmBootAddr2
		put32(pmDrv[108:112], 0)                         // pmBootEntry
		put32(pmDrv[112:116], 0)                         // pmBootEntry2
		put32(pmDrv[116:120], APMDriverChecksum(driver)) // pmBootCksum
		putAPMString(pmDrv[120:136], "68000")            // pmProcessor (68k emulator on PPC)

		copy(out[int64(1+apmMapBlocks)*sectorSize:], driver)
		nextEntryBlock++
	}

	// Final entry: Apple_HFS (used for both Classic HFS and HFS+ per TN1150).
	pmHFS := out[nextEntryBlock*sectorSize : (nextEntryBlock+1)*sectorSize]
	put16(pmHFS[0:2], sigPM)
	put32(pmHFS[4:8], mapEntries)
	put32(pmHFS[8:12], hfsStart)
	put32(pmHFS[12:16], volBlocks)
	partName := strings.TrimSpace(volName)
	if partName == "" {
		partName = "MacOS"
	}
	putAPMString(pmHFS[16:48], partName)
	putAPMString(pmHFS[48:80], "Apple_HFS")
	put32(pmHFS[80:84], 0)
	put32(pmHFS[84:88], volBlocks)
	put32(pmHFS[88:92], apmStatusHFS)

	copy(out[int64(hfsStart)*sectorSize:], volImg)
	return out, nil
}

// findTBXIInFolder returns the CNID of a New World Open Firmware Toolbox Image
// / bootinfo file (Finder type 'tbxi', e.g. "Mac OS ROM") inside folderCNID,
// preferring one named "Mac OS ROM" if multiple exist.
func findTBXIInFolder(items []*srcItem, folderCNID uint32) uint32 {
	var first uint32
	for _, it := range items {
		if it.isDir || it.parentCNID != folderCNID {
			continue
		}
		if string(it.finderInfo[0:4]) != "tbxi" {
			continue
		}
		if strings.EqualFold(DecodeMacRoman(it.name), "Mac OS ROM") {
			return it.cnid
		}
		if first == 0 {
			first = it.cnid
		}
	}
	return first
}

// resolveBlessedFolder determines which folder CNID to bless as the System Folder,
// along with any 'tbxi' (New World Open Firmware bootinfo / Mac OS ROM) file CNID
// inside that folder.
// mode may be "" / "auto" (auto-detect top-level "System Folder" containing a
// "System" file or a 'tbxi' bootfile), "none" / "off" (no blessing), or a
// slash-separated relative folder path.
func resolveBlessedFolder(items []*srcItem, mode string) (cnid uint32, tbxiCNID uint32, relPath string, err error) {
	m := strings.TrimSpace(mode)
	lm := strings.ToLower(m)
	if lm == "none" || lm == "off" {
		return 0, 0, "", nil
	}
	if lm == "" || lm == "auto" {
		var sysDir *srcItem
		for _, it := range items {
			if it.isDir && it.parentCNID == rootCNID && strings.EqualFold(it.relPath, "System Folder") {
				sysDir = it
				break
			}
		}
		if sysDir == nil {
			return 0, 0, "", nil
		}
		tbxi := findTBXIInFolder(items, sysDir.cnid)
		hasSystem := false
		for _, it := range items {
			if !it.isDir && it.parentCNID == sysDir.cnid && strings.EqualFold(DecodeMacRoman(it.name), "System") {
				hasSystem = true
				break
			}
		}
		if hasSystem || tbxi != 0 {
			return sysDir.cnid, tbxi, sysDir.relPath, nil
		}
		return 0, 0, "", nil
	}
	want := strings.Trim(strings.ReplaceAll(m, "\\", "/"), "/")
	for _, it := range items {
		if it.isDir && it.cnid != rootCNID && strings.EqualFold(it.relPath, want) {
			return it.cnid, findTBXIInFolder(items, it.cnid), it.relPath, nil
		}
	}
	return 0, 0, "", fmt.Errorf("bless folder %q not found in source directory", mode)
}
