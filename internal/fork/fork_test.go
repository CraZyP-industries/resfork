package fork

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func fi(typ, creator string, flags uint16) FinderInfo {
	var f FinderInfo
	copy(f.Raw[0:4], typ)
	copy(f.Raw[4:8], creator)
	f.SetFlags(flags)
	f.Raw[20] = 0x42 // extended Finder info byte must survive updates
	return f
}

func TestAppleDoubleRoundTrip(t *testing.T) {
	want := fi("SIT!", "SIT!", 0x2000)
	rsrc := bytes.Repeat([]byte{0x90, 0x01}, 100)
	ad := NewSidecar(want, rsrc)
	ad.Set(IDRealName, []byte("Archive.sit"))
	ad.Set(IDComment, []byte("hello"))
	ad.Set(IDFileDates, make([]byte, 16))
	enc := ad.Encode()
	got, err := ParseAppleDouble(enc)
	if err != nil {
		t.Fatal(err)
	}
	gfi, ok := got.FinderInfo()
	if !ok || gfi != want {
		t.Fatalf("finder info mismatch: %+v", gfi)
	}
	if r, _ := got.Get(IDResourceFork); !bytes.Equal(r, rsrc) {
		t.Fatal("resource fork mismatch")
	}
	if n, _ := got.Get(IDRealName); string(n) != "Archive.sit" {
		t.Fatal("real name mismatch")
	}
	if !bytes.Equal(got.Encode(), enc) {
		t.Fatal("re-encode differs")
	}
}

func TestAppleDoubleRejectsCorrupt(t *testing.T) {
	enc := NewSidecar(fi("TEXT", "ttxt", 0), []byte("rsrc")).Encode()
	if _, err := ParseAppleDouble(enc[:10]); !errors.Is(err, ErrCorrupt) {
		t.Errorf("short: %v", err)
	}
	bad := append([]byte(nil), enc...)
	bad[0] = 0x12
	if _, err := ParseAppleDouble(bad); !errors.Is(err, ErrNotAppleDouble) {
		t.Errorf("magic: %v", err)
	}
	// Point the resource entry past the end.
	bad = append([]byte(nil), enc...)
	binary.BigEndian.PutUint32(bad[HeaderLen+EntryLen+8:], 1<<20)
	if _, err := ParseAppleDouble(bad); !errors.Is(err, ErrCorrupt) {
		t.Errorf("bounds: %v", err)
	}
	if _, err := ParseAppleDouble(enc[:len(enc)-2]); !errors.Is(err, ErrCorrupt) {
		t.Errorf("truncated: %v", err)
	}
}

func TestNetatalkMetadataLayout(t *testing.T) {
	want := fi("dImg", "dCpy", 0)
	b := NewNetatalkMetadata(want)
	if len(b) != 402 {
		t.Fatalf("size = %d, want 402", len(b))
	}
	if binary.BigEndian.Uint32(b[0:4]) != MagicAppleDouble || binary.BigEndian.Uint32(b[4:8]) != Version2 {
		t.Fatal("bad magic/version")
	}
	if string(b[8:24]) != FillerNetatalk {
		t.Fatalf("filler = %q", b[8:24])
	}
	if binary.BigEndian.Uint16(b[24:26]) != 8 {
		t.Fatal("entry count")
	}
	if binary.BigEndian.Uint32(b[26:30]) != IDFinderInfo || binary.BigEndian.Uint32(b[30:34]) != 122 {
		t.Fatal("finder entry location")
	}
	ad, err := ParseMetadataEA(b)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := ad.FinderInfo()
	if !ok || got != want {
		t.Fatal("finder info mismatch")
	}
	// Update keeps comment bytes.
	b[154] = 'X'
	upd, err := UpdateMetadataFinderInfo(b, fi("TEXT", "ttxt", 1))
	if err != nil {
		t.Fatal(err)
	}
	if upd[154] != 'X' || string(upd[122:126]) != "TEXT" || upd[142] != 0x42 {
		t.Fatal("update did not preserve other fields")
	}
}

func TestIsBlank(t *testing.T) {
	for _, s := range []string{"", "\x00\x00\x00\x00", "????", "    ", "??"} {
		if !IsBlank(s) {
			t.Errorf("%q should be blank", s)
		}
	}
	for _, s := range []string{"TEXT", "SIT!", "?TXT"} {
		if IsBlank(s) {
			t.Errorf("%q should not be blank", s)
		}
	}
}

func TestXattrBackend(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "file.sit")
	if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !XattrSupported(p) {
		t.Skip("filesystem does not support xattrs")
	}
	rsrc := bytes.Repeat([]byte{7}, 500)
	want := fi("SIT!", "SIT!", 0x0100)
	if err := WriteXattrMeta(p, Meta{FinderInfo: want, HasFinder: true, ResourceFork: rsrc, HasResource: true}); err != nil {
		if errors.Is(err, ErrNoXattrSupport) {
			t.Skip("xattrs not supported")
		}
		t.Fatal(err)
	}
	names, err := ListXattrs(p)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	if !have[XattrMetadata] || !have[XattrResourceFork] {
		t.Fatalf("xattrs = %v", names)
	}
	raw, ok, err := RawMetadataXattr(p)
	if err != nil || !ok || len(raw) != 402 {
		t.Fatalf("metadata xattr len=%d ok=%v err=%v", len(raw), ok, err)
	}
	obj, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Backend != BackendXattr || obj.Meta.FinderInfo != want || !bytes.Equal(obj.Meta.ResourceFork, rsrc) {
		t.Fatalf("load mismatch: backend=%s", obj.Backend)
	}
	// Changing type keeps resource fork.
	if err := WriteXattrMeta(p, Meta{FinderInfo: fi("SITD", "SIT!", 0), HasFinder: true}); err != nil {
		t.Fatal(err)
	}
	obj, _ = Load(p)
	if obj.Meta.FinderInfo.Type() != "SITD" || len(obj.Meta.ResourceFork) != 500 {
		t.Fatal("update lost data")
	}
}

func TestSidecarBackends(t *testing.T) {
	for _, style := range []string{StyleDotUnderscore, StyleAppleDouble} {
		dir := t.TempDir()
		p := filepath.Join(dir, "doc.txt")
		if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
		rsrc := []byte("resource-bytes")
		if err := WriteSidecar(p, style, Meta{FinderInfo: fi("TEXT", "ttxt", 0), HasFinder: true, ResourceFork: rsrc, HasResource: true}); err != nil {
			t.Fatal(err)
		}
		sp := SidecarPathFor(p, style)
		if _, err := os.Stat(sp); err != nil {
			t.Fatalf("%s: sidecar missing: %v", style, err)
		}
		ad, err := ReadSidecar(sp)
		if err != nil {
			t.Fatal(err)
		}
		if r, _ := ad.Get(IDResourceFork); !bytes.Equal(r, rsrc) {
			t.Fatal("resource mismatch")
		}
		// Update finder only, resource must stay.
		if err := WriteSidecar(p, style, Meta{FinderInfo: fi("RTF ", "MSWD", 0), HasFinder: true}); err != nil {
			t.Fatal(err)
		}
		ad, _ = ReadSidecar(sp)
		if r, _ := ad.Get(IDResourceFork); !bytes.Equal(r, rsrc) {
			t.Fatal("resource lost on update")
		}
		fsp, st, ok := FindSidecar(p)
		if !ok || fsp != sp || st != style {
			t.Fatalf("FindSidecar = %s %s %v", fsp, st, ok)
		}
	}
}

func TestLoadPrefersSidecarWhenNoXattr(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	os.WriteFile(p, []byte("x"), 0o644)
	obj, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Backend != BackendPlain {
		t.Fatalf("backend = %s", obj.Backend)
	}
	WriteSidecar(p, StyleDotUnderscore, Meta{FinderInfo: fi("TEXT", "ttxt", 0), HasFinder: true})
	obj, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Backend != BackendAppleDouble || obj.Meta.FinderInfo.Type() != "TEXT" {
		t.Fatalf("backend = %s", obj.Backend)
	}
}
