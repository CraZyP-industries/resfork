package hfs

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

// diskImageExts are file extensions commonly used for Mac disk images,
// including self-mounting NDIF images (.smi) and plain images (.image).
var diskImageExts = map[string]bool{
	".dsk": true, ".img": true, ".dc42": true, ".hda": true, ".toast": true,
	".dmg": true, ".iso": true, ".smi": true, ".ndif": true, ".image": true,
	".imgpart": true,
}

// IsDiskImage reports whether the file at path looks like a disk image that
// Open can read: by extension, by Finder type/creator, by content (UDIF koly
// trailer, Disk Copy 4.2 header, HFS/HFS+ volume header, NDIF 'bcem' resource
// fork), or by being a MacBinary, BinHex, or AppleSingle wrapper around one of
// those. It only reads small parts of the file, so it is cheap enough for
// directory listings. It is a hint: a false result does not prove the file is
// not an image, and Open remains the authority.
func IsDiskImage(path string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	if diskImageExts[strings.ToLower(filepath.Ext(path))] {
		return true
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	size := st.Size()

	head := make([]byte, 8192)
	n, rerr := io.ReadFull(f, head)
	if rerr != nil && rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
		return false
	}
	head = head[:n]

	if codec.IsAppleSingle(head) || codec.IsBinHex(head) ||
		(codec.IsMacBinary(head) && !strings.HasPrefix(filepath.Base(path), "._")) {
		w, ok, werr := readWrappedImage(path)
		if !ok || werr != nil {
			return false
		}
		return wrappedLooksLikeDiskImage(w)
	}

	if contentLooksLikeDiskImage(f, size, head) {
		return true
	}
	if obj, lerr := fork.Load(path); lerr == nil && obj != nil {
		if obj.Meta.HasFinder && finderTypeIsDiskImage(obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator()) {
			return true
		}
		if hasBCEM(obj.Meta.ResourceFork) || hasBCMSeg(obj.Meta.ResourceFork) {
			return true
		}
	}
	return false
}

func finderTypeIsDiskImage(typ, creator string) bool {
	switch typ {
	case "rohd", "dimg", "hdro", "rdxw", "dseg":
		return true
	}
	if creator == "DART" && typ != "" && typ != "DMd0" {
		return true
	}
	switch typ {
	case "DMdf", "DMd1", "DMd2", "DMd3", "DMd4", "DMd5", "DMd6", "DMd7":
		return true
	}
	return creator == "ddsk" && typ != ""
}

func contentLooksLikeDiskImage(r io.ReaderAt, size int64, head []byte) bool {
	if isUDIF(r, size) || isDART(r, size) {
		return true
	}
	if len(head) >= 84 && head[0] <= 63 && be16(head[82:84]) == 0x0100 {
		dataSize := int64(be32(head[64:68]))
		if dataSize > 0 && 84+dataSize <= size {
			return true
		}
	}
	// Driver Descriptor Map of an Apple-partitioned disk.
	if len(head) >= 2 && be16(head[0:2]) == sigDD {
		return true
	}
	// HFS/HFS+ volume header at offset 1024.
	if size >= 1536 {
		var sig [2]byte
		if m, err := r.ReadAt(sig[:], 1024); err == nil && m == 2 {
			switch be16(sig[:]) {
			case sigHFS, sigHFSP, sigHFSX:
				return true
			}
		}
	}
	return false
}

func wrappedLooksLikeDiskImage(w *wrappedImage) bool {
	if hasBCEM(w.rsrc) || hasBCMSeg(w.rsrc) || finderTypeIsDiskImage(w.typ, w.creat) ||
		diskImageExts[strings.ToLower(filepath.Ext(w.name))] {
		return true
	}
	n := len(w.data)
	if n > 8192 {
		n = 8192
	}
	return contentLooksLikeDiskImage(bytes.NewReader(w.data), int64(len(w.data)), w.data[:n])
}
