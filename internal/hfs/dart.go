package hfs

import (
	"errors"
	"fmt"
	"io"
	"sync"
)

// Apple DART (Disk Archive / Retrieval Tool) floppy image reader.
//
// Format (all big-endian):
//   +0x00 (1): srcCmp  — 0 = fast (Apple RLE), 1 = best (Apple LZH), 2 = uncompressed
//   +0x01 (1): srcType — 1=Mac 400/800K, 2=Lisa 400/800K, 3=Apple II 800K,
//                        16=Mac 1440K, 17=DOS 720K, 18=DOS 1440K
//   +0x02 (2): srcSize — disk size in KiB (400, 720, 800, 1440)
//   +0x04 (80 or 144): bLength — 40 uint16 entries (<= 800K) or 72 uint16 entries (1440K)
//   +0x54 or +0x94: block data chunks
//
// Each active block decodes to 20960 bytes: 40*512 = 20480 bytes of sector data
// followed by 40*12 = 480 bytes of tag data.
const (
	dartCmpRLE          uint8 = 0
	dartCmpLZH          uint8 = 1
	dartCmpUncompressed uint8 = 2

	dartBlockSectors = 40
	dartDataBytes    = dartBlockSectors * sectorSize // 20480
	dartTagBytes     = dartBlockSectors * 12         // 480
	dartBlockBytes   = dartDataBytes + dartTagBytes  // 20960

	dartSmallBlocks = 40
	dartLargeBlocks = 72

	dartUncompressedMarker uint16 = 0xFFFF
)

type dartBlock struct {
	compOff  int64
	compLen  int64
	uncomp   bool
	zeroFill bool
}

type dartHeader struct {
	cmp        uint8
	diskType   uint8
	sizeKiB    uint16
	headerLen  int64
	virtualSz  int64
	blocks     []dartBlock
}

func validDARTDiskType(diskType uint8, sizeKiB uint16) (tableEntries int, ok bool) {
	switch diskType {
	case 1, 2: // Macintosh or Lisa 400K/800K
		if sizeKiB == 400 || sizeKiB == 800 {
			return dartSmallBlocks, true
		}
	case 3: // Apple II 800K
		if sizeKiB == 800 {
			return dartSmallBlocks, true
		}
	case 17: // MS-DOS 720K
		if sizeKiB == 720 {
			return dartSmallBlocks, true
		}
	case 16, 18: // Macintosh or MS-DOS 1440K
		if sizeKiB == 1440 {
			return dartLargeBlocks, true
		}
	}
	return 0, false
}

func parseDARTHeader(r io.ReaderAt, size int64) (*dartHeader, error) {
	if size < 4+dartSmallBlocks*2 {
		return nil, errors.New("dart: file too small")
	}
	var prefix [4]byte
	m, err := r.ReadAt(prefix[:], 0)
	if (err != nil && !(err == io.EOF && m == len(prefix))) || m != len(prefix) {
		return nil, errors.New("dart: failed to read header prefix")
	}
	cmp := prefix[0]
	if cmp > dartCmpUncompressed {
		return nil, fmt.Errorf("dart: unsupported compression type %d", cmp)
	}
	diskType := prefix[1]
	sizeKiB := be16(prefix[2:4])
	tableEntries, ok := validDARTDiskType(diskType, sizeKiB)
	if !ok {
		return nil, fmt.Errorf("dart: unsupported disk type %d / size %d KiB", diskType, sizeKiB)
	}
	headerLen := int64(4 + tableEntries*2)
	if size < headerLen {
		return nil, errors.New("dart: file shorter than header")
	}
	tbl := make([]byte, tableEntries*2)
	m, err = r.ReadAt(tbl, 4)
	if (err != nil && !(err == io.EOF && m == len(tbl))) || m != len(tbl) {
		return nil, errors.New("dart: failed to read block length table")
	}

	activeBlocks := int(sizeKiB) / 20
	if activeBlocks <= 0 || activeBlocks > tableEntries {
		return nil, fmt.Errorf("dart: invalid active block count %d", activeBlocks)
	}
	// Unused trailing table entries must be zero.
	for i := activeBlocks; i < tableEntries; i++ {
		if be16(tbl[i*2:i*2+2]) != 0 {
			return nil, fmt.Errorf("dart: non-zero trailing block length at index %d", i)
		}
	}

	blocks := make([]dartBlock, activeBlocks)
	off := headerLen
	for i := 0; i < activeBlocks; i++ {
		rawLen := be16(tbl[i*2 : i*2+2])
		if rawLen == 0 {
			blocks[i] = dartBlock{zeroFill: true}
			continue
		}
		var byteLen int64
		uncomp := false
		if rawLen == dartUncompressedMarker {
			byteLen = dartBlockBytes
			uncomp = true
		} else {
			switch cmp {
			case dartCmpRLE:
				// Fast (RLE) lengths are stored in 16-bit words.
				byteLen = int64(rawLen) * 2
			case dartCmpLZH:
				// Best (LZH) lengths are stored in bytes.
				byteLen = int64(rawLen)
			case dartCmpUncompressed:
				if rawLen != dartBlockBytes {
					return nil, fmt.Errorf("dart: uncompressed block %d has unexpected length %d", i, rawLen)
				}
				byteLen = dartBlockBytes
				uncomp = true
			}
		}
		if off+byteLen > size {
			return nil, fmt.Errorf("dart: block %d [%d:+%d] exceeds file size %d", i, off, byteLen, size)
		}
		blocks[i] = dartBlock{
			compOff: off,
			compLen: byteLen,
			uncomp:  uncomp,
		}
		off += byteLen
	}
	if off != size {
		return nil, fmt.Errorf("dart: payload ends at %d, file size is %d", off, size)
	}

	return &dartHeader{
		cmp:       cmp,
		diskType:  diskType,
		sizeKiB:   sizeKiB,
		headerLen: headerLen,
		virtualSz: int64(sizeKiB) * 1024,
		blocks:    blocks,
	}, nil
}

// isDART checks whether r starts with a valid Apple DART floppy image header
// whose block length table accounts for the entire file size.
func isDART(r io.ReaderAt, size int64) bool {
	_, err := parseDARTHeader(r, size)
	return err == nil
}

type dartReader struct {
	r    io.ReaderAt
	hdr  *dartHeader
	size int64

	mu    sync.Mutex
	cache map[int][]byte
}

func openDART(r io.ReaderAt, size int64) (*dartReader, error) {
	hdr, err := parseDARTHeader(r, size)
	if err != nil {
		return nil, err
	}
	return &dartReader{
		r:     r,
		hdr:   hdr,
		size:  hdr.virtualSz,
		cache: make(map[int][]byte),
	}, nil
}

func (d *dartReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("dart: negative offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if off >= d.size {
		return 0, io.EOF
	}
	toRead := len(p)
	hitEOF := false
	if off+int64(toRead) > d.size {
		toRead = int(d.size - off)
		hitEOF = true
	}

	done := 0
	for done < toRead {
		cur := off + int64(done)
		blkIdx := int(cur / dartDataBytes)
		inOff := int(cur % dartDataBytes)
		avail := dartDataBytes - inOff
		if avail > toRead-done {
			avail = toRead - done
		}
		blkData, err := d.decodeBlock(blkIdx)
		if err != nil {
			return done, err
		}
		copy(p[done:done+avail], blkData[inOff:inOff+avail])
		done += avail
	}
	if hitEOF {
		return done, io.EOF
	}
	return done, nil
}

func (d *dartReader) decodeBlock(idx int) ([]byte, error) {
	d.mu.Lock()
	if cached, ok := d.cache[idx]; ok {
		d.mu.Unlock()
		return cached, nil
	}
	d.mu.Unlock()

	if idx < 0 || idx >= len(d.hdr.blocks) {
		return nil, fmt.Errorf("dart: block index %d out of range", idx)
	}
	blk := d.hdr.blocks[idx]
	if blk.zeroFill {
		zeros := make([]byte, dartDataBytes)
		d.mu.Lock()
		d.cache[idx] = zeros
		d.mu.Unlock()
		return zeros, nil
	}

	raw := make([]byte, blk.compLen)
	m, err := d.r.ReadAt(raw, blk.compOff)
	if (err != nil && !(err == io.EOF && m == len(raw))) || m != len(raw) {
		return nil, fmt.Errorf("dart: failed to read block %d: %w", idx, err)
	}

	var decoded []byte
	switch {
	case blk.uncomp || d.hdr.cmp == dartCmpUncompressed:
		decoded = raw
	case d.hdr.cmp == dartCmpRLE:
		decoded, err = decodeAppleRLE(raw, dartBlockBytes)
		if err != nil {
			return nil, fmt.Errorf("dart: block %d RLE: %w", idx, err)
		}
	case d.hdr.cmp == dartCmpLZH:
		decoded, err = decodeAppleLZH(raw, dartBlockBytes)
		if err != nil {
			return nil, fmt.Errorf("dart: block %d LZH: %w", idx, err)
		}
	default:
		return nil, fmt.Errorf("dart: unsupported compression %d", d.hdr.cmp)
	}

	// Keep the 20480-byte sector payload (discarding the trailing 480 tag bytes).
	out := make([]byte, dartDataBytes)
	copy(out, decoded)

	d.mu.Lock()
	d.cache[idx] = out
	d.mu.Unlock()
	return out, nil
}
