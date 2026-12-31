package hfs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// Segmented Disk Copy 6 / ShrinkWrap NDIF images are split into several files
// in the same folder. Disk Copy finds the other parts by scanning that folder,
// not by file name: every part carries a 'bcm#' resource (ID 128) of 24 bytes:
//
//	0  u16  segment number, starting at 1
//	2  u16  number of segments (at most 128)
//	4  16 bytes  image ID, the same in every part of one image
//	20 u32  segment checksum
//
// The first part keeps the original image's file type (read-only 'rohd',
// read/write 'dimg', or a self-mounting 'APPL') and carries the 'bcem' block
// map for the entire image; later parts have type 'dseg' and carry only 'bcm#'.
// The data forks of segments 1..N form one contiguous byte stream, and chunk
// data offsets in segment 1's 'bcem' index into that concatenated stream (so
// individual chunks may span a segment boundary).

const (
	bcmSegHeaderSize = 24
	maxNDIFSegments  = 128
)

type ndifSegmentInfo struct {
	number uint16
	count  uint16
	id     [16]byte
}

type ndifPart struct {
	path string
	name string
	data io.ReaderAt
	size int64
	rsrc []byte
	info ndifSegmentInfo
	file *os.File
}

type multiCloser []io.Closer

func (m multiCloser) Close() error {
	var first error
	for _, c := range m {
		if c == nil {
			continue
		}
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

type concatSegment struct {
	r     io.ReaderAt
	start int64
	end   int64
}

type concatReaderAt struct {
	segs  []concatSegment
	total int64
}

func newConcatReaderAt(parts []*ndifPart) *concatReaderAt {
	segs := make([]concatSegment, 0, len(parts))
	var pos int64
	for _, p := range parts {
		segs = append(segs, concatSegment{r: p.data, start: pos, end: pos + p.size})
		pos += p.size
	}
	return &concatReaderAt{segs: segs, total: pos}
}

func (c *concatReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("ndif: negative read offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if off >= c.total {
		return 0, io.EOF
	}
	i := sort.Search(len(c.segs), func(k int) bool { return c.segs[k].end > off })
	written := 0
	cur := off
	for written < len(p) && i < len(c.segs) {
		s := c.segs[i]
		if cur >= s.end {
			i++
			continue
		}
		avail := s.end - cur
		want := int64(len(p) - written)
		if want > avail {
			want = avail
		}
		n, err := s.r.ReadAt(p[written:written+int(want)], cur-s.start)
		written += n
		cur += int64(n)
		if err != nil && err != io.EOF {
			return written, err
		}
		if int64(n) < want {
			return written, io.EOF
		}
		i++
	}
	if written < len(p) {
		return written, io.EOF
	}
	return written, nil
}

func parseBCMSeg(rsrc []byte) (ndifSegmentInfo, bool, error) {
	var info ndifSegmentInfo
	b, found, err := extractRsrcByType(rsrc, "bcm#")
	if err != nil || !found {
		return info, false, err
	}
	if len(b) < bcmSegHeaderSize {
		return info, true, fmt.Errorf("ndif: segment info resource 'bcm#' is too short (%d bytes)", len(b))
	}
	info.number = be16(b[0:2])
	info.count = be16(b[2:4])
	copy(info.id[:], b[4:20])
	return info, true, nil
}

func hasBCMSeg(rsrc []byte) bool {
	if len(rsrc) == 0 {
		return false
	}
	_, found, err := parseBCMSeg(rsrc)
	return err == nil && found
}

// loadNDIFPart reads one file's data fork and resource fork, decoding a
// MacBinary, BinHex, or AppleSingle wrapper when the file is one.
func loadNDIFPart(path string) (*ndifPart, error) {
	if w, ok, werr := readWrappedImage(path); ok {
		if werr != nil {
			return nil, werr
		}
		return &ndifPart{
			path: path,
			name: w.name,
			data: bytes.NewReader(w.data),
			size: int64(len(w.data)),
			rsrc: w.rsrc,
		}, nil
	}
	obj, err := fork.Load(path)
	if err != nil || obj == nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &ndifPart{
		path: path,
		name: filepath.Base(path),
		data: f,
		size: st.Size(),
		rsrc: obj.Meta.ResourceFork,
		file: f,
	}, nil
}

func (p *ndifPart) close() {
	if p.file != nil {
		p.file.Close()
		p.file = nil
	}
}

// openSegmentedNDIF joins the parts of a segmented NDIF image. path is any
// one of the parts; the others are looked up among the files in the same
// folder by the image ID in their 'bcm#' resource.
func openSegmentedNDIF(path string) (*Volume, error) {
	bmr, closers, err := joinSegmentedNDIF(path)
	if err != nil {
		return nil, err
	}
	v, err := openVolumeReader(bmr, bmr.size, ContainerNDIF)
	if err != nil {
		multiCloser(closers).Close()
		return nil, err
	}
	v.closer = multiCloser(closers)
	return v, nil
}

func joinSegmentedNDIF(path string) (*blockMapReader, []io.Closer, error) {
	first, err := loadNDIFPart(path)
	if err != nil {
		return nil, nil, err
	}
	info, found, err := parseBCMSeg(first.rsrc)
	if err != nil {
		first.close()
		return nil, nil, err
	}
	if !found {
		first.close()
		return nil, nil, fmt.Errorf("%w: segmented Disk Copy 6 NDIF image has no segment info resource ('bcm#' 128), so its other parts cannot be identified", ErrCompressedImage)
	}
	if info.count == 0 || info.count > maxNDIFSegments || info.number == 0 || info.number > info.count {
		first.close()
		return nil, nil, fmt.Errorf("%w: segmented Disk Copy 6 NDIF image has invalid segment %d of %d", ErrCompressedImage, info.number, info.count)
	}
	first.info = info

	parts := map[uint16]*ndifPart{info.number: first}
	var closers []io.Closer
	if first.file != nil {
		closers = append(closers, first.file)
	}
	fail := func(err error) (*blockMapReader, []io.Closer, error) {
		multiCloser(closers).Close()
		return nil, nil, err
	}

	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fail(err)
	}
	base := filepath.Base(path)
	for _, e := range entries {
		if len(parts) == int(info.count) {
			break
		}
		name := e.Name()
		if e.IsDir() || name == base || strings.HasPrefix(name, "._") || name == ".AppleDouble" {
			continue
		}
		cand := filepath.Join(dir, name)
		st, serr := os.Stat(cand)
		if serr != nil || !st.Mode().IsRegular() || st.Size() > maxWrappedImageSize {
			continue
		}
		p, lerr := loadNDIFPart(cand)
		if lerr != nil || p == nil {
			continue
		}
		pi, ok, perr := parseBCMSeg(p.rsrc)
		if perr != nil || !ok || pi.id != info.id {
			p.close()
			continue
		}
		if pi.count != info.count || pi.number == 0 || pi.number > info.count {
			p.close()
			continue
		}
		if _, dup := parts[pi.number]; dup {
			p.close()
			continue
		}
		p.info = pi
		parts[pi.number] = p
		if p.file != nil {
			closers = append(closers, p.file)
		}
	}

	var missing []string
	for n := uint16(1); n <= info.count; n++ {
		if _, ok := parts[n]; !ok {
			missing = append(missing, fmt.Sprint(n))
		}
	}
	if len(missing) > 0 {
		return fail(fmt.Errorf("%w: segmented Disk Copy 6 NDIF image is missing part(s) %s of %d; keep every part in the same folder, with its resource fork intact", ErrCompressedImage, strings.Join(missing, ", "), info.count))
	}

	ordered := make([]*ndifPart, 0, len(parts))
	for n := uint16(1); n <= info.count; n++ {
		ordered = append(ordered, parts[n])
	}

	bcem1, has1, berr := extractRsrcByType(ordered[0].rsrc, "bcem")
	if berr != nil || !has1 {
		return fail(fmt.Errorf("%w: segment 1 (%s) has no 'bcem' block map", ErrCompressedImage, ordered[0].name))
	}

	// Standard Disk Copy 6 segmented NDIF layout: only segment 1 has a 'bcem'
	// block map, whose chunk data offsets address the concatenated data forks
	// of all segments in order (chunks may span segment boundaries).
	allHaveBCEM := len(ordered) > 1
	for _, p := range ordered[1:] {
		if !hasBCEM(p.rsrc) {
			allHaveBCEM = false
			break
		}
	}

	if !allHaveBCEM {
		concat := newConcatReaderAt(ordered)
		bmr, perr := parseBCEMSegment(concat, concat.total, bcem1, true)
		if perr != nil {
			return fail(fmt.Errorf("segment 1 (%s): %w", ordered[0].name, perr))
		}
		return bmr, closers, nil
	}

	// Fallback for images where every segment carries its own independent 'bcem'.
	var (
		chunks    []blockChunk
		sectorOff uint64
	)
	for i, p := range ordered {
		bcem, _, _ := extractRsrcByType(p.rsrc, "bcem")
		bmr, perr := parseBCEMSegment(p.data, p.size, bcem, true)
		if perr != nil {
			return fail(fmt.Errorf("segment %d (%s): %w", i+1, p.name, perr))
		}
		for _, ch := range bmr.chunks {
			ch.startOff += int64(sectorOff) * sectorSize
			ch.endOff += int64(sectorOff) * sectorSize
			ch.src = p.data
			ch.srcSize = p.size
			chunks = append(chunks, ch)
		}
		sectorOff += uint64(bmr.size) / sectorSize
	}
	if sectorOff == 0 || sectorOff > uint64(maxVirtualImageSize/sectorSize) {
		return fail(fmt.Errorf("ndif: joined sector count %d is out of range", sectorOff))
	}
	bmr, err := newBlockMapReader(bytes.NewReader(nil), 0, int64(sectorOff)*sectorSize, chunks)
	if err != nil {
		return fail(err)
	}
	return bmr, closers, nil
}

func isSegmentedNDIFErr(err error) bool {
	return errors.Is(err, errSegmentedNDIF)
}
