package typecreator

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func dc42() []byte {
	data := make([]byte, 84+800*1024)
	data[0] = 4
	copy(data[1:], "Disk")
	binary.BigEndian.PutUint32(data[0x40:], 800*1024)
	data[0x52], data[0x53] = 0x01, 0x00
	return data
}

func hfs() []byte {
	d := make([]byte, 4096)
	copy(d[1024:], "BD")
	return d
}

func udif() []byte {
	d := make([]byte, 2048)
	copy(d[len(d)-512:], "koly")
	return d
}

func mb() []byte {
	h := make([]byte, 128)
	h[1] = 3
	copy(h[2:], "foo")
	binary.BigEndian.PutUint16(h[124:], crc16(h[:124]))
	return h
}

func TestDetect(t *testing.T) {
	d := New()
	sit := append([]byte("SIT!\x00\x01\x00\x00\x00\x10rLau"), make([]byte, 10)...)
	cases := []struct {
		name, file string
		data       []byte
		typ, cre   string
		by         string
	}{
		{"stuffit5", "x.sit", []byte("StuffIt (c)1997-2005 Aladdin Systems"), "SITD", "SIT!", "magic"},
		{"stuffit", "x.sit", sit, "SIT!", "SIT!", "magic"},
		{"binhex", "x.hqx", []byte("(This file must be converted with BinHex 4.0)\r:"), "TEXT", "BNHQ", "magic"},
		{"macbinary", "x.bin", mb(), "BINA", "mBIN", "magic"},
		{"dc42", "x.img", dc42(), "dImg", "dCpy", "magic"},
		{"udif", "x.dmg", udif(), "rohd", "ddsk", "magic"},
		{"hfs", "x.dsk", hfs(), "dImg", "ddsk", "magic"},
		{"pdf", "x.pdf", []byte("%PDF-1.3"), "PDF ", "CARO", "magic"},
		{"png", "x", []byte("\x89PNG\r\n\x1a\n...."), "PNGf", "ogle", "magic"},
		{"gif", "x", []byte("GIF89a"), "GIFf", "ogle", "magic"},
		{"jpeg", "x", []byte("\xff\xd8\xff\xe0"), "JPEG", "ogle", "magic"},
		{"aiff", "x", []byte("FORM\x00\x00\x00\x00AIFF"), "AIFF", "TVOD", "magic"},
		{"mov", "x", []byte("\x00\x00\x00\x08wide"), "MooV", "TVOD", "magic"},
		{"rtf", "x", []byte("{\\rtf1"), "RTF ", "MSWD", "magic"},
		{"stack", "x", []byte("STAK"), "STAK", "WILD", "magic"},
		{"cpt", "Game.CPT", []byte{0x01, 0x02}, "PACT", "CPCT", "extension"},
		{"sea", "Install.sea", nil, "APPL", "aust", "extension"},
		{"toast", "disc.toast", nil, "CDr3", "CDr3", "extension"},
		{"iso", "disc.ISO", nil, "ROHD", "CDr3", "extension"},
		{"txt", "Read Me.txt", nil, "TEXT", "ttxt", "extension"},
		{"pict", "art.pict", nil, "PICT", "ttxt", "extension"},
		{"rsrc", "res.rsrc", nil, "rsrc", "RSED", "extension"},
		{"smi", "img.smi", nil, "rohd", "ddsk", "extension"},
		{"bin ext", "file.bin", []byte("not macbinary"), "BINA", "hDmp", "extension"},
		{"psfont", "font.pfb", nil, "LWFN", "TYP1", "extension"},
		{"ttf", "font.ttf", nil, "tfil", "DMOV", "extension"},
	}
	for _, c := range cases {
		m, ok := d.Detect(c.file, c.data)
		if !ok {
			t.Errorf("%s: no match", c.name)
			continue
		}
		if m.Type != c.typ || m.Creator != c.cre || m.By != c.by {
			t.Errorf("%s: got %q/%q by %s, want %q/%q by %s", c.name, m.Type, m.Creator, m.By, c.typ, c.cre, c.by)
		}
	}
	if _, ok := d.Detect("unknown.qqq", []byte("nothing")); ok {
		t.Error("unexpected match")
	}
}

func TestMagicBeatsExtension(t *testing.T) {
	d := New()
	m, ok := d.Detect("picture.txt", []byte("\x89PNG\r\n\x1a\n"))
	if !ok || m.Type != "PNGf" || m.By != "magic" {
		t.Fatalf("got %+v %v", m, ok)
	}
}

func TestCustomRules(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "rules.json")
	os.WriteFile(p, []byte(`{"rules":[
	  {"name":"my png","magic_hex":"89504e47","type":"PNGf","creator":"ogle"},
	  {"name":"my ext","extensions":[".qqq"],"type":"ABCD","creator":"EFGH"}
	]}`), 0o644)
	rules, err := LoadRules(p)
	if err != nil {
		t.Fatal(err)
	}
	d := New()
	d.AddCustom(rules)
	m, ok := d.Detect("a.png", []byte("\x89PNG\r\n\x1a\n"))
	if !ok || m.Rule != "my png" {
		t.Fatalf("custom magic: %+v", m)
	}
	m, ok = d.Detect("a.QQQ", nil)
	if !ok || m.Type != "ABCD" || m.Creator != "EFGH" {
		t.Fatalf("custom ext: %+v", m)
	}
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte(`[{"type":"ABC","creator":"EFGH","extensions":[".x"]}]`), 0o644)
	if _, err := LoadRules(bad); err == nil {
		t.Fatal("short type accepted")
	}
}
