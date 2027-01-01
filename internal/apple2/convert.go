package apple2

import (
	"fmt"
	"os"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// Target format constants for Convert.
const (
	TargetPO  = "po"
	TargetDO  = "do"
	Target2MG = "2mg"
)

// Reorder140K converts a 140K (143,360-byte) disk image between DOS 3.3
// sector order and ProDOS block order losslessly.
func Reorder140K(raw []byte, fromOrder, toOrder string) ([]byte, error) {
	if len(raw) != Size140K {
		return nil, fmt.Errorf("sector-order conversion requires a 140K image (%d bytes), got %d bytes", Size140K, len(raw))
	}
	if fromOrder == toOrder {
		out := make([]byte, len(raw))
		copy(out, raw)
		return out, nil
	}
	out := make([]byte, Size140K)
	if fromOrder == OrderDOS && toOrder == OrderProDOS {
		for blk := 0; blk < Size140K/BlockSize; blk++ {
			b, err := readBlockFrom(raw, OrderDOS, blk)
			if err != nil {
				return nil, err
			}
			copy(out[blk*BlockSize:(blk+1)*BlockSize], b)
		}
		return out, nil
	}
	if fromOrder == OrderProDOS && toOrder == OrderDOS {
		for trk := 0; trk < Tracks140K; trk++ {
			for sec := 0; sec < SectorsPerTrack; sec++ {
				s, err := readSectorFrom(raw, OrderProDOS, trk, sec)
				if err != nil {
					return nil, err
				}
				off := (trk*SectorsPerTrack + sec) * SectorSize
				copy(out[off:off+SectorSize], s)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported sector order conversion %q -> %q", fromOrder, toOrder)
}

// ConvertBytes converts an Apple II disk image to targetFormat ("po", "do",
// "dsk", or "2mg"/"2img") without losing data.
func ConvertBytes(d *Disk, targetFormat string) (out []byte, outOrder string, err error) {
	tf := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(targetFormat), "."))
	switch tf {
	case "po":
		if d.SectorOrder == OrderDOS {
			if len(d.raw) != Size140K {
				return nil, "", fmt.Errorf("cannot reorder non-140K DOS-order image (%d bytes) to .po", len(d.raw))
			}
			b, err := Reorder140K(d.raw, OrderDOS, OrderProDOS)
			return b, OrderProDOS, err
		}
		cp := make([]byte, len(d.raw))
		copy(cp, d.raw)
		return cp, OrderProDOS, nil

	case "do", "dsk":
		if len(d.raw) != Size140K {
			return nil, "", fmt.Errorf("DOS-order .%s only supports 140K floppies (%d bytes); this image is %d bytes", tf, Size140K, len(d.raw))
		}
		if d.SectorOrder == OrderProDOS {
			b, err := Reorder140K(d.raw, OrderProDOS, OrderDOS)
			return b, OrderDOS, err
		}
		cp := make([]byte, len(d.raw))
		copy(cp, d.raw)
		return cp, OrderDOS, nil

	case "2mg", "2img":
		// Preserve native order: ProDOS/HFS images use ProDOS order, DOS 3.3 uses DOS order.
		var imgFmt uint32 = ImgFmtProDOSOrder
		order := OrderProDOS
		raw := d.raw
		if d.Filesystem == FSDOS33 {
			imgFmt = ImgFmtDOSOrder
			order = OrderDOS
			if d.SectorOrder == OrderProDOS && len(d.raw) == Size140K {
				var rerr error
				raw, rerr = Reorder140K(d.raw, OrderProDOS, OrderDOS)
				if rerr != nil {
					return nil, "", rerr
				}
			}
		} else if d.SectorOrder == OrderDOS && len(d.raw) == Size140K {
			var rerr error
			raw, rerr = Reorder140K(d.raw, OrderDOS, OrderProDOS)
			if rerr != nil {
				return nil, "", rerr
			}
		}
		dosVol := -1
		if d.Filesystem == FSDOS33 && d.DOSVolume > 0 {
			dosVol = d.DOSVolume
		}
		return Encode2IMG(raw, imgFmt, d.Comment, dosVol), order, nil

	default:
		return nil, "", fmt.Errorf("unknown target format %q (want po, do, dsk, or 2mg)", targetFormat)
	}
}

// ConvertFile reads srcPath, converts it to targetFormat, and writes dstPath.
func ConvertFile(srcPath, dstPath, targetFormat string, overwrite bool) (*Disk, string, error) {
	d, err := Open(srcPath)
	if err != nil {
		return nil, "", err
	}
	out, order, err := ConvertBytes(d, targetFormat)
	if err != nil {
		return nil, "", err
	}
	if err := fork.WriteOutput(dstPath, out, 0o644, overwrite); err != nil {
		return nil, "", err
	}
	return d, order, nil
}

// DetectDiskExtension reports whether path has an Apple II disk image extension.
func DetectDiskExtension(path string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepathExt(path), "."))
	switch ext {
	case "po", "do", "dsk", "2mg", "2img":
		return true
	}
	return false
}

func filepathExt(p string) string {
	for i := len(p) - 1; i >= 0 && !os.IsPathSeparator(p[i]); i-- {
		if p[i] == '.' {
			return p[i:]
		}
	}
	return ""
}
