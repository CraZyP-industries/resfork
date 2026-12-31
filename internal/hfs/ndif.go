package hfs

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

const (
	bcemHeaderSize = 128
	bcemEntrySize  = 12

	// Disk Copy 6 NDIF bcem chunk types.
	ndifChunkZero    uint8 = 0x00
	ndifChunkRaw     uint8 = 0x02
	ndifChunkKenCode uint8 = 0x80
	ndifChunkRLE     uint8 = 0x81
	ndifChunkLZH     uint8 = 0x82
	ndifChunkStuffIt uint8 = 0xF0
	ndifChunkADC     uint8 = 0x83
	ndifChunkEnd     uint8 = 0xFF
)

// OpenNDIFReader opens a Disk Copy 6 NDIF disk image given its data fork reader
// and raw Macintosh resource fork bytes (containing a 'bcem' resource).
func OpenNDIFReader(data io.ReaderAt, dataSize int64, rsrcFork []byte) (*Volume, error) {
	if len(rsrcFork) == 0 {
		return nil, fmt.Errorf("%w: Disk Copy 6 NDIF image requires its resource fork ('bcem' resource) intact", ErrCompressedImage)
	}
	bcem, found, err := extractRsrcByType(rsrcFork, "bcem")
	if err != nil {
		return nil, fmt.Errorf("ndif: parse resource fork: %w", err)
	}
	if !found {
		return nil, fmt.Errorf("%w: Disk Copy 6 NDIF resource fork has no 'bcem' block map", ErrCompressedImage)
	}
	bmr, err := parseBCEM(data, dataSize, bcem)
	if err != nil {
		return nil, err
	}
	return openVolumeReader(bmr, bmr.size, ContainerNDIF)
}

// parseBCEM decodes a Disk Copy 6 NDIF 'bcem' resource block map into a
// random-access blockMapReader over the NDIF data fork.
func parseBCEM(data io.ReaderAt, dataSize int64, bcem []byte) (*blockMapReader, error) {
	return parseBCEMSegment(data, dataSize, bcem, false)
}

// errSegmentedNDIF is returned when a single NDIF file is one part of a
// segmented image and the caller did not ask to join the parts.
var errSegmentedNDIF = errors.New("segmented NDIF")

func parseBCEMSegment(data io.ReaderAt, dataSize int64, bcem []byte, allowSegmented bool) (*blockMapReader, error) {
	if len(bcem) < bcemHeaderSize {
		return nil, fmt.Errorf("ndif: bcem resource too short (%d bytes)", len(bcem))
	}
	// The bcem header is: version u16, driver u16, name Str63 (64 bytes),
	// then sectors, max sectors per chunk, data offset, CRC, segmented flag.
	totalBlocks := uint64(be32(bcem[68:72]))
	dataOffset := uint64(be32(bcem[76:80]))
	if be32(bcem[84:88]) != 0 && !allowSegmented {
		return nil, fmt.Errorf("%w: %w: segmented Disk Copy 6 NDIF images (split across several files) are not supported; join the segments with Disk Copy first", ErrCompressedImage, errSegmentedNDIF)
	}
	if len(bcem) >= 120 && be32(bcem[116:120]) != 0 {
		return nil, fmt.Errorf("%w: encrypted ShrinkWrap disk images are not supported", ErrCompressedImage)
	}
	numEntries := int(be32(bcem[124:128]))
	if numEntries <= 0 || numEntries > maxTotalBlockChunks {
		return nil, fmt.Errorf("ndif: invalid bcem entry count %d", numEntries)
	}
	if bcemHeaderSize+numEntries*bcemEntrySize > len(bcem) {
		return nil, fmt.Errorf("ndif: bcem entry count %d exceeds resource size %d", numEntries, len(bcem))
	}

	type rawEntry struct {
		sector  uint64
		typ     uint8
		dataOff uint64
		dataLen uint64
	}
	entries := make([]rawEntry, 0, numEntries)
	for i := 0; i < numEntries; i++ {
		off := bcemHeaderSize + i*bcemEntrySize
		sec := uint64(bcem[off])<<16 | uint64(bcem[off+1])<<8 | uint64(bcem[off+2])
		entries = append(entries, rawEntry{
			sector:  sec,
			typ:     bcem[off+3],
			dataOff: uint64(be32(bcem[off+4 : off+8])),
			dataLen: uint64(be32(bcem[off+8 : off+12])),
		})
	}

	chunks := make([]blockChunk, 0, len(entries))
	maxSector := totalBlocks
	for i, e := range entries {
		if e.typ == ndifChunkEnd {
			if e.sector > maxSector {
				maxSector = e.sector
			}
			break
		}
		var endSec uint64
		if i+1 < len(entries) {
			endSec = entries[i+1].sector
		} else {
			endSec = totalBlocks
		}
		if endSec < e.sector {
			return nil, fmt.Errorf("ndif: bcem entry %d has non-monotonic sector %d -> %d", i, e.sector, endSec)
		}
		secCount := endSec - e.sector
		if secCount == 0 {
			continue
		}

		var codec blockCodec
		switch e.typ {
		case ndifChunkZero:
			codec = codecZero
		case ndifChunkRaw:
			codec = codecRaw
		case ndifChunkADC:
			codec = codecADC
		case ndifChunkKenCode:
			codec = codecKenCode
		case ndifChunkRLE:
			codec = codecAppleRLE
		case ndifChunkLZH:
			codec = codecAppleLZH
		case ndifChunkStuffIt:
			codec = codecShrinkWrap
		default:
			return nil, fmt.Errorf("%w: unsupported Disk Copy 6 NDIF chunk type 0x%02x", ErrCompressedImage, e.typ)
		}

		uncompBytes := secCount * sectorSize
		if codec != codecZero && codec != codecRaw && uncompBytes > maxChunkDecompBytes {
			return nil, fmt.Errorf("ndif: chunk %d decompressed size %d exceeds limit %d", i, uncompBytes, maxChunkDecompBytes)
		}
		if codec != codecZero {
			e.dataOff += dataOffset
			if e.dataOff < dataOffset || e.dataLen > uint64(dataSize) || e.dataOff > uint64(dataSize)-e.dataLen {
				return nil, fmt.Errorf("ndif: chunk %d data range [%d:+%d] is outside data fork (%d bytes)", i, e.dataOff, e.dataLen, dataSize)
			}
		}

		chunks = append(chunks, blockChunk{
			startOff: int64(e.sector) * sectorSize,
			endOff:   int64(endSec) * sectorSize,
			compOff:  int64(e.dataOff),
			compLen:  int64(e.dataLen),
			codec:    codec,
		})
		if endSec > maxSector {
			maxSector = endSec
		}
	}

	if maxSector == 0 || maxSector > uint64(maxVirtualImageSize/sectorSize) {
		return nil, fmt.Errorf("ndif: virtual sector count %d is out of range", maxSector)
	}
	return newBlockMapReader(data, dataSize, int64(maxSector)*sectorSize, chunks)
}

// extractRsrcByType extracts the first resource of wantType (preferring ID 128)
// from a raw Macintosh Resource Manager fork without importing internal/rsrc.
func extractRsrcByType(b []byte, wantType string) ([]byte, bool, error) {
	if len(wantType) != 4 {
		return nil, false, errors.New("resource type must be 4 bytes")
	}
	if len(b) < 16 {
		return nil, false, errors.New("resource fork too short for header")
	}
	dataOff := uint64(be32(b[0:4]))
	mapOff := uint64(be32(b[4:8]))
	dataLen := uint64(be32(b[8:12]))
	mapLen := uint64(be32(b[12:16]))

	total := uint64(len(b))
	if dataOff > total || dataLen > total-dataOff {
		return nil, false, errors.New("resource fork data section out of bounds")
	}
	if mapOff > total || mapLen > total-mapOff || mapLen < 30 {
		return nil, false, errors.New("resource fork map section out of bounds")
	}

	rmap := b[mapOff : mapOff+mapLen]
	rdata := b[dataOff : dataOff+dataLen]
	typeListOff := uint64(be16(rmap[24:26]))
	if typeListOff+2 > mapLen {
		return nil, false, errors.New("resource fork type list out of bounds")
	}

	numTypesRaw := be16(rmap[typeListOff : typeListOff+2])
	if numTypesRaw == 0xFFFF {
		return nil, false, nil
	}
	numTypes := int(numTypesRaw) + 1
	if typeListOff+2+uint64(numTypes)*8 > mapLen {
		return nil, false, errors.New("resource fork type list truncated")
	}

	var firstMatch []byte
	for i := 0; i < numTypes; i++ {
		teOff := typeListOff + 2 + uint64(i)*8
		typ := string(rmap[teOff : teOff+4])
		if typ != wantType {
			continue
		}
		count := int(be16(rmap[teOff+4:teOff+6])) + 1
		refOff := typeListOff + uint64(be16(rmap[teOff+6:teOff+8]))
		if refOff+uint64(count)*12 > mapLen {
			return nil, false, errors.New("resource fork reference list truncated")
		}
		for j := 0; j < count; j++ {
			re := rmap[refOff+uint64(j)*12 : refOff+uint64(j+1)*12]
			id := int16(be16(re[0:2]))
			dOff := uint64(re[5])<<16 | uint64(re[6])<<8 | uint64(re[7])
			if dOff+4 > dataLen {
				return nil, false, errors.New("resource data entry out of bounds")
			}
			rLen := uint64(be32(rdata[dOff : dOff+4]))
			if dOff+4+rLen > dataLen {
				return nil, false, errors.New("resource data payload out of bounds")
			}
			payload := make([]byte, rLen)
			copy(payload, rdata[dOff+4:dOff+4+rLen])
			if id == 128 {
				return payload, true, nil
			}
			if firstMatch == nil {
				firstMatch = payload
			}
		}
	}
	if firstMatch != nil {
		return firstMatch, true, nil
	}
	return nil, false, nil
}

// looksLikeBareNDIF returns true when a file path or Finder Type/Creator
// indicates a Disk Copy 6 NDIF image whose resource fork is missing.
func looksLikeBareNDIF(path, finderType, finderCreator string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".ndif" || ext == ".smi" {
		return true
	}
	if (finderType == "rohd" || finderType == "dimg") && finderCreator == "ddsk" {
		return true
	}
	return false
}

// extractAllRsrcByType returns all resource payloads matching wantType in the
// given raw Macintosh resource fork, ordered by resource ID ascending.
func extractAllRsrcByType(b []byte, wantType string) ([][]byte, error) {
	if len(b) < 16 {
		return nil, errors.New("resource fork too short")
	}
	dataOff := uint64(be32(b[0:4]))
	mapOff := uint64(be32(b[4:8]))
	dataLen := uint64(be32(b[8:12]))
	mapLen := uint64(be32(b[12:16]))

	total := uint64(len(b))
	if dataOff > total || dataLen > total-dataOff {
		return nil, errors.New("resource fork data section out of bounds")
	}
	if mapOff > total || mapLen > total-mapOff || mapLen < 30 {
		return nil, errors.New("resource fork map section out of bounds")
	}

	rmap := b[mapOff : mapOff+mapLen]
	rdata := b[dataOff : dataOff+dataLen]
	typeListOff := uint64(be16(rmap[24:26]))
	if typeListOff+2 > mapLen {
		return nil, errors.New("resource fork type list out of bounds")
	}

	numTypesRaw := be16(rmap[typeListOff : typeListOff+2])
	if numTypesRaw == 0xFFFF {
		return nil, nil
	}
	numTypes := int(numTypesRaw) + 1
	if typeListOff+2+uint64(numTypes)*8 > mapLen {
		return nil, errors.New("resource fork type list truncated")
	}

	type item struct {
		id   int16
		data []byte
	}
	var items []item
	for i := 0; i < numTypes; i++ {
		teOff := typeListOff + 2 + uint64(i)*8
		typ := string(rmap[teOff : teOff+4])
		if typ != wantType {
			continue
		}
		count := int(be16(rmap[teOff+4:teOff+6])) + 1
		refOff := typeListOff + uint64(be16(rmap[teOff+6:teOff+8]))
		if refOff+uint64(count)*12 > mapLen {
			return nil, errors.New("resource fork reference list truncated")
		}
		for j := 0; j < count; j++ {
			re := rmap[refOff+uint64(j)*12 : refOff+uint64(j+1)*12]
			id := int16(be16(re[0:2]))
			dOff := uint64(re[5])<<16 | uint64(re[6])<<8 | uint64(re[7])
			if dOff+4 > dataLen {
				return nil, errors.New("resource data entry out of bounds")
			}
			rLen := uint64(be32(rdata[dOff : dOff+4]))
			if dOff+4+rLen > dataLen {
				return nil, errors.New("resource data payload out of bounds")
			}
			payload := make([]byte, rLen)
			copy(payload, rdata[dOff+4:dOff+4+rLen])
			items = append(items, item{id: id, data: payload})
		}
	}
	// Stable sort by resource ID ascending.
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].id < items[j-1].id; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
	out := make([][]byte, len(items))
	for i, it := range items {
		out[i] = it.data
	}
	return out, nil
}
