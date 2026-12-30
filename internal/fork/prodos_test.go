package fork

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestProDOSRecordRoundTrip(t *testing.T) {
	p := ProDOSInfo{Access: 0x00C3, FileType: 0x06, AuxType: 0x2000}
	b := p.Encode()
	want := []byte{0x00, 0xC3, 0x00, 0x06, 0x00, 0x00, 0x20, 0x00}
	if !bytes.Equal(b, want) {
		t.Fatalf("encode = %x, want %x", b, want)
	}
	got, err := DecodeProDOSInfo(b)
	if err != nil || got != p {
		t.Fatalf("decode = %+v, %v", got, err)
	}
	if _, err := DecodeProDOSInfo(b[:7]); err == nil {
		t.Fatal("short record accepted")
	}
}

func TestFinderMapping(t *testing.T) {
	cases := []struct {
		t    uint16
		aux  uint32
		want string
	}{
		{0x04, 0, "TEXT"},
		{0xFF, 0, "PSYS"},
		{0xB3, 0, "PS16"},
		{0x00, 0, "BINA"},
		{0x04, 0x1234, "p\x04\x124"},
		{0x06, 0x2000, "p\x06\x20\x00"},
		{0xFC, 0x1234, "p\xfc\x124"},
		{0xB0, 0x0001, "p\xb0\x00\x01"},
	}
	for _, c := range cases {
		p := ProDOSInfo{FileType: c.t, AuxType: c.aux}
		got := FinderTypeForProDOS(p)
		if got != c.want {
			t.Errorf("type $%02X aux $%04X: got %q want %q", c.t, c.aux, got, c.want)
		}
		var fi FinderInfo
		fi = ApplyProDOSFinder(fi, p)
		if !FinderMatchesProDOS(fi, p) {
			t.Errorf("mapping does not round trip for %+v", p)
		}
	}
	var fi FinderInfo
	_ = fi.SetType("pPDF")
	_ = fi.SetCreator("CARO")
	if IsProDOSFinder(fi) {
		t.Fatal("a Mac type starting with p was treated as ProDOS")
	}
	_ = fi.SetType("TEXT")
	_ = fi.SetCreator("pdos")
	ft, aux, ok := ProDOSFromFinder(fi)
	if !ok || ft != 4 || aux != 0 {
		t.Fatalf("TEXT/pdos = %x %x %v", ft, aux, ok)
	}
}

func TestProDOSStoredPerBackend(t *testing.T) {
	info := ProDOSInfo{Access: 0xC3, FileType: 0x06, AuxType: 0x2000}
	for _, be := range []struct{ backend, style string }{
		{BackendXattr, ""},
		{BackendAppleDouble, StyleAppleDouble},
		{BackendAppleDouble, StyleDotUnderscore},
	} {
		dir := t.TempDir()
		p := filepath.Join(dir, "FILE")
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		if be.backend == BackendXattr && !XattrSupported(p) {
			t.Skip("no xattr support")
		}
		var fi FinderInfo
		fi.SetFlags(0x4000)
		fi = ApplyProDOSFinder(fi, info)
		m := Meta{FinderInfo: fi, HasFinder: true, ProDOS: info, HasProDOS: true}
		if err := StoreMeta(p, be.backend, be.style, m); err != nil {
			t.Fatal(err)
		}
		obj, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if !obj.Meta.HasProDOS || obj.Meta.ProDOS != info {
			t.Fatalf("%s/%s: record = %+v found=%v", be.backend, be.style, obj.Meta.ProDOS, obj.Meta.HasProDOS)
		}
		if obj.Meta.FinderInfo.Flags() != 0x4000 {
			t.Fatalf("flags lost: %x", obj.Meta.FinderInfo.Flags())
		}
		if be.backend == BackendXattr {
			md, ok, err := RawMetadataXattr(p)
			if err != nil || !ok {
				t.Fatal("metadata xattr missing")
			}
			if len(md) != NetatalkEASize {
				t.Fatalf("metadata xattr is %d bytes, want %d", len(md), NetatalkEASize)
			}
			ad, err := ParseMetadataEA(md)
			if err != nil {
				t.Fatal(err)
			}
			if _, has := ad.Get(IDProDOSInfo); has {
				t.Fatal("entry 11 was added to the Netatalk metadata xattr")
			}
			x, ok, err := ReadProDOSXattr(p)
			if err != nil || !ok || !bytes.Equal(x, info.Encode()) {
				t.Fatalf("separate ProDOS xattr = %x ok=%v err=%v", x, ok, err)
			}
		} else {
			ad, err := ReadSidecar(SidecarPathFor(p, be.style))
			if err != nil {
				t.Fatal(err)
			}
			d, ok := ad.Get(IDProDOSInfo)
			if !ok || !bytes.Equal(d, info.Encode()) {
				t.Fatalf("sidecar entry 11 = %x ok=%v", d, ok)
			}
		}
		// A later Finder-only update must keep the ProDOS record.
		var fi2 FinderInfo
		_ = fi2.SetType("TEXT")
		_ = fi2.SetCreator("pdos")
		if err := StoreMeta(p, be.backend, be.style, Meta{FinderInfo: fi2, HasFinder: true}); err != nil {
			t.Fatal(err)
		}
		obj, err = Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if !obj.Meta.HasProDOS || obj.Meta.ProDOS != info {
			t.Fatalf("%s: Finder-only update lost the ProDOS record", be.backend)
		}
		if !IsAppleIIFile(p) {
			t.Fatal("Apple II file not recognized")
		}
	}
}
