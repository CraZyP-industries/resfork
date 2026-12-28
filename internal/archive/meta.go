package archive

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// storeMeta writes Finder info, resource fork, and dates for dst and
// returns the backend description used.
func storeMeta(dst string, opts Options, m fork.Meta) (string, error) {
	want := opts.Backend
	if want == "appledouble" {
		want = opts.SidecarStyle
		if want == "" {
			want = fork.StyleDotUnderscore
		}
	}
	if want == "" || want == "auto" {
		if fork.XattrSupported(dst) {
			want = fork.BackendXattr
		} else if opts.SidecarStyle != "" {
			want = opts.SidecarStyle
		} else {
			want = fork.StyleDotUnderscore
		}
	}
	be, style, err := fork.ChooseBackend(dst, want)
	if err != nil {
		return "", err
	}
	fallback := false
	if m.HasFinder || m.HasResource {
		if err := fork.StoreMeta(dst, be, style, m); err != nil {
			// ext4 limits one xattr value to one filesystem block (4 KiB),
			// so large resource forks cannot go in user.org.netatalk.ResourceFork
			// there. Keep the fork in a "._" AppleDouble sidecar instead of
			// failing and losing it.
			if be == fork.BackendXattr && m.HasResource && IsXattrTooBig(err) {
				be, style = fork.BackendAppleDouble, fork.StyleDotUnderscore
				if rerr := removeMetadataXattrs(dst); rerr != nil {
					return "", rerr
				}
				if serr := fork.StoreMeta(dst, be, style, m); serr != nil {
					return "", serr
				}
				fallback = true
			} else {
				return "", err
			}
		}
	}
	if m.HasDates {
		if err := storeDates(dst, be, style, m); err != nil {
			return "", err
		}
	}
	if fallback {
		return "appledouble (dotunderscore; resource fork too large for xattr)", nil
	}
	if be == fork.BackendAppleDouble && style != "" {
		return be + " (" + style + ")", nil
	}
	return be, nil
}

func dateBytes(d fork.Dates) []byte {
	nd := make([]byte, 16)
	binary.BigEndian.PutUint32(nd[0:4], uint32(d.Create))
	binary.BigEndian.PutUint32(nd[4:8], uint32(d.Modify))
	binary.BigEndian.PutUint32(nd[8:12], uint32(d.Backup))
	binary.BigEndian.PutUint32(nd[12:16], uint32(d.Access))
	return nd
}

// storeDates records dates. fork.StoreMeta only writes Finder info and the
// resource fork, so dates are patched in afterwards.
func storeDates(path, backend, style string, m fork.Meta) error {
	nd := dateBytes(m.Dates)
	if backend == fork.BackendXattr {
		blob, ok, err := fork.RawMetadataXattr(path)
		if err != nil {
			return err
		}
		if !ok {
			if err := fork.WriteXattrMeta(path, fork.Meta{FinderInfo: m.FinderInfo, HasFinder: true}); err != nil {
				return err
			}
			blob, ok, err = fork.RawMetadataXattr(path)
			if err != nil || !ok {
				return err
			}
		}
		if len(blob) == fork.NetatalkEASize {
			out := append([]byte(nil), blob...)
			copy(out[354:370], nd)
			return setMetadataXattr(path, out)
		}
		ad, err := fork.ParseMetadataEA(blob)
		if err != nil {
			return err
		}
		ad.Set(fork.IDFileDates, nd)
		return setMetadataXattr(path, ad.Encode())
	}
	sp := fork.SidecarPathFor(path, style)
	ad, err := fork.ReadSidecar(sp)
	if err != nil {
		ad = fork.NewSidecar(m.FinderInfo, m.ResourceFork)
		if !m.HasFinder {
			ad.Remove(fork.IDFinderInfo)
		}
	}
	if old, ok := ad.Get(fork.IDFileDates); ok && len(old) >= 16 {
		copy(nd[8:12], old[8:12])
	}
	ad.Set(fork.IDFileDates, nd)
	if style == fork.StyleAppleDouble {
		if err := os.MkdirAll(filepath.Dir(sp), 0o755); err != nil {
			return err
		}
	}
	if err := fork.WriteFileAtomic(sp, ad.Encode(), 0o644); err != nil {
		return fmt.Errorf("%s: %w", sp, err)
	}
	return nil
}

// IsXattrTooBig reports whether an xattr write failed because the value
// exceeds the filesystem's per-attribute size limit.
func IsXattrTooBig(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.E2BIG) || errors.Is(err, syscall.ENOTSUP)
}
