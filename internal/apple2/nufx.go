package apple2

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

var (
	nufxMasterMagic = []byte{0x4E, 0xF5, 0x46, 0xE9, 0x6C, 0xE5} // "NuFile" alternating high bit
	nufxRecordMagic = []byte{0x4E, 0xF5, 0x46, 0xD8}             // "NuFX" alternating high bit
)

const (
	nufxMasterHeaderLen = 48
	nufxThreadDescLen   = 16

	nufxClassMessage  = 0x0000
	nufxClassControl  = 0x0001
	nufxClassData     = 0x0002
	nufxClassFilename = 0x0003

	nufxKindDataFork  = 0x0000
	nufxKindDiskImage = 0x0001
	nufxKindRsrcFork  = 0x0002

	nufxFmtUncompressed = 0x0000
	nufxFmtSqueeze      = 0x0001
	nufxFmtLZW1         = 0x0002
	nufxFmtLZW2         = 0x0003

	lzwChunkSize = 4096
)

// IsNuFX reports whether b starts with a NuFX ("NuFile") master header.
func IsNuFX(b []byte) bool {
	return len(b) >= nufxMasterHeaderLen && bytes.Equal(b[0:6], nufxMasterMagic)
}

func decodeNuFXTime(b []byte) time.Time {
	if len(b) < 8 {
		return time.Time{}
	}
	sec := int(b[0])
	min := int(b[1])
	hour := int(b[2])
	year := int(b[3])
	day := int(b[4]) + 1
	month := int(b[5]) + 1
	if year == 0 && b[4] == 0 && b[5] == 0 && hour == 0 && min == 0 && sec == 0 {
		return time.Time{}
	}
	if year < 40 {
		year += 2000
	} else {
		year += 1900
	}
	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || min > 59 || sec > 59 {
		return time.Time{}
	}
	return time.Date(year, time.Month(month), day, hour, min, sec, 0, time.UTC)
}

type nufxThread struct {
	class   uint16
	format  uint16
	kind    uint16
	crc     uint16
	eof     uint32
	compEOF uint32
	data    []byte
}

// UnpackNuFX parses and decompresses a ShrinkIt/NuFX (.shk or .sdk) archive,
// verifying master, record, and thread CRCs before returning entries.
func UnpackNuFX(b []byte) ([]ArchiveEntry, error) {
	if !IsNuFX(b) {
		return nil, fmt.Errorf("%w: not a NuFX/ShrinkIt archive", ErrUnknownFormat)
	}
	wantMasterCRC := binary.LittleEndian.Uint16(b[6:8])
	gotMasterCRC := crc16XMODEM(0x0000, b[8:nufxMasterHeaderLen])
	if gotMasterCRC != wantMasterCRC {
		return nil, fmt.Errorf("%w: NuFX master header CRC mismatch (got 0x%04X, want 0x%04X)", ErrCorrupt, gotMasterCRC, wantMasterCRC)
	}
	totalRecords := binary.LittleEndian.Uint32(b[8:12])
	pos := nufxMasterHeaderLen

	var entries []ArchiveEntry
	for recIdx := uint32(0); recIdx < totalRecords; recIdx++ {
		if pos+58 > len(b) {
			return nil, fmt.Errorf("%w: truncated NuFX record %d at offset %d", ErrCorrupt, recIdx, pos)
		}
		if !bytes.Equal(b[pos:pos+4], nufxRecordMagic) {
			return nil, fmt.Errorf("%w: bad NuFX record magic at offset %d", ErrCorrupt, pos)
		}
		wantRecCRC := binary.LittleEndian.Uint16(b[pos+4 : pos+6])
		attribCount := int(binary.LittleEndian.Uint16(b[pos+6 : pos+8]))
		if attribCount < 58 || pos+attribCount > len(b) {
			return nil, fmt.Errorf("%w: invalid NuFX attrib_count %d", ErrCorrupt, attribCount)
		}
		recVersion := binary.LittleEndian.Uint16(b[pos+8 : pos+10])
		totalThreads := binary.LittleEndian.Uint32(b[pos+10 : pos+14])
		if totalThreads > 1024 {
			return nil, fmt.Errorf("%w: excessive NuFX thread count %d", ErrCorrupt, totalThreads)
		}
		pathSep := byte(binary.LittleEndian.Uint16(b[pos+16:pos+18]) & 0xFF)
		if pathSep == 0 {
			pathSep = '/'
		}
		access := uint16(binary.LittleEndian.Uint32(b[pos+18 : pos+22]))
		fileType := uint16(binary.LittleEndian.Uint32(b[pos+22 : pos+26]))
		extraType := binary.LittleEndian.Uint32(b[pos+26 : pos+30])
		storageType := binary.LittleEndian.Uint16(b[pos+30 : pos+32])
		created := decodeNuFXTime(b[pos+32 : pos+40])
		modified := decodeNuFXTime(b[pos+40 : pos+48])

		inlineNameLen := int(binary.LittleEndian.Uint16(b[pos+attribCount-2 : pos+attribCount]))
		nameStart := pos + attribCount
		threadsStart := nameStart + inlineNameLen
		threadsEnd := threadsStart + int(totalThreads)*nufxThreadDescLen
		if threadsEnd > len(b) {
			return nil, fmt.Errorf("%w: truncated NuFX record %d threads", ErrCorrupt, recIdx)
		}

		// Verify record header CRC (from byte 6 through end of thread descriptors).
		gotRecCRC := crc16XMODEM(0x0000, b[pos+6:threadsEnd])
		if gotRecCRC != wantRecCRC {
			return nil, fmt.Errorf("%w: NuFX record %d CRC mismatch (got 0x%04X, want 0x%04X)", ErrCorrupt, recIdx, gotRecCRC, wantRecCRC)
		}

		fileName := ""
		if inlineNameLen > 0 {
			fileName = string(b[nameStart:threadsStart])
		}

		threads := make([]nufxThread, totalThreads)
		tPos := threadsStart
		dataPos := threadsEnd
		for i := range threads {
			td := b[tPos : tPos+nufxThreadDescLen]
			tPos += nufxThreadDescLen
			th := nufxThread{
				class:   binary.LittleEndian.Uint16(td[0:2]),
				format:  binary.LittleEndian.Uint16(td[2:4]),
				kind:    binary.LittleEndian.Uint16(td[4:6]),
				crc:     binary.LittleEndian.Uint16(td[6:8]),
				eof:     binary.LittleEndian.Uint32(td[8:12]),
				compEOF: binary.LittleEndian.Uint32(td[12:16]),
			}
			end := dataPos + int(th.compEOF)
			if end > len(b) || end < dataPos {
				return nil, fmt.Errorf("%w: NuFX record %d thread %d truncated", ErrCorrupt, recIdx, i)
			}
			th.data = b[dataPos:end]
			dataPos = end
			threads[i] = th
		}
		pos = dataPos

		// Extract filename thread, comment, control, and data/resource/disk threads.
		var dataFork, rsrcFork []byte
		var comment string
		isDir := false
		isDisk := false
		compName := "stored"

		for _, th := range threads {
			switch th.class {
			case nufxClassFilename:
				n := int(th.eof)
				if n > len(th.data) {
					n = len(th.data)
				}
				if n > 0 {
					fileName = string(th.data[:n])
				}
			case nufxClassMessage:
				n := int(th.eof)
				if n > len(th.data) {
					n = len(th.data)
				}
				if n > 0 {
					comment = strings.TrimRight(string(th.data[:n]), "\x00")
				}
			case nufxClassControl:
				if th.kind == 0x0000 { // create directory
					isDir = true
				}
			case nufxClassData:
				expectedEOF := int(th.eof)
				if th.kind == nufxKindDiskImage {
					isDisk = true
					if expectedEOF == 0 && extraType > 0 {
						blkSz := int(storageType)
						if blkSz == 0 {
							blkSz = BlockSize
						}
						expectedEOF = int(extraType) * blkSz
					}
				}
				unpacked, cname, err := decompressNuFXThread(th, expectedEOF, recVersion)
				if err != nil {
					return nil, fmt.Errorf("NuFX record %d (%q): %w", recIdx, fileName, err)
				}
				compName = cname
				switch th.kind {
				case nufxKindDataFork, nufxKindDiskImage:
					dataFork = unpacked
				case nufxKindRsrcFork:
					rsrcFork = unpacked
				}
			}
		}

		if pathSep != '/' {
			fileName = strings.ReplaceAll(fileName, string(pathSep), "/")
		}
		fileName = strings.TrimLeft(fileName, "/")
		if fileName == "" {
			fileName = fmt.Sprintf("RECORD_%d", recIdx)
		}

		entries = append(entries, ArchiveEntry{
			Path:         fileName,
			IsDir:        isDir,
			IsDiskImage:  isDisk,
			FileType:     fileType,
			FileTypeHex:  fmt.Sprintf("$%02X", fileType),
			FileTypeCode: ProDOSFileTypeCode(fileType),
			AuxType:      extraType,
			AuxTypeHex:   fmt.Sprintf("$%04X", extraType),
			Access:       access,
			Created:      created,
			Modified:     modified,
			DataFork:     dataFork,
			ResourceFork: rsrcFork,
			DataSize:     len(dataFork),
			ResourceSize: len(rsrcFork),
			Comment:      comment,
			Compression:  compName,
			Warnings:     fork.ValidateProDOSName(filepath.Base(fileName)),
		})
	}
	return entries, nil
}

func decompressNuFXThread(th nufxThread, expectedEOF int, recVersion uint16) ([]byte, string, error) {
	if expectedEOF > MaxProDOSImageSize {
		return nil, "", fmt.Errorf("%w: NuFX thread EOF %d exceeds limit", ErrCorrupt, expectedEOF)
	}
	var out []byte
	var err error
	var cname string

	switch th.format {
	case nufxFmtUncompressed:
		cname = "stored"
		if expectedEOF > len(th.data) {
			return nil, cname, fmt.Errorf("%w: uncompressed thread shorter than EOF (%d < %d)", ErrCorrupt, len(th.data), expectedEOF)
		}
		out = append([]byte(nil), th.data[:expectedEOF]...)
		if recVersion >= 2 {
			got := crc16XMODEM(0xFFFF, out)
			if got != th.crc {
				return nil, cname, fmt.Errorf("%w: uncompressed thread CRC mismatch (got 0x%04X, want 0x%04X)", ErrCorrupt, got, th.crc)
			}
		}

	case nufxFmtSqueeze:
		cname = "squeeze"
		out, _, err = unsqueeze(th.data)
		if err != nil {
			return nil, cname, err
		}
		if recVersion >= 2 {
			got := crc16XMODEM(0xFFFF, out)
			if got != th.crc {
				return nil, cname, fmt.Errorf("%w: SQueeze thread CRC mismatch (got 0x%04X, want 0x%04X)", ErrCorrupt, got, th.crc)
			}
		}

	case nufxFmtLZW1:
		cname = "lzw1"
		out, err = decodeLZW1(th.data, expectedEOF)
		if err != nil {
			return nil, cname, err
		}
		if recVersion >= 2 {
			got := crc16XMODEM(0xFFFF, out)
			if got != th.crc {
				return nil, cname, fmt.Errorf("%w: LZW/1 thread CRC mismatch (got 0x%04X, want 0x%04X)", ErrCorrupt, got, th.crc)
			}
		}

	case nufxFmtLZW2:
		cname = "lzw2"
		out, err = decodeLZW2(th.data, expectedEOF)
		if err != nil {
			return nil, cname, err
		}
		if recVersion >= 3 {
			got := crc16XMODEM(0xFFFF, out)
			if got != th.crc {
				return nil, cname, fmt.Errorf("%w: LZW/2 thread CRC mismatch (got 0x%04X, want 0x%04X)", ErrCorrupt, got, th.crc)
			}
		}

	default:
		return nil, "", fmt.Errorf("%w: unsupported NuFX compression format 0x%04X", ErrUnsupported, th.format)
	}
	return out, cname, nil
}

// expandRLE expands ShrinkIt RLE encoding: escape byte followed by value and
// count (emits value count+1 times).
func expandRLE(src []byte, esc byte, maxOut int) []byte {
	out := make([]byte, 0, maxOut)
	for i := 0; i < len(src) && len(out) < maxOut; {
		if src[i] == esc && i+2 < len(src) {
			val := src[i+1]
			cnt := int(src[i+2]) + 1
			for k := 0; k < cnt && len(out) < maxOut; k++ {
				out = append(out, val)
			}
			i += 3
		} else {
			out = append(out, src[i])
			i++
		}
	}
	return out
}

// lzwState implements ShrinkIt's 9..12-bit LSB-first dynamic LZW decoder.
type lzwState struct {
	prefix    [4096]int16
	suffix    [4096]byte
	nextEntry int
	bitWidth  uint
	mask      uint32
	hasClear  bool // true for LZW/1 (clear code = 256, entries start at 257), false for LZW/2 (entries start at 256)
}

func (s *lzwState) reset(hasClear bool) {
	s.hasClear = hasClear
	if hasClear {
		s.nextEntry = 257
	} else {
		s.nextEntry = 256
	}
	s.bitWidth = 9
	s.mask = (1 << 9) - 1
}

func (s *lzwState) decodeChunk(src []byte, pos *int, wantBytes int) ([]byte, error) {
	out := make([]byte, 0, wantBytes)
	var bitBuf uint32
	bitCnt := uint(0)

	readCode := func() (int, error) {
		for bitCnt < s.bitWidth {
			if *pos >= len(src) {
				return 0, fmt.Errorf("%w: unexpected EOF in LZW stream", ErrCorrupt)
			}
			bitBuf |= uint32(src[*pos]) << bitCnt
			*pos++
			bitCnt += 8
		}
		code := int(bitBuf & s.mask)
		bitBuf >>= s.bitWidth
		bitCnt -= s.bitWidth
		return code, nil
	}

	stack := make([]byte, 0, 4096)
	oldCode := -1
	var finChar byte

	for len(out) < wantBytes {
		code, err := readCode()
		if err != nil {
			return nil, err
		}
		if s.hasClear && code == 256 {
			s.reset(true)
			oldCode = -1
			continue
		}
		if oldCode == -1 {
			if code >= s.nextEntry {
				return nil, fmt.Errorf("%w: invalid initial LZW code %d (next %d)", ErrCorrupt, code, s.nextEntry)
			}
			inCode := code
			stack = stack[:0]
			for code >= 256 {
				if code >= 4096 || len(stack) >= 4096 {
					return nil, fmt.Errorf("%w: corrupt LZW string chain", ErrCorrupt)
				}
				stack = append(stack, s.suffix[code])
				code = int(s.prefix[code])
			}
			finChar = byte(code)
			stack = append(stack, finChar)
			for i := len(stack) - 1; i >= 0 && len(out) < wantBytes; i-- {
				out = append(out, stack[i])
			}
			oldCode = inCode
			continue
		}

		inCode := code
		stack = stack[:0]
		if code >= s.nextEntry {
			if code > s.nextEntry {
				return nil, fmt.Errorf("%w: out-of-range LZW code %d (next %d)", ErrCorrupt, code, s.nextEntry)
			}
			stack = append(stack, finChar)
			code = oldCode
		}
		for code >= 256 {
			if code >= 4096 || len(stack) >= 4096 {
				return nil, fmt.Errorf("%w: corrupt LZW string chain", ErrCorrupt)
			}
			stack = append(stack, s.suffix[code])
			code = int(s.prefix[code])
		}
		finChar = byte(code)
		stack = append(stack, finChar)

		for i := len(stack) - 1; i >= 0 && len(out) < wantBytes; i-- {
			out = append(out, stack[i])
		}

		if s.nextEntry < 4096 {
			s.prefix[s.nextEntry] = int16(oldCode)
			s.suffix[s.nextEntry] = finChar
			s.nextEntry++
			// ShrinkIt bumps bit width when nextEntry reaches 2^bitWidth - 1
			// (for LZW/1) or 2^bitWidth - 1 (for LZW/2) before reading the next code.
			if s.bitWidth < 12 && s.nextEntry >= (1<<s.bitWidth)-1 {
				s.bitWidth++
				s.mask = (1 << s.bitWidth) - 1
			}
		}
		oldCode = inCode
	}
	return out, nil
}

// decodeLZW1 decompresses a ShrinkIt LZW/1 thread and checks its embedded CRC.
func decodeLZW1(src []byte, expectedEOF int) ([]byte, error) {
	if expectedEOF == 0 {
		return []byte{}, nil
	}
	if len(src) < 4 {
		return nil, fmt.Errorf("%w: truncated LZW/1 header", ErrCorrupt)
	}
	wantCRC := binary.LittleEndian.Uint16(src[0:2])
	rleChar := src[3]
	pos := 4

	out := make([]byte, 0, expectedEOF)
	var st lzwState

	for len(out) < expectedEOF {
		if pos+3 > len(src) {
			return nil, fmt.Errorf("%w: truncated LZW/1 chunk header", ErrCorrupt)
		}
		rleLen := int(binary.LittleEndian.Uint16(src[pos : pos+2]))
		lzwFlag := src[pos+2]
		pos += 3
		if rleLen > lzwChunkSize {
			return nil, fmt.Errorf("%w: invalid LZW/1 chunk rleLen %d", ErrCorrupt, rleLen)
		}
		var chunk []byte
		var err error
		if lzwFlag != 0 {
			st.reset(true)
			chunk, err = st.decodeChunk(src, &pos, rleLen)
			if err != nil {
				return nil, err
			}
		} else {
			if pos+rleLen > len(src) {
				return nil, fmt.Errorf("%w: truncated uncompressed LZW/1 chunk", ErrCorrupt)
			}
			chunk = src[pos : pos+rleLen]
			pos += rleLen
		}
		need := expectedEOF - len(out)
		if need > lzwChunkSize {
			need = lzwChunkSize
		}
		if rleLen < lzwChunkSize {
			chunk = expandRLE(chunk, rleChar, need)
		}
		if len(chunk) > need {
			chunk = chunk[:need]
		}
		out = append(out, chunk...)
	}

	gotCRC := crc16XMODEM(0x0000, out)
	if gotCRC != wantCRC {
		return nil, fmt.Errorf("%w: LZW/1 embedded CRC mismatch (got 0x%04X, want 0x%04X)", ErrCorrupt, gotCRC, wantCRC)
	}
	return out, nil
}

// decodeLZW2 decompresses a ShrinkIt LZW/2 thread.
func decodeLZW2(src []byte, expectedEOF int) ([]byte, error) {
	if expectedEOF == 0 {
		return []byte{}, nil
	}
	if len(src) < 2 {
		return nil, fmt.Errorf("%w: truncated LZW/2 header", ErrCorrupt)
	}
	rleChar := src[1]
	pos := 2

	out := make([]byte, 0, expectedEOF)
	var st lzwState
	st.reset(true)

	for len(out) < expectedEOF {
		if pos+2 > len(src) {
			return nil, fmt.Errorf("%w: truncated LZW/2 chunk header", ErrCorrupt)
		}
		hdr := binary.LittleEndian.Uint16(src[pos : pos+2])
		pos += 2
		rleLen := int(hdr & 0x1FFF)
		lzwFlag := (hdr & 0x8000) != 0
		if rleLen > lzwChunkSize {
			return nil, fmt.Errorf("%w: invalid LZW/2 chunk rleLen %d", ErrCorrupt, rleLen)
		}
		var chunk []byte
		var err error
		if lzwFlag {
			if pos+2 > len(src) {
				return nil, fmt.Errorf("%w: truncated LZW/2 compressed length", ErrCorrupt)
			}
			// 2-byte LE compressed length of this chunk's LZW stream (excluding the 4-byte chunk header?
			// NuFX LZW/2 stores lzwLen as the length of the LZW data plus the 4 header bytes if lzwLen > 4;
			// decodeChunk stops as soon as rleLen bytes are decoded, and we advance pos to the chunk boundary).
			lzwLen := int(binary.LittleEndian.Uint16(src[pos : pos+2]))
			pos += 2
			chunkStart := pos
			chunk, err = st.decodeChunk(src, &pos, rleLen)
			if err != nil {
				return nil, err
			}
			// Align pos to the exact chunk boundary recorded in lzwLen.
			if lzwLen >= 4 && chunkStart+(lzwLen-4) <= len(src) {
				pos = chunkStart + (lzwLen - 4)
			}
			// ShrinkIt LZW/2 advances the dictionary index by 1 when flushing
			// the final code at the end of a chunk.
			if st.nextEntry < 4096 {
				st.nextEntry++
				if st.bitWidth < 12 && st.nextEntry >= (1<<st.bitWidth)-1 {
					st.bitWidth++
					st.mask = (1 << st.bitWidth) - 1
				}
			}
		} else {
			if pos+rleLen > len(src) {
				return nil, fmt.Errorf("%w: truncated uncompressed LZW/2 chunk", ErrCorrupt)
			}
			chunk = src[pos : pos+rleLen]
			pos += rleLen
			st.reset(true)
		}
		need := expectedEOF - len(out)
		if need > lzwChunkSize {
			need = lzwChunkSize
		}
		if rleLen < lzwChunkSize {
			chunk = expandRLE(chunk, rleChar, need)
		}
		if len(chunk) > need {
			chunk = chunk[:need]
		}
		out = append(out, chunk...)
	}
	return out, nil
}
