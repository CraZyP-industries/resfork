package apple2

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

const (
	dos33VTOCTrack  = 17
	dos33VTOCSector = 0
)

func scoreDOS33(raw []byte, order string) int {
	vtoc, err := readSectorFrom(raw, order, dos33VTOCTrack, dos33VTOCSector)
	if err != nil {
		return 0
	}
	catTrack := int(vtoc[1])
	catSector := int(vtoc[2])
	dosVer := vtoc[3]
	tracks := int(vtoc[0x34])
	sectors := int(vtoc[0x35])
	bytesPerSec := int(binary.LittleEndian.Uint16(vtoc[0x36:0x38]))

	if dosVer < 1 || dosVer > 3 || sectors != 16 || bytesPerSec != SectorSize {
		return 0
	}
	if tracks != 35 && tracks != 40 {
		return 0
	}
	if catTrack < 1 || catTrack >= tracks || catSector >= sectors {
		return 0
	}
	score := 10
	// Follow catalog chain and verify first file's T/S list to distinguish
	// DOS order from ProDOS order (sectors 0 and 15 are fixed points of the
	// 140K interleave, while sectors 1..14 differ).
	cat, err := readSectorFrom(raw, order, catTrack, catSector)
	if err != nil {
		return score
	}
	nextT, nextS := int(cat[1]), int(cat[2])
	if nextT > 0 && nextT < tracks && nextS < sectors && nextS != 0 && nextS != 15 {
		if cat2, err := readSectorFrom(raw, order, nextT, nextS); err == nil {
			n2T, n2S := int(cat2[1]), int(cat2[2])
			if (n2T == nextT && n2S == nextS-1) || (n2T == 0 && n2S == 0 && cat2[11] != 0) {
				score += 4
			}
		}
	}
	for i := 0; i < 7; i++ {
		off := 11 + i*35
		tsT, tsS := int(cat[off]), int(cat[off+1])
		if tsT == 0x00 {
			break
		}
		if tsT == 0xFF || tsT >= tracks || tsS >= sectors {
			continue
		}
		if ts, err := readSectorFrom(raw, order, tsT, tsS); err == nil {
			dt, ds := int(ts[12]), int(ts[13])
			if dt > 0 && dt < tracks && ds < sectors {
				score += 3
				if tsS != 0 && tsS != 15 {
					score += 4 // non-fixed-point T/S list confirmed
				}
			}
		}
		break
	}
	return score
}

func dos33TypeInfo(rawType byte) (letter string, prodosType uint16, defaultAux uint32) {
	switch rawType & 0x7F {
	case 0x00:
		return "T", 0x04, 0x0000 // TXT
	case 0x01:
		return "I", 0xFA, 0x0000 // INT
	case 0x02:
		return "A", 0xFC, 0x0801 // BAS
	case 0x04:
		return "B", 0x06, 0x0000 // BIN
	case 0x08:
		return "S", 0x06, 0x0000 // S-type
	case 0x10:
		return "R", 0xFE, 0x0000 // REL
	case 0x20:
		return "a", 0x06, 0x0000 // A-type (new)
	case 0x40:
		return "b", 0x06, 0x0000 // B-type (new)
	default:
		return "?", 0x00, 0x0000
	}
}

func decodeDOS33Name(raw []byte) string {
	b := make([]byte, len(raw))
	for i, c := range raw {
		ch := c & 0x7F
		if ch < 0x20 || ch == 0x7F {
			ch = '?'
		}
		b[i] = ch
	}
	return strings.TrimRight(string(b), " ")
}

func parseDOS33(d *Disk) error {
	vtoc, err := d.ReadSector(dos33VTOCTrack, dos33VTOCSector)
	if err != nil {
		return err
	}
	d.DOSVolume = int(vtoc[6])
	d.VolumeName = fmt.Sprintf("DOS 3.3 Volume %d", d.DOSVolume)
	tracks := int(vtoc[0x34])
	if tracks == 0 {
		tracks = Tracks140K
	}

	curT := int(vtoc[1])
	curS := int(vtoc[2])
	visited := map[[2]int]bool{}

	for curT != 0 {
		key := [2]int{curT, curS}
		if visited[key] || curT >= tracks || curS >= SectorsPerTrack {
			break
		}
		visited[key] = true

		sec, err := d.ReadSector(curT, curS)
		if err != nil {
			return err
		}
		for i := 0; i < 7; i++ {
			off := 11 + i*35
			rec := sec[off : off+35]
			tsTrack := rec[0]
			tsSector := rec[1]
			if tsTrack == 0x00 {
				// End of catalog entries in this sector.
				break
			}
			if tsTrack == 0xFF {
				// Deleted file.
				continue
			}
			rawType := rec[2]
			locked := rawType&0x80 != 0
			name := decodeDOS33Name(rec[3:33])
			if name == "" {
				continue
			}
			secCount := int(binary.LittleEndian.Uint16(rec[33:35]))
			letter, pType, aux := dos33TypeInfo(rawType)
			access := uint16(fork.DefaultProDOSAccess)
			if locked {
				access = 0x0021 // read + backup only
			}

			e := Entry{
				Path:         name,
				Name:         name,
				IsDir:        false,
				FileType:     pType,
				FileTypeHex:  fmt.Sprintf("$%02X", pType),
				FileTypeCode: ProDOSFileTypeCode(pType),
				AuxType:      aux,
				AuxTypeHex:   fmt.Sprintf("$%04X", aux),
				Access:       access,
				BlocksUsed:   (secCount + 1) / 2,
				DOSFileType:  letter,
				Locked:       locked,
				Warnings:     fork.ValidateProDOSName(name),
				tsTrack:      tsTrack,
				tsSector:     tsSector,
				dosRawType:   rawType,
			}

			// Peek first data sector to determine accurate size and aux type (load address).
			if payload, perr := d.readDOS33File(&e); perr == nil {
				e.DataSize = len(payload)
				e.AuxTypeHex = fmt.Sprintf("$%04X", e.AuxType)
			}

			d.Entries = append(d.Entries, e)
		}
		curT = int(sec[1])
		curS = int(sec[2])
	}
	return nil
}

func (d *Disk) readDOS33File(e *Entry) ([]byte, error) {
	var raw []byte
	curT := int(e.tsTrack)
	curS := int(e.tsSector)
	visited := map[[2]int]bool{}
	maxSectors := len(d.raw) / SectorSize

	for curT != 0 {
		key := [2]int{curT, curS}
		if visited[key] || curS >= SectorsPerTrack {
			break
		}
		visited[key] = true
		ts, err := d.ReadSector(curT, curS)
		if err != nil {
			return nil, err
		}
		nextT := int(ts[1])
		nextS := int(ts[2])

		// Find last non-zero T/S pair in this T/S list sector (unless chained).
		lastPair := -1
		for i := 0; i < 122; i++ {
			t := int(ts[12+i*2])
			s := int(ts[12+i*2+1])
			if t != 0 || s != 0 {
				lastPair = i
			}
		}
		limit := lastPair + 1
		if nextT != 0 {
			limit = 122
		}
		for i := 0; i < limit; i++ {
			t := int(ts[12+i*2])
			s := int(ts[12+i*2+1])
			if len(raw)/SectorSize >= maxSectors {
				break
			}
			if t == 0 && s == 0 {
				raw = append(raw, make([]byte, SectorSize)...)
				continue
			}
			sec, err := d.ReadSector(t, s)
			if err != nil {
				return nil, err
			}
			raw = append(raw, sec...)
		}
		curT = nextT
		curS = nextS
	}

	ft := e.dosRawType & 0x7F
	switch ft {
	case 0x04: // Binary (B): 2-byte load address + 2-byte length
		if len(raw) >= 4 {
			loadAddr := uint32(binary.LittleEndian.Uint16(raw[0:2]))
			length := int(binary.LittleEndian.Uint16(raw[2:4]))
			e.AuxType = loadAddr
			if 4+length <= len(raw) {
				return raw[4 : 4+length], nil
			}
			return raw[4:], nil
		}
	case 0x01, 0x02: // Integer BASIC (I) or Applesoft BASIC (A): 2-byte length
		if len(raw) >= 2 {
			length := int(binary.LittleEndian.Uint16(raw[0:2]))
			if 2+length <= len(raw) {
				return raw[2 : 2+length], nil
			}
			return raw[2:], nil
		}
	case 0x00: // Text (T): NUL-terminated in last sector
		if idx := bytes.IndexByte(raw, 0x00); idx >= 0 {
			return raw[:idx], nil
		}
	}
	return raw, nil
}
