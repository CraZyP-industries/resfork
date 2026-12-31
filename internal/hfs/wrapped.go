package hfs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/codec"
)

// maxWrappedImageSize caps how much of a MacBinary, BinHex, or AppleSingle
// wrapper is read into memory. Disk images inside these wrappers are small
// (floppies, NDIF downloads), so this is generous.
const maxWrappedImageSize = 1 << 30

// wrappedImage is a disk image carried inside a Classic Mac file container.
type wrappedImage struct {
	data   []byte
	rsrc   []byte
	format string
	name   string
	typ    string
	creat  string
}

// readWrappedImage checks whether the file at path is a MacBinary, BinHex, or
// AppleSingle container and, if so, decodes its forks. ok is false when the
// file is not one of those containers.
func readWrappedImage(path string) (w *wrappedImage, ok bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	head := make([]byte, 8192)
	n, rerr := io.ReadFull(f, head)
	if rerr != nil && rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
		return nil, false, rerr
	}
	head = head[:n]
	var decode func([]byte) (*codec.File, error)
	switch {
	case codec.IsAppleSingle(head):
		decode = codec.DecodeAppleSingle
	case codec.IsBinHex(head):
		decode = codec.DecodeBinHex
	case codec.IsMacBinary(head) && !strings.HasPrefix(filepath.Base(path), "._"):
		decode = codec.DecodeMacBinary
	default:
		return nil, false, nil
	}
	st, err := f.Stat()
	if err != nil {
		return nil, true, err
	}
	if st.Size() > maxWrappedImageSize {
		return nil, true, fmt.Errorf("wrapped disk image is too large (%d bytes)", st.Size())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, true, err
	}
	cf, err := decode(b)
	if err != nil {
		return nil, true, err
	}
	return &wrappedImage{
		data:   cf.DataFork,
		rsrc:   cf.ResourceFork,
		format: cf.Format,
		name:   cf.Name,
		typ:    cf.Type,
		creat:  cf.Creator,
	}, true, nil
}

func hasBCEM(rsrc []byte) bool {
	if len(rsrc) == 0 {
		return false
	}
	_, has, err := extractRsrcByType(rsrc, "bcem")
	return err == nil && has
}

// openWrapped opens the disk image stored inside a decoded wrapper.
func (w *wrappedImage) open(path string) (*Volume, error) {
	if hasBCEM(w.rsrc) {
		v, err := OpenNDIFReader(bytes.NewReader(w.data), int64(len(w.data)), w.rsrc)
		if err != nil && isSegmentedNDIFErr(err) {
			v, err = openSegmentedNDIF(path)
		}
		if err != nil {
			return nil, fmt.Errorf("%s (%s): %w", path, w.format, err)
		}
		return v, nil
	}
	if hasBCMSeg(w.rsrc) {
		v, err := openSegmentedNDIF(path)
		if err != nil {
			return nil, fmt.Errorf("%s (%s): %w", path, w.format, err)
		}
		return v, nil
	}
	var (
		v   *Volume
		err error
	)
	if len(w.rsrc) > 0 && isUDIF(bytes.NewReader(w.data), int64(len(w.data))) {
		var bmr *blockMapReader
		bmr, err = openUDIFWithRsrc(bytes.NewReader(w.data), int64(len(w.data)), w.rsrc)
		if err == nil {
			v, err = openVolumeReader(bmr, bmr.size, ContainerUDIF)
		}
	} else {
		v, err = OpenReader(bytes.NewReader(w.data), int64(len(w.data)))
	}
	if err != nil {
		if !errors.Is(err, ErrCompressedImage) && looksLikeBareNDIF(w.name, w.typ, w.creat) {
			return nil, fmt.Errorf("%s (%s): %w (Disk Copy 6 NDIF image is missing its resource fork 'bcem' block map)", path, w.format, ErrCompressedImage)
		}
		return nil, fmt.Errorf("%s (%s): %w", path, w.format, err)
	}
	return v, nil
}
