package apple2

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

const (
	prodosStorageDeleted  = 0x0
	prodosStorageSeedling = 0x1
	prodosStorageSapling  = 0x2
	prodosStorageTree     = 0x3
	prodosStoragePascal   = 0x4
	prodosStorageExtended = 0x5
	prodosStorageSubdir   = 0xD
	prodosStorageSubHdr   = 0xE
	prodosStorageVolHdr   = 0xF

	prodosVolDirBlock = 2
	prodosEntryLen    = 0x27 // 39 bytes
)

func looksLikeProDOS(raw []byte, order string) bool {
	blk, err := readBlockFrom(raw, order, prodosVolDirBlock)
	if err != nil {
		return false
	}
	prev := binary.LittleEndian.Uint16(blk[0:2])
	if prev != 0 {
		return false
	}
	stLen := blk[4]
	if stLen>>4 != prodosStorageVolHdr {
		return false
	}
	nameLen := int(stLen & 0x0F)
	if nameLen < 1 || nameLen > 15 {
		return false
	}
	for i := 0; i < nameLen; i++ {
		c := blk[5+i]
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.') {
			return false
		}
	}
	entryLen := blk[0x23]
	entriesPerBlock := blk[0x24]
	if entryLen != prodosEntryLen || entriesPerBlock == 0 || int(entryLen)*int(entriesPerBlock)+4 > BlockSize {
		return false
	}
	totalBlocks := int(binary.LittleEndian.Uint16(blk[0x29:0x2B]))
	if totalBlocks < 4 || totalBlocks > MaxProDOSBlocks {
		return false
	}
	return true
}

func applyGSOSCase(rawName string, verWord uint16) string {
	// GS/OS ProDOS FST lowercase bitmask: if bit 15 is set, bits 14..0
	// correspond to characters 0..14 (bit 14 = char 0, bit 13 = char 1, ...).
	if verWord&0x8000 == 0 {
		return rawName
	}
	b := []byte(rawName)
	for i := 0; i < len(b) && i < 15; i++ {
		if verWord&(1<<uint(14-i)) != 0 {
			if b[i] >= 'A' && b[i] <= 'Z' {
				b[i] += 'a' - 'A'
			}
		}
	}
	return string(b)
}

func parseProDOS(d *Disk) error {
	blk, err := d.ReadBlock(prodosVolDirBlock)
	if err != nil {
		return err
	}
	nameLen := int(blk[4] & 0x0F)
	volName := string(blk[5 : 5+nameLen])
	caseWord := binary.LittleEndian.Uint16(blk[0x16:0x18])
	volName = applyGSOSCase(volName, caseWord)
	d.VolumeName = volName
	tb := int(binary.LittleEndian.Uint16(blk[0x29:0x2B]))
	if tb > 0 {
		d.TotalBlocks = tb
	}

	visitedDirs := map[uint16]bool{}
	return d.walkProDOSDir(prodosVolDirBlock, "", visitedDirs, 0)
}

func (d *Disk) walkProDOSDir(startBlock uint16, prefix string, visitedDirs map[uint16]bool, depth int) error {
	if depth > 32 {
		return fmt.Errorf("%w: ProDOS directory nesting too deep", ErrCorrupt)
	}
	if visitedDirs[startBlock] {
		return nil
	}
	visitedDirs[startBlock] = true

	cur := startBlock
	visitedBlocks := map[uint16]bool{}
	entryLen := prodosEntryLen
	entriesPerBlock := 13
	firstBlock := true

	for cur != 0 {
		if visitedBlocks[cur] {
			break
		}
		visitedBlocks[cur] = true
		blk, err := d.ReadBlock(int(cur))
		if err != nil {
			return err
		}
		next := binary.LittleEndian.Uint16(blk[2:4])

		startIdx := 0
		if firstBlock {
			if el := int(blk[0x23]); el >= prodosEntryLen && el < BlockSize {
				entryLen = el
			}
			if epb := int(blk[0x24]); epb > 0 && epb*entryLen+4 <= BlockSize {
				entriesPerBlock = epb
			}
			startIdx = 1 // skip volume/subdir header entry
			firstBlock = false
		}

		for i := startIdx; i < entriesPerBlock; i++ {
			off := 4 + i*entryLen
			if off+prodosEntryLen > BlockSize {
				break
			}
			rec := blk[off : off+prodosEntryLen]
			stType := rec[0] >> 4
			nameLen := int(rec[0] & 0x0F)
			if stType == prodosStorageDeleted || nameLen == 0 {
				continue
			}
			if nameLen > 15 {
				nameLen = 15
			}
			rawName := string(rec[1 : 1+nameLen])
			// GS/OS lowercase bitmask is in bytes 0x1C-0x1D (version/min_version).
			caseWord := binary.LittleEndian.Uint16(rec[0x1C:0x1E])
			name := applyGSOSCase(rawName, caseWord)
			entryPath := name
			if prefix != "" {
				entryPath = prefix + "/" + name
			}

			fileType := uint16(rec[0x10])
			keyBlock := binary.LittleEndian.Uint16(rec[0x11:0x13])
			blocksUsed := int(binary.LittleEndian.Uint16(rec[0x13:0x15]))
			eof := int(rec[0x15]) | int(rec[0x16])<<8 | int(rec[0x17])<<16
			created := fork.DecodeProDOSDate(rec[0x18:0x1C])
			access := uint16(rec[0x1E])
			auxType := uint32(binary.LittleEndian.Uint16(rec[0x1F:0x21]))
			modified := fork.DecodeProDOSDate(rec[0x21:0x25])

			e := Entry{
				Path:         entryPath,
				Name:         name,
				IsDir:        stType == prodosStorageSubdir,
				FileType:     fileType,
				FileTypeHex:  fmt.Sprintf("$%02X", fileType),
				FileTypeCode: ProDOSFileTypeCode(fileType),
				AuxType:      auxType,
				AuxTypeHex:   fmt.Sprintf("$%04X", auxType),
				Access:       access,
				StorageType:  stType,
				DataSize:     eof,
				BlocksUsed:   blocksUsed,
				Created:      created,
				Modified:     modified,
				Locked:       access&0x02 == 0,
				Warnings:     fork.ValidateProDOSName(name),
				keyBlock:     keyBlock,
			}

			// For GS/OS extended files ($05), inspect the extended key block
			// to report accurate data and resource fork sizes.
			if stType == prodosStorageExtended && keyBlock != 0 {
				if extBlk, berr := d.ReadBlock(int(keyBlock)); berr == nil {
					e.DataSize = int(extBlk[5]) | int(extBlk[6])<<8 | int(extBlk[7])<<16
					e.ResourceSize = int(extBlk[256+5]) | int(extBlk[256+6])<<8 | int(extBlk[256+7])<<16
				}
			}

			d.Entries = append(d.Entries, e)

			if stType == prodosStorageSubdir && keyBlock != 0 {
				if err := d.walkProDOSDir(keyBlock, entryPath, visitedDirs, depth+1); err != nil {
					return err
				}
			}
		}
		cur = next
	}
	return nil
}

func (d *Disk) readProDOSForks(e *Entry) (data, rsrc []byte, err error) {
	switch e.StorageType {
	case prodosStorageSeedling, prodosStorageSapling, prodosStorageTree:
		data, err = d.readProDOSFork(e.StorageType, e.keyBlock, e.DataSize)
		return data, nil, err
	case prodosStorageExtended:
		extBlk, err := d.ReadBlock(int(e.keyBlock))
		if err != nil {
			return nil, nil, err
		}
		dataSt := extBlk[0]
		dataKey := binary.LittleEndian.Uint16(extBlk[1:3])
		dataEOF := int(extBlk[5]) | int(extBlk[6])<<8 | int(extBlk[7])<<16
		data, err = d.readProDOSFork(dataSt, dataKey, dataEOF)
		if err != nil {
			return nil, nil, fmt.Errorf("%s data fork: %w", e.Path, err)
		}
		rsrcSt := extBlk[256]
		rsrcKey := binary.LittleEndian.Uint16(extBlk[257:259])
		rsrcEOF := int(extBlk[261]) | int(extBlk[262])<<8 | int(extBlk[263])<<16
		if rsrcEOF > 0 && rsrcKey != 0 {
			rsrc, err = d.readProDOSFork(rsrcSt, rsrcKey, rsrcEOF)
			if err != nil {
				return nil, nil, fmt.Errorf("%s resource fork: %w", e.Path, err)
			}
		}
		return data, rsrc, nil
	case prodosStoragePascal:
		return nil, nil, fmt.Errorf("%w: Pascal area storage type ($04) is not supported", ErrUnsupported)
	default:
		return nil, nil, fmt.Errorf("%w: unknown ProDOS storage type $%X", ErrCorrupt, e.StorageType)
	}
}

func (d *Disk) readProDOSFork(storageType uint8, keyBlock uint16, eof int) ([]byte, error) {
	if eof <= 0 {
		return []byte{}, nil
	}
	if eof > MaxProDOSImageSize {
		return nil, fmt.Errorf("%w: EOF %d exceeds maximum ProDOS volume size", ErrCorrupt, eof)
	}
	out := make([]byte, 0, eof)
	appendBlock := func(blkNum uint16) error {
		need := eof - len(out)
		if need <= 0 {
			return nil
		}
		if blkNum == 0 {
			// Sparse block: all zeros.
			n := BlockSize
			if n > need {
				n = need
			}
			out = append(out, make([]byte, n)...)
			return nil
		}
		blk, err := d.ReadBlock(int(blkNum))
		if err != nil {
			return err
		}
		if len(blk) > need {
			blk = blk[:need]
		}
		out = append(out, blk...)
		return nil
	}

	switch storageType {
	case prodosStorageSeedling:
		if err := appendBlock(keyBlock); err != nil {
			return nil, err
		}
	case prodosStorageSapling:
		idx, err := d.ReadBlock(int(keyBlock))
		if err != nil {
			return nil, err
		}
		for i := 0; i < 256 && len(out) < eof; i++ {
			blkNum := uint16(idx[i]) | uint16(idx[256+i])<<8
			if err := appendBlock(blkNum); err != nil {
				return nil, err
			}
		}
	case prodosStorageTree:
		master, err := d.ReadBlock(int(keyBlock))
		if err != nil {
			return nil, err
		}
		for m := 0; m < 128 && len(out) < eof; m++ {
			idxNum := uint16(master[m]) | uint16(master[256+m])<<8
			if idxNum == 0 {
				// Sparse 256-block region (128 KiB of zeros).
				need := eof - len(out)
				n := 256 * BlockSize
				if n > need {
					n = need
				}
				out = append(out, make([]byte, n)...)
				continue
			}
			idx, err := d.ReadBlock(int(idxNum))
			if err != nil {
				return nil, err
			}
			for i := 0; i < 256 && len(out) < eof; i++ {
				blkNum := uint16(idx[i]) | uint16(idx[256+i])<<8
				if err := appendBlock(blkNum); err != nil {
					return nil, err
				}
			}
		}
	default:
		return nil, fmt.Errorf("%w: unsupported fork storage type $%X", ErrCorrupt, storageType)
	}
	if len(out) < eof {
		out = append(out, make([]byte, eof-len(out))...)
	}
	return out[:eof], nil
}

// cleanProDOSName trims spaces and normalizes path separators.
func cleanProDOSName(s string) string {
	return strings.TrimSpace(s)
}
