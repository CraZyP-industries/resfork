package codec

import (
	"encoding/binary"
	"fmt"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// IsAppleSingle reports whether b starts with the AppleSingle magic.
func IsAppleSingle(b []byte) bool {
	return len(b) >= 4 && binary.BigEndian.Uint32(b[:4]) == fork.MagicAppleSingle
}

// IsAppleDouble reports whether b starts with the AppleDouble magic.
func IsAppleDouble(b []byte) bool {
	return len(b) >= 4 && binary.BigEndian.Uint32(b[:4]) == fork.MagicAppleDouble
}

func fromAppleContainer(b []byte, magic uint32, format string) (*File, error) {
	ad, err := fork.ParseAppleDouble(b)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	if ad.Magic != magic {
		return nil, fmt.Errorf("%w: unexpected magic 0x%08x", ErrFormat, ad.Magic)
	}
	f := &File{Format: format}
	if magic == fork.MagicAppleSingle {
		f.Version = "AppleSingle"
	} else {
		f.Version = "AppleDouble"
	}
	if ad.Version == fork.Version1 {
		f.Version += " v1"
	} else {
		f.Version += " v2"
	}
	if d, ok := ad.Get(fork.IDDataFork); ok {
		f.DataFork = d
	}
	if r, ok := ad.Get(fork.IDResourceFork); ok {
		f.ResourceFork = r
	}
	if n, ok := ad.Get(fork.IDRealName); ok {
		f.Name = string(n)
	}
	if c, ok := ad.Get(fork.IDComment); ok {
		f.Comment = string(c)
	}
	if fi, ok := ad.FinderInfo(); ok {
		f.FinderInfo = fi.Raw
		f.HasFinder = true
		f.Type = fi.Type()
		f.Creator = fi.Creator()
		f.Flags = fi.Flags()
	}
	if d, ok := ad.Get(fork.IDProDOSInfo); ok {
		f.ProDOS = append([]byte(nil), d...)
		f.HasProDOS = true
	}
	if dt, ok := ad.Dates(); ok {
		f.Created = uint32(dt.Create)
		f.Modified = uint32(dt.Modify)
	}
	return f, nil
}

// DecodeAppleSingle decodes an AppleSingle file (data fork, resource fork,
// Finder info, real name, comment, and dates).
func DecodeAppleSingle(b []byte) (*File, error) {
	return fromAppleContainer(b, fork.MagicAppleSingle, "applesingle")
}

// DecodeAppleDouble decodes an AppleDouble file such as a "._" sidecar or a
// Netatalk .AppleDouble entry. The data fork is normally absent.
func DecodeAppleDouble(b []byte) (*File, error) {
	return fromAppleContainer(b, fork.MagicAppleDouble, "appledouble")
}

// EncodeAppleSingle encodes f as AppleSingle version 2.
func EncodeAppleSingle(f *File) []byte {
	ad := &fork.AppleDouble{Magic: fork.MagicAppleSingle, Version: fork.Version2}
	copy(ad.Filler[:], fork.FillerMacOSX)
	if f.Name != "" {
		ad.Set(fork.IDRealName, []byte(f.Name))
	}
	var fi fork.FinderInfo
	fi.Raw = f.FinderInfo
	if !f.HasFinder {
		copy(fi.Raw[0:4], fit4(f.Type))
		copy(fi.Raw[4:8], fit4(f.Creator))
		binary.BigEndian.PutUint16(fi.Raw[8:10], f.Flags)
	}
	ad.Set(fork.IDFinderInfo, append([]byte(nil), fi.Raw[:]...))
	ad.Set(fork.IDDataFork, append([]byte(nil), f.DataFork...))
	ad.Set(fork.IDResourceFork, append([]byte(nil), f.ResourceFork...))
	if f.Created != 0 || f.Modified != 0 {
		ad.SetDates(fork.Dates{
			Create: int32(f.Created),
			Modify: int32(f.Modified),
			Backup: fork.NoAppleDoubleDate,
			Access: int32(f.Modified),
		})
	}
	if f.HasProDOS {
		ad.Set(fork.IDProDOSInfo, append([]byte(nil), f.ProDOS...))
	}
	return ad.Encode()
}
