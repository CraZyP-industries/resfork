package hfs

import (
	"bytes"
	"compress/bzip2"
	"compress/zlib"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

const (
	udifTrailerSize = 512
	udifMagic       = "koly"
	udifVersion     = 4

	mishMagic      = "mish"
	mishHeaderSize = 204
	mishChunkSize  = 40

	// UDIF blkx / mish chunk entry types.
	udifChunkZero    uint32 = 0x00000000
	udifChunkRaw     uint32 = 0x00000001
	udifChunkIgnore  uint32 = 0x00000002
	udifChunkADC     uint32 = 0x80000004
	udifChunkZlib    uint32 = 0x80000005
	udifChunkBzip2   uint32 = 0x80000006
	udifChunkLZFSE   uint32 = 0x80000007
	udifChunkLZMA    uint32 = 0x80000008
	udifChunkComment uint32 = 0x7FFFFFFE
	udifChunkEnd     uint32 = 0xFFFFFFFF

	// Safety limits against malformed images and zip bombs.
	maxUDIFXMLSize      = 16 << 20 // 16 MiB XML plist
	maxVirtualImageSize = 4 << 30  // 4 GiB virtual disk
	maxChunkDecompBytes = 64 << 20 // 64 MiB single decompressed chunk
	maxChunkCompBytes   = 64 << 20 // 64 MiB single compressed chunk
	maxTotalBlockChunks = 1 << 20  // 1M chunks across all partitions
	chunkCacheMaxBytes  = 16 << 20 // 16 MiB decompressed chunk cache
	chunkCacheMaxItems  = 32
)

type blockCodec uint8

const (
	codecZero blockCodec = iota
	codecRaw
	codecADC
	codecZlib
	codecBzip2
	codecLZFSE
	codecLZMA
	codecKenCode
	codecAppleRLE
	codecAppleLZH
	codecShrinkWrap
)

type blockChunk struct {
	startOff int64
	endOff   int64
	compOff  int64
	compLen  int64
	codec    blockCodec

	// src and srcSize, when set, are the data fork this chunk's compressed
	// bytes live in. Segmented NDIF images use one data fork per segment.
	// When nil, the block map's own reader is used.
	src     io.ReaderAt
	srcSize int64
}

type cachedChunk struct {
	idx  int
	data []byte
}

// blockMapReader presents a virtual random-access disk image backed by a sorted
// list of raw, zero-fill, or compressed chunks (used by both UDIF and NDIF).
type blockMapReader struct {
	r      io.ReaderAt
	rSize  int64
	size   int64
	chunks []blockChunk

	mu         sync.Mutex
	cache      []cachedChunk
	cacheBytes int64
}

func newBlockMapReader(r io.ReaderAt, rSize, virtualSize int64, chunks []blockChunk) (*blockMapReader, error) {
	if virtualSize <= 0 || virtualSize > maxVirtualImageSize {
		return nil, fmt.Errorf("virtual disk image size %d is out of range", virtualSize)
	}
	sort.Slice(chunks, func(i, j int) bool {
		if chunks[i].startOff != chunks[j].startOff {
			return chunks[i].startOff < chunks[j].startOff
		}
		return chunks[i].endOff < chunks[j].endOff
	})
	return &blockMapReader{
		r:      r,
		rSize:  rSize,
		size:   virtualSize,
		chunks: chunks,
	}, nil
}

func (b *blockMapReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("blockmap: negative offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if off >= b.size {
		return 0, io.EOF
	}
	toRead := len(p)
	hitEOF := false
	if off+int64(toRead) > b.size {
		toRead = int(b.size - off)
		hitEOF = true
	}

	done := 0
	for done < toRead {
		cur := off + int64(done)
		// First chunk whose endOff > cur.
		idx := sort.Search(len(b.chunks), func(i int) bool {
			return b.chunks[i].endOff > cur
		})
		if idx >= len(b.chunks) || b.chunks[idx].startOff > cur {
			// Gap between chunks: zero-fill.
			gapEnd := b.size
			if idx < len(b.chunks) && b.chunks[idx].startOff < gapEnd {
				gapEnd = b.chunks[idx].startOff
			}
			n := toRead - done
			if int64(n) > gapEnd-cur {
				n = int(gapEnd - cur)
			}
			clear(p[done : done+n])
			done += n
			continue
		}

		ch := b.chunks[idx]
		inOff := cur - ch.startOff
		avail := int(ch.endOff - cur)
		if avail > toRead-done {
			avail = toRead - done
		}

		switch ch.codec {
		case codecZero:
			clear(p[done : done+avail])
		case codecRaw:
			// Read directly from underlying reader without caching.
			if inOff >= ch.compLen {
				clear(p[done : done+avail])
			} else {
				readLen := avail
				if inOff+int64(readLen) > ch.compLen {
					readLen = int(ch.compLen - inOff)
				}
				rsrc := b.r
				if ch.src != nil {
					rsrc = ch.src
				}
				m, err := rsrc.ReadAt(p[done:done+readLen], ch.compOff+inOff)
				if err != nil && !(err == io.EOF && m == readLen) {
					return done + m, err
				}
				if m < readLen {
					return done + m, io.ErrUnexpectedEOF
				}
				if readLen < avail {
					clear(p[done+readLen : done+avail])
				}
			}
		case codecADC, codecZlib, codecBzip2, codecLZFSE, codecLZMA, codecKenCode, codecAppleRLE, codecAppleLZH, codecShrinkWrap:
			data, err := b.getDecompressed(idx)
			if err != nil {
				return done, err
			}
			if inOff >= int64(len(data)) {
				clear(p[done : done+avail])
			} else {
				n := copy(p[done:done+avail], data[inOff:])
				if n < avail {
					clear(p[done+n : done+avail])
				}
			}
		default:
			return done, fmt.Errorf("%w: unsupported block codec %d", ErrCompressedImage, ch.codec)
		}
		done += avail
	}

	if hitEOF {
		return done, io.EOF
	}
	return done, nil
}

func (b *blockMapReader) getDecompressed(idx int) ([]byte, error) {
	b.mu.Lock()
	for i := len(b.cache) - 1; i >= 0; i-- {
		if b.cache[i].idx == idx {
			entry := b.cache[i]
			// Move to MRU end.
			copy(b.cache[i:], b.cache[i+1:])
			b.cache[len(b.cache)-1] = entry
			b.mu.Unlock()
			return entry.data, nil
		}
	}
	b.mu.Unlock()

	ch := b.chunks[idx]
	wantLen := int(ch.endOff - ch.startOff)
	if wantLen < 0 || wantLen > maxChunkDecompBytes {
		return nil, fmt.Errorf("chunk %d decompressed size %d exceeds safety limit", idx, wantLen)
	}
	src, srcSize := b.r, b.rSize
	if ch.src != nil {
		src, srcSize = ch.src, ch.srcSize
	}
	if ch.compLen < 0 || ch.compLen > maxChunkCompBytes || ch.compOff < 0 || ch.compOff+ch.compLen > srcSize {
		return nil, fmt.Errorf("chunk %d compressed range [%d:+%d] is out of bounds", idx, ch.compOff, ch.compLen)
	}

	comp := make([]byte, ch.compLen)
	m, err := src.ReadAt(comp, ch.compOff)
	if err != nil && !(err == io.EOF && m == len(comp)) {
		return nil, fmt.Errorf("chunk %d read failed: %w", idx, err)
	}
	if m != len(comp) {
		return nil, io.ErrUnexpectedEOF
	}

	var out []byte
	switch ch.codec {
	case codecADC:
		out, err = decodeADC(comp, wantLen)
		if err != nil {
			return nil, fmt.Errorf("chunk %d ADC decompress: %w", idx, err)
		}
	case codecZlib:
		zr, zerr := zlib.NewReader(bytes.NewReader(comp))
		if zerr != nil {
			return nil, fmt.Errorf("chunk %d zlib header: %w", idx, zerr)
		}
		out, err = io.ReadAll(io.LimitReader(zr, int64(wantLen)+1))
		closeErr := zr.Close()
		if err != nil {
			return nil, fmt.Errorf("chunk %d zlib decompress: %w", idx, err)
		}
		if len(out) > wantLen {
			return nil, fmt.Errorf("chunk %d zlib output exceeds declared size %d", idx, wantLen)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("chunk %d zlib checksum: %w", idx, closeErr)
		}
	case codecKenCode:
		out, err = decodeKenCode(comp, wantLen)
		if err != nil {
			return nil, fmt.Errorf("chunk %d KenCode decompress: %w", idx, err)
		}
	case codecAppleRLE:
		out, err = decodeAppleRLE(comp, wantLen)
		if err != nil {
			return nil, fmt.Errorf("chunk %d Apple RLE decompress: %w", idx, err)
		}
	case codecAppleLZH:
		out, err = decodeAppleLZH(comp, wantLen)
		if err != nil {
			return nil, fmt.Errorf("chunk %d Apple LZH decompress: %w", idx, err)
		}
	case codecShrinkWrap:
		out, err = decodeShrinkWrap(comp, wantLen)
		if err != nil {
			return nil, fmt.Errorf("chunk %d ShrinkWrap decompress: %w", idx, err)
		}
	case codecLZFSE:
		out, err = decodeLZFSE(comp, wantLen)
		if err != nil {
			return nil, fmt.Errorf("chunk %d LZFSE decompress: %w", idx, err)
		}
		if len(out) > wantLen {
			return nil, fmt.Errorf("chunk %d LZFSE output exceeds declared size %d", idx, wantLen)
		}
	case codecLZMA:
		out, err = decodeXZ(comp, wantLen)
		if err != nil {
			return nil, fmt.Errorf("chunk %d LZMA/xz decompress: %w", idx, err)
		}
		if len(out) > wantLen {
			return nil, fmt.Errorf("chunk %d LZMA output exceeds declared size %d", idx, wantLen)
		}
	case codecBzip2:
		br := bzip2.NewReader(bytes.NewReader(comp))
		out, err = io.ReadAll(io.LimitReader(br, int64(wantLen)+1))
		if err != nil {
			return nil, fmt.Errorf("chunk %d bzip2 decompress: %w", idx, err)
		}
		if len(out) > wantLen {
			return nil, fmt.Errorf("chunk %d bzip2 output exceeds declared size %d", idx, wantLen)
		}
	default:
		return nil, fmt.Errorf("%w: unsupported codec %d", ErrCompressedImage, ch.codec)
	}

	if len(out) < wantLen {
		padded := make([]byte, wantLen)
		copy(padded, out)
		out = padded
	}

	b.mu.Lock()
	// Evict LRU entries if needed before caching.
	if int64(len(out)) <= chunkCacheMaxBytes {
		for len(b.cache) >= chunkCacheMaxItems || b.cacheBytes+int64(len(out)) > chunkCacheMaxBytes {
			if len(b.cache) == 0 {
				break
			}
			b.cacheBytes -= int64(len(b.cache[0].data))
			b.cache = b.cache[1:]
		}
		b.cache = append(b.cache, cachedChunk{idx: idx, data: out})
		b.cacheBytes += int64(len(out))
	}
	b.mu.Unlock()

	return out, nil
}

// decodeADC decodes an Apple Data Compression (ADC) stream used in UDIF
// (0x80000004) and Disk Copy 6 NDIF (0x83) disk images.
func decodeADC(src []byte, maxOut int) ([]byte, error) {
	if maxOut < 0 || maxOut > maxChunkDecompBytes {
		return nil, fmt.Errorf("adc: invalid max output size %d", maxOut)
	}
	initCap := len(src) * 2
	if initCap > maxOut {
		initCap = maxOut
	}
	if initCap > 1<<20 {
		initCap = 1 << 20
	}
	out := make([]byte, 0, initCap)

	for pos := 0; pos < len(src); {
		b := src[pos]
		pos++

		if b&0x80 != 0 {
			// Literal run: 1..128 bytes.
			n := int(b&0x7F) + 1
			if pos+n > len(src) {
				return nil, fmt.Errorf("adc: truncated literal run (need %d bytes, have %d)", n, len(src)-pos)
			}
			if len(out)+n > maxOut {
				return nil, fmt.Errorf("adc: output exceeds limit (%d bytes)", maxOut)
			}
			out = append(out, src[pos:pos+n]...)
			pos += n
			continue
		}

		var n, dist int
		if b&0x40 == 0 {
			// 2-byte short match: length 3..18, distance 1..1024.
			if pos >= len(src) {
				return nil, errors.New("adc: truncated 2-byte match")
			}
			n = int((b&0x3C)>>2) + 3
			dist = (int(b&0x03)<<8 | int(src[pos])) + 1
			pos++
		} else {
			// 3-byte long match: length 4..67, distance 1..65536.
			if pos+2 > len(src) {
				return nil, errors.New("adc: truncated 3-byte match")
			}
			n = int(b&0x3F) + 4
			dist = (int(src[pos])<<8 | int(src[pos+1])) + 1
			pos += 2
		}

		if dist > len(out) {
			return nil, fmt.Errorf("adc: back-reference distance %d exceeds output length %d", dist, len(out))
		}
		if len(out)+n > maxOut {
			return nil, fmt.Errorf("adc: output exceeds limit (%d bytes)", maxOut)
		}
		// Copy byte-by-byte to support overlapping RLE matches (dist < n).
		for i := 0; i < n; i++ {
			out = append(out, out[len(out)-dist])
		}
	}
	return out, nil
}

// isUDIF checks whether r ends with a 512-byte UDIF "koly" v4 trailer.
func isUDIF(r io.ReaderAt, size int64) bool {
	if size < udifTrailerSize {
		return false
	}
	var hdr [12]byte
	m, err := r.ReadAt(hdr[:], size-udifTrailerSize)
	if (err != nil && !(err == io.EOF && m == len(hdr))) || m != len(hdr) {
		return false
	}
	return string(hdr[0:4]) == udifMagic && be32(hdr[4:8]) == udifVersion
}

// openUDIF parses a UDIF (.dmg) koly trailer, XML plist or binary resource-fork
// blkx table, and mish chunk descriptors into a random-access blockMapReader.
func openUDIF(r io.ReaderAt, size int64) (*blockMapReader, error) {
	return openUDIFWithRsrc(r, size, nil)
}

// openUDIFWithRsrc is like openUDIF, also accepting an external Macintosh
// resource fork (e.g. from a companion AppleDouble sidecar or MacBinary wrapper)
// for binary-resource UDIF images whose koly trailer has xmlLength == 0.
func openUDIFWithRsrc(r io.ReaderAt, size int64, extRsrc []byte) (*blockMapReader, error) {
	if size < udifTrailerSize {
		return nil, fmt.Errorf("%w: UDIF image too small (%d bytes)", ErrCompressedImage, size)
	}
	tail := make([]byte, udifTrailerSize)
	m, err := r.ReadAt(tail, size-udifTrailerSize)
	if (err != nil && !(err == io.EOF && m == udifTrailerSize)) || m != udifTrailerSize {
		return nil, fmt.Errorf("udif: failed to read koly trailer: %w", err)
	}
	if string(tail[0:4]) != udifMagic || be32(tail[4:8]) != udifVersion {
		return nil, fmt.Errorf("%w: invalid UDIF koly trailer", ErrCompressedImage)
	}
	hdrSize := be32(tail[8:12])
	if hdrSize != 0 && hdrSize != udifTrailerSize {
		return nil, fmt.Errorf("%w: unexpected UDIF header size %d", ErrCompressedImage, hdrSize)
	}

	dataForkOff := be64(tail[24:32])
	rsrcForkOff := be64(tail[40:48])
	rsrcForkLen := be64(tail[48:56])
	xmlOff := be64(tail[216:224])
	xmlLen := be64(tail[224:232])
	sectorCount := be64(tail[492:500])

	var mishBlocks [][]byte
	switch {
	case xmlLen > 0:
		if xmlLen > maxUDIFXMLSize {
			return nil, fmt.Errorf("udif: XML plist length %d exceeds limit %d", xmlLen, maxUDIFXMLSize)
		}
		if xmlOff > uint64(size-udifTrailerSize) || xmlLen > uint64(size-udifTrailerSize)-xmlOff {
			return nil, fmt.Errorf("udif: XML plist [%d:+%d] is outside image (%d bytes)", xmlOff, xmlLen, size)
		}
		xmlBuf := make([]byte, xmlLen)
		m, err = r.ReadAt(xmlBuf, int64(xmlOff))
		if (err != nil && !(err == io.EOF && m == len(xmlBuf))) || m != len(xmlBuf) {
			return nil, fmt.Errorf("udif: failed to read XML plist: %w", err)
		}
		mishBlocks, err = parseUDIFBlkx(xmlBuf)
		if err != nil {
			return nil, err
		}
		if len(mishBlocks) == 0 {
			return nil, fmt.Errorf("%w: UDIF XML plist contains no blkx mish tables", ErrCompressedImage)
		}

	case rsrcForkLen > 0:
		if rsrcForkLen > maxUDIFXMLSize {
			return nil, fmt.Errorf("udif: resource fork length %d exceeds limit %d", rsrcForkLen, maxUDIFXMLSize)
		}
		if rsrcForkOff > uint64(size-udifTrailerSize) || rsrcForkLen > uint64(size-udifTrailerSize)-rsrcForkOff {
			return nil, fmt.Errorf("udif: resource fork [%d:+%d] is outside image (%d bytes)", rsrcForkOff, rsrcForkLen, size)
		}
		rsrcBuf := make([]byte, rsrcForkLen)
		m, err = r.ReadAt(rsrcBuf, int64(rsrcForkOff))
		if (err != nil && !(err == io.EOF && m == len(rsrcBuf))) || m != len(rsrcBuf) {
			return nil, fmt.Errorf("udif: failed to read embedded resource fork: %w", err)
		}
		mishBlocks, err = extractAllRsrcByType(rsrcBuf, "blkx")
		if err != nil {
			return nil, fmt.Errorf("udif: parse embedded resource fork: %w", err)
		}
		if len(mishBlocks) == 0 {
			return nil, fmt.Errorf("%w: UDIF embedded resource fork contains no blkx mish tables", ErrCompressedImage)
		}

	case len(extRsrc) > 0:
		mishBlocks, err = extractAllRsrcByType(extRsrc, "blkx")
		if err != nil {
			return nil, fmt.Errorf("udif: parse resource fork: %w", err)
		}
		if len(mishBlocks) == 0 {
			return nil, fmt.Errorf("%w: UDIF resource fork contains no blkx mish tables", ErrCompressedImage)
		}

	default:
		return nil, fmt.Errorf("%w: UDIF image has no XML or resource-fork blkx table", ErrCompressedImage)
	}

	var chunks []blockChunk
	maxSector := sectorCount
	for bi, mb := range mishBlocks {
		parsed, endSec, err := parseMishBlock(mb, dataForkOff, size)
		if err != nil {
			return nil, fmt.Errorf("udif: blkx[%d]: %w", bi, err)
		}
		if len(chunks)+len(parsed) > maxTotalBlockChunks {
			return nil, fmt.Errorf("udif: total chunk count exceeds limit %d", maxTotalBlockChunks)
		}
		chunks = append(chunks, parsed...)
		if endSec > maxSector {
			maxSector = endSec
		}
	}

	if maxSector == 0 || maxSector > uint64(maxVirtualImageSize/sectorSize) {
		return nil, fmt.Errorf("udif: virtual sector count %d is out of range", maxSector)
	}
	return newBlockMapReader(r, size, int64(maxSector)*sectorSize, chunks)
}

// parseUDIFBlkx extracts the base64-decoded mish payloads from <key>blkx</key>
// in a UDIF XML property list.
func parseUDIFBlkx(xmlData []byte) ([][]byte, error) {
	dec := xml.NewDecoder(bytes.NewReader(xmlData))
	type frame struct {
		kind    string // "dict" or "array"
		lastKey string
		isBlkx  bool
	}
	var stack []frame
	var blocks [][]byte

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("udif: parse XML plist: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			if ee, ok := tok.(xml.EndElement); ok {
				if (ee.Name.Local == "dict" || ee.Name.Local == "array") && len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			}
			continue
		}

		switch se.Name.Local {
		case "dict":
			inBlkx := len(stack) > 0 && stack[len(stack)-1].isBlkx
			stack = append(stack, frame{kind: "dict", isBlkx: inBlkx})
		case "array":
			isBlkx := len(stack) > 0 && stack[len(stack)-1].kind == "dict" && stack[len(stack)-1].lastKey == "blkx"
			stack = append(stack, frame{kind: "array", isBlkx: isBlkx})
		case "key":
			var key string
			if err := dec.DecodeElement(&key, &se); err != nil {
				return nil, fmt.Errorf("udif: decode plist key: %w", err)
			}
			if len(stack) > 0 && stack[len(stack)-1].kind == "dict" {
				stack[len(stack)-1].lastKey = key
			}
		case "data":
			var raw string
			if err := dec.DecodeElement(&raw, &se); err != nil {
				return nil, fmt.Errorf("udif: decode plist data: %w", err)
			}
			if len(stack) > 0 && stack[len(stack)-1].kind == "dict" && stack[len(stack)-1].isBlkx && stack[len(stack)-1].lastKey == "Data" {
				cleaned := strings.Map(func(r rune) rune {
					if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
						return -1
					}
					return r
				}, raw)
				decoded, err := base64.StdEncoding.DecodeString(cleaned)
				if err != nil {
					return nil, fmt.Errorf("udif: decode base64 blkx data: %w", err)
				}
				blocks = append(blocks, decoded)
			}
		}
	}
	return blocks, nil
}

func parseMishBlock(b []byte, dataForkOff uint64, fileSize int64) ([]blockChunk, uint64, error) {
	if len(b) < mishHeaderSize {
		return nil, 0, fmt.Errorf("mish block too short (%d bytes)", len(b))
	}
	if string(b[0:4]) != mishMagic {
		return nil, 0, fmt.Errorf("invalid mish signature %q", string(b[0:4]))
	}
	baseSector := be64(b[8:16])
	mishSectors := be64(b[16:24])
	mishDataOff := be64(b[24:32])
	numChunks := int(be32(b[200:204]))

	if numChunks < 0 || mishHeaderSize+numChunks*mishChunkSize > len(b) {
		return nil, 0, fmt.Errorf("mish chunk count %d exceeds block length %d", numChunks, len(b))
	}

	out := make([]blockChunk, 0, numChunks)
	maxSector := baseSector + mishSectors
	for i := 0; i < numChunks; i++ {
		off := mishHeaderSize + i*mishChunkSize
		entryType := be32(b[off : off+4])
		secNum := be64(b[off+8 : off+16])
		secCount := be64(b[off+16 : off+24])
		compOff := be64(b[off+24 : off+32])
		compLen := be64(b[off+32 : off+40])

		if entryType == udifChunkEnd {
			break
		}
		if entryType == udifChunkComment || secCount == 0 {
			continue
		}

		var codec blockCodec
		switch entryType {
		case udifChunkZero, udifChunkIgnore:
			codec = codecZero
		case udifChunkRaw:
			codec = codecRaw
		case udifChunkADC:
			codec = codecADC
		case udifChunkZlib:
			codec = codecZlib
		case udifChunkBzip2:
			codec = codecBzip2
		case udifChunkLZFSE:
			codec = codecLZFSE
		case udifChunkLZMA:
			codec = codecLZMA
		default:
			return nil, 0, fmt.Errorf("%w: unsupported UDIF chunk type 0x%08x", ErrCompressedImage, entryType)
		}

		absStartSec := baseSector + secNum
		absEndSec := absStartSec + secCount
		if absEndSec < absStartSec || absEndSec > uint64(maxVirtualImageSize/sectorSize) {
			return nil, 0, fmt.Errorf("chunk %d sector range [%d:+%d] overflows limit", i, absStartSec, secCount)
		}
		uncompBytes := secCount * sectorSize
		if codec != codecZero && codec != codecRaw && uncompBytes > maxChunkDecompBytes {
			return nil, 0, fmt.Errorf("chunk %d decompressed size %d exceeds limit %d", i, uncompBytes, maxChunkDecompBytes)
		}

		var absCompOff int64
		if codec != codecZero {
			uOff := dataForkOff + mishDataOff + compOff
			if uOff < dataForkOff || compLen > uint64(fileSize) || uOff > uint64(fileSize)-compLen {
				return nil, 0, fmt.Errorf("chunk %d compressed range [%d:+%d] is outside image (%d bytes)", i, uOff, compLen, fileSize)
			}
			absCompOff = int64(uOff)
		}

		out = append(out, blockChunk{
			startOff: int64(absStartSec) * sectorSize,
			endOff:   int64(absEndSec) * sectorSize,
			compOff:  absCompOff,
			compLen:  int64(compLen),
			codec:    codec,
		})
		if absEndSec > maxSector {
			maxSector = absEndSec
		}
	}
	return out, maxSector, nil
}
