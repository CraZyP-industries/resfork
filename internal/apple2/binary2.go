package apple2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

const (
	binary2HeaderLen = 128
	squeezeMagic0    = 0x76
	squeezeMagic1    = 0xFF
	rle90Escape      = 0x90
)

// IsBinaryII reports whether b begins with a valid 128-byte Binary II header.
func IsBinaryII(b []byte) bool {
	if len(b) < binary2HeaderLen {
		return false
	}
	if b[0] != 0x0A || b[1] != 0x47 || b[2] != 0x4C || b[18] != 0x02 {
		return false
	}
	nameLen := int(b[23])
	return nameLen >= 1 && nameLen <= 64
}

// ArchiveEntry represents one extracted file, directory, or disk image from a
// ShrinkIt/NuFX or Binary II archive.
type ArchiveEntry struct {
	Path         string    `json:"path"`
	IsDir        bool      `json:"is_dir,omitempty"`
	IsDiskImage  bool      `json:"is_disk_image,omitempty"`
	FileType     uint16    `json:"file_type"`
	FileTypeHex  string    `json:"file_type_hex"`
	FileTypeCode string    `json:"file_type_code,omitempty"`
	AuxType      uint32    `json:"aux_type"`
	AuxTypeHex   string    `json:"aux_type_hex"`
	Access       uint16    `json:"access"`
	Created      time.Time `json:"created,omitempty"`
	Modified     time.Time `json:"modified,omitempty"`
	DataFork     []byte    `json:"-"`
	ResourceFork []byte    `json:"-"`
	DataSize     int       `json:"data_size"`
	ResourceSize int       `json:"resource_size,omitempty"`
	Comment      string    `json:"comment,omitempty"`
	Compression  string    `json:"compression,omitempty"`
	Warnings     []string  `json:"warnings,omitempty"`
}

// UnpackBinaryII parses a Binary II (.bny, .bqy, or .bxy) byte stream.
// If the stream is a .bxy (Binary II wrapping a NuFX archive), it transparently
// delegates to UnpackNuFX.
func UnpackBinaryII(b []byte) ([]ArchiveEntry, string, error) {
	if !IsBinaryII(b) {
		return nil, "", fmt.Errorf("%w: not a Binary II archive", ErrUnknownFormat)
	}
	var entries []ArchiveEntry
	off := 0
	for off+binary2HeaderLen <= len(b) {
		hdr := b[off : off+binary2HeaderLen]
		if !IsBinaryII(hdr) {
			if len(entries) > 0 {
				break
			}
			return nil, "", fmt.Errorf("%w: invalid Binary II header at offset %d", ErrCorrupt, off)
		}
		access := uint16(hdr[3])
		fileType := uint16(hdr[4])
		auxType := uint32(binary.LittleEndian.Uint16(hdr[5:7]))
		storageType := hdr[7]
		modified := fork.DecodeProDOSDate(hdr[10:14])
		created := fork.DecodeProDOSDate(hdr[14:18])
		eof := int(hdr[20]) | int(hdr[21])<<8 | int(hdr[22])<<16
		nameLen := int(hdr[23])
		if nameLen > 64 {
			nameLen = 64
		}
		name := strings.TrimSpace(string(hdr[24 : 24+nameLen]))
		phantom := hdr[111] != 0
		dataFlags := hdr[112]
		filesToFollow := int(hdr[127])

		off += binary2HeaderLen

		isDir := storageType == prodosStorageSubdir || fileType == 0x0F
		var rawData []byte
		if !isDir && eof > 0 {
			padded := ((eof + 127) / 128) * 128
			if off+eof > len(b) {
				return nil, "", fmt.Errorf("%w: Binary II entry %q truncated (need %d bytes, have %d)", ErrCorrupt, name, eof, len(b)-off)
			}
			rawData = b[off : off+eof]
			if off+padded <= len(b) {
				off += padded
			} else {
				off = len(b)
			}
		}

		if phantom {
			if filesToFollow == 0 {
				break
			}
			continue
		}

		// Check for .bxy (Binary II wrapping a NuFX archive).
		if len(entries) == 0 && filesToFollow == 0 && IsNuFX(rawData) {
			nufxEntries, err := UnpackNuFX(rawData)
			if err != nil {
				return nil, "", err
			}
			return nufxEntries, "bxy", nil
		}

		// Check for SQueeze (USQ) compressed data (0x76 0xFF).
		comp := "stored"
		data := rawData
		if len(rawData) >= 4 && rawData[0] == squeezeMagic0 && rawData[1] == squeezeMagic1 {
			unsq, origName, err := unsqueeze(rawData)
			if err != nil {
				return nil, "", fmt.Errorf("Binary II unsqueeze %q: %w", name, err)
			}
			data = unsq
			comp = "squeeze"
			// Strip trailing .QQ if Binary II name had it and original name is cleaner.
			if strings.HasSuffix(strings.ToUpper(name), ".QQ") && origName != "" {
				dir := filepath.Dir(name)
				if dir == "." {
					name = origName
				} else {
					name = dir + "/" + origName
				}
			}
		} else if dataFlags&0x80 != 0 {
			comp = "compressed"
		}

		entries = append(entries, ArchiveEntry{
			Path:         name,
			IsDir:        isDir,
			FileType:     fileType,
			FileTypeHex:  fmt.Sprintf("$%02X", fileType),
			FileTypeCode: ProDOSFileTypeCode(fileType),
			AuxType:      auxType,
			AuxTypeHex:   fmt.Sprintf("$%04X", auxType),
			Access:       access,
			Created:      created,
			Modified:     modified,
			DataFork:     data,
			DataSize:     len(data),
			Compression:  comp,
			Warnings:     fork.ValidateProDOSName(filepath.Base(name)),
		})

		if filesToFollow == 0 {
			break
		}
	}
	return entries, "binary2", nil
}

// unsqueeze decompresses a SQueeze (USQ, magic 0x76 0xFF) stream and verifies
// its 16-bit additive checksum.
func unsqueeze(b []byte) (out []byte, origName string, err error) {
	if len(b) < 7 || b[0] != squeezeMagic0 || b[1] != squeezeMagic1 {
		return nil, "", fmt.Errorf("%w: not a SQueeze stream", ErrCorrupt)
	}
	wantSum := binary.LittleEndian.Uint16(b[2:4])
	nulIdx := bytes.IndexByte(b[4:], 0x00)
	if nulIdx < 0 {
		return nil, "", fmt.Errorf("%w: unterminated SQueeze filename", ErrCorrupt)
	}
	origName = string(b[4 : 4+nulIdx])
	pos := 4 + nulIdx + 1
	if pos+2 > len(b) {
		return nil, "", fmt.Errorf("%w: truncated SQueeze node count", ErrCorrupt)
	}
	nodeCount := int(binary.LittleEndian.Uint16(b[pos : pos+2]))
	pos += 2
	if nodeCount > 256 || pos+nodeCount*4 > len(b) {
		return nil, "", fmt.Errorf("%w: invalid SQueeze tree (%d nodes)", ErrCorrupt, nodeCount)
	}
	type hNode struct {
		left  int16
		right int16
	}
	nodes := make([]hNode, nodeCount)
	for i := 0; i < nodeCount; i++ {
		nodes[i].left = int16(binary.LittleEndian.Uint16(b[pos : pos+2]))
		nodes[i].right = int16(binary.LittleEndian.Uint16(b[pos+2 : pos+4]))
		pos += 4
	}

	if nodeCount == 0 {
		if wantSum != 0 {
			return nil, origName, fmt.Errorf("%w: SQueeze checksum mismatch", ErrCorrupt)
		}
		return []byte{}, origName, nil
	}

	// Decode LSB-first Huffman bitstream followed by RLE90 expansion.
	var decoded []byte
	var bitBuf uint32
	bitCnt := 0
	readBit := func() (int, bool) {
		if bitCnt == 0 {
			if pos >= len(b) {
				return 0, false
			}
			bitBuf = uint32(b[pos])
			pos++
			bitCnt = 8
		}
		bit := int(bitBuf & 1)
		bitBuf >>= 1
		bitCnt--
		return bit, true
	}

	var lastByte byte
	inRLE := false
	for {
		cur := int16(0)
		for cur >= 0 {
			if int(cur) >= nodeCount {
				return nil, origName, fmt.Errorf("%w: SQueeze node index out of range", ErrCorrupt)
			}
			bit, ok := readBit()
			if !ok {
				return nil, origName, fmt.Errorf("%w: unexpected EOF in SQueeze bitstream", ErrCorrupt)
			}
			if bit == 0 {
				cur = nodes[cur].left
			} else {
				cur = nodes[cur].right
			}
		}
		sym := int(-(cur + 1))
		if sym == 256 { // SPEOF
			break
		}
		if sym < 0 || sym > 255 {
			return nil, origName, fmt.Errorf("%w: invalid SQueeze symbol %d", ErrCorrupt, sym)
		}
		ch := byte(sym)
		if inRLE {
			inRLE = false
			if ch == 0 {
				decoded = append(decoded, rle90Escape)
				lastByte = rle90Escape
			} else {
				for k := 1; k < int(ch); k++ {
					decoded = append(decoded, lastByte)
				}
			}
		} else if ch == rle90Escape {
			inRLE = true
		} else {
			decoded = append(decoded, ch)
			lastByte = ch
		}
		if len(decoded) > MaxProDOSImageSize {
			return nil, origName, fmt.Errorf("%w: SQueeze output exceeds size limit", ErrCorrupt)
		}
	}

	var gotSum uint16
	for _, c := range decoded {
		gotSum += uint16(c)
	}
	if gotSum != wantSum {
		return nil, origName, fmt.Errorf("%w: SQueeze checksum mismatch (got 0x%04X, want 0x%04X)", ErrCorrupt, gotSum, wantSum)
	}
	return decoded, origName, nil
}

// ExtractArchiveEntries writes unpacked ShrinkIt/NuFX or Binary II entries to
// destDir, preserving both forks, ProDOS metadata, and dates.
func ExtractArchiveEntries(entries []ArchiveEntry, opts ExtractOptions) (*ExtractResult, error) {
	destDir := opts.DestDir
	if destDir == "" {
		destDir = "."
	}
	res := &ExtractResult{
		DestDir: destDir,
		DryRun:  opts.DryRun,
	}
	for _, e := range entries {
		rel, err := safeRelPath(e.Path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Path, err)
		}
		if e.IsDir {
			if !opts.DryRun {
				if err := os.MkdirAll(filepath.Join(destDir, rel), 0o755); err != nil {
					return nil, err
				}
			}
			continue
		}
		outRel := rel
		if e.IsDiskImage {
			// Ensure disk image extracted from .sdk has a disk image extension.
			lower := strings.ToLower(outRel)
			if !strings.HasSuffix(lower, ".po") && !strings.HasSuffix(lower, ".do") && !strings.HasSuffix(lower, ".dsk") && !strings.HasSuffix(lower, ".2mg") {
				outRel += ".po"
			}
		} else if opts.NAPS {
			dir, base := filepath.Split(rel)
			outRel = filepath.Join(dir, FormatNAPS(base, e.FileType, e.AuxType))
		}
		outPath := filepath.Join(destDir, outRel)

		ef := ExtractedFile{
			EntryPath:    e.Path,
			OutputPath:   outPath,
			FileType:     e.FileTypeHex,
			AuxType:      e.AuxTypeHex,
			DataSize:     len(e.DataFork),
			ResourceSize: len(e.ResourceFork),
			Warnings:     append([]string(nil), e.Warnings...),
		}

		if !opts.DryRun {
			if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
				return nil, err
			}
			if err := fork.WriteOutput(outPath, e.DataFork, 0o644, opts.Overwrite); err != nil {
				return nil, err
			}
			if !e.IsDiskImage {
				be, err := WriteProDOSMetadata(outPath, e.FileType, e.AuxType, e.Access, e.ResourceFork, e.Created, e.Modified, opts.Backend, opts.SidecarStyle)
				if err != nil {
					return nil, fmt.Errorf("%s metadata: %w", outPath, err)
				}
				ef.Backend = be
			}
			if !e.Modified.IsZero() {
				_ = os.Chtimes(outPath, e.Modified, e.Modified)
			}
		}
		res.Files = append(res.Files, ef)
	}
	return res, nil
}

var _ = errors.New
