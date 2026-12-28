package rsrc

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image/png"
	"strings"
	"testing"
)

func buildTestFork(attrs uint16, resources []Resource) []byte {
	const dataOff = 256
	type typeGroup struct {
		typ  string
		list []Resource
	}
	var groups []typeGroup
	idx := map[string]int{}
	for _, r := range resources {
		i, ok := idx[r.Type]
		if !ok {
			i = len(groups)
			idx[r.Type] = i
			groups = append(groups, typeGroup{typ: r.Type})
		}
		groups[i].list = append(groups[i].list, r)
	}

	var dataBuf bytes.Buffer
	var nameBuf bytes.Buffer
	type refRec struct {
		id      int16
		nameOff uint16
		attrs   uint8
		dataOff uint32
	}
	refs := make([][]refRec, len(groups))
	for gi, g := range groups {
		for _, r := range g.list {
			do := uint32(dataBuf.Len())
			_ = binary.Write(&dataBuf, binary.BigEndian, uint32(len(r.Data)))
			dataBuf.Write(r.Data)

			no := uint16(0xFFFF)
			if r.Name != "" {
				no = uint16(nameBuf.Len())
				nameBuf.WriteByte(byte(len(r.Name)))
				nameBuf.WriteString(r.Name)
			}
			refs[gi] = append(refs[gi], refRec{id: r.ID, nameOff: no, attrs: r.Attributes, dataOff: do})
		}
	}

	const typeListOff = 28
	var typeList bytes.Buffer
	if len(groups) == 0 {
		_ = binary.Write(&typeList, binary.BigEndian, uint16(0xFFFF))
	} else {
		_ = binary.Write(&typeList, binary.BigEndian, uint16(len(groups)-1))
	}
	refStartRel := uint16(2 + len(groups)*8)
	var refBuf bytes.Buffer
	for gi, g := range groups {
		typeList.WriteString(g.typ)
		_ = binary.Write(&typeList, binary.BigEndian, uint16(len(g.list)-1))
		_ = binary.Write(&typeList, binary.BigEndian, refStartRel+uint16(refBuf.Len()))
		for _, rr := range refs[gi] {
			_ = binary.Write(&refBuf, binary.BigEndian, rr.id)
			_ = binary.Write(&refBuf, binary.BigEndian, rr.nameOff)
			refBuf.WriteByte(rr.attrs)
			refBuf.WriteByte(byte(rr.dataOff >> 16))
			refBuf.WriteByte(byte(rr.dataOff >> 8))
			refBuf.WriteByte(byte(rr.dataOff))
			_ = binary.Write(&refBuf, binary.BigEndian, uint32(0))
		}
	}
	typeList.Write(refBuf.Bytes())
	nameListOff := uint16(typeListOff + typeList.Len())

	var mapBuf bytes.Buffer
	mapBuf.Write(make([]byte, 16))
	_ = binary.Write(&mapBuf, binary.BigEndian, uint32(0))
	_ = binary.Write(&mapBuf, binary.BigEndian, uint16(0))
	_ = binary.Write(&mapBuf, binary.BigEndian, attrs)
	_ = binary.Write(&mapBuf, binary.BigEndian, uint16(typeListOff))
	_ = binary.Write(&mapBuf, binary.BigEndian, nameListOff)
	mapBuf.Write(typeList.Bytes())
	mapBuf.Write(nameBuf.Bytes())

	mapOff := uint32(dataOff + dataBuf.Len())
	dataLen := uint32(dataBuf.Len())
	mapLen := uint32(mapBuf.Len())

	var hdr [16]byte
	binary.BigEndian.PutUint32(hdr[0:4], dataOff)
	binary.BigEndian.PutUint32(hdr[4:8], mapOff)
	binary.BigEndian.PutUint32(hdr[8:12], dataLen)
	binary.BigEndian.PutUint32(hdr[12:16], mapLen)
	copy(mapBuf.Bytes()[:16], hdr[:])

	var out bytes.Buffer
	out.Write(hdr[:])
	out.Write(make([]byte, dataOff-16))
	out.Write(dataBuf.Bytes())
	out.Write(mapBuf.Bytes())
	return out.Bytes()
}

func makeVers(major, minorBug, stage, nonFinal byte, region uint16, short, long string) []byte {
	var b bytes.Buffer
	b.Write([]byte{major, minorBug, stage, nonFinal})
	_ = binary.Write(&b, binary.BigEndian, region)
	b.WriteByte(byte(len(short)))
	b.WriteString(short)
	b.WriteByte(byte(len(long)))
	b.WriteString(long)
	return b.Bytes()
}

func makeSTR(s string) []byte {
	return append([]byte{byte(len(s))}, []byte(s)...)
}

func makeSTRList(items ...string) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(len(items)))
	for _, s := range items {
		b.WriteByte(byte(len(s)))
		b.WriteString(s)
	}
	return b.Bytes()
}

func makeFREF(ft string, localID int16) []byte {
	var b bytes.Buffer
	b.WriteString(ft)
	_ = binary.Write(&b, binary.BigEndian, localID)
	b.WriteByte(0)
	return b.Bytes()
}

func makeBNDL(owner string, ownerID int16, frefResID int16) []byte {
	var b bytes.Buffer
	b.WriteString(owner)
	_ = binary.Write(&b, binary.BigEndian, ownerID)
	_ = binary.Write(&b, binary.BigEndian, uint16(1))
	b.WriteString("ICN#")
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	_ = binary.Write(&b, binary.BigEndian, int16(0))
	_ = binary.Write(&b, binary.BigEndian, int16(128))
	b.WriteString("FREF")
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	_ = binary.Write(&b, binary.BigEndian, int16(0))
	_ = binary.Write(&b, binary.BigEndian, frefResID)
	return b.Bytes()
}

func TestParseAndInspectSyntheticFork(t *testing.T) {
	icn := make([]byte, 256)
	icn[0] = 0x80
	for i := 128; i < 192; i++ {
		icn[i] = 0xFF
	}
	ics := make([]byte, 64)
	ics[0] = 0x80
	for i := 32; i < 64; i++ {
		ics[i] = 0xFF
	}
	icl8 := make([]byte, 1024)
	icl8[0] = 0
	icl8[1] = 255
	icl8[2] = 215

	raw := buildTestFork(0x0000, []Resource{
		{Type: "vers", ID: 1, Data: makeVers(0x07, 0x51, 0x80, 0, 0, "7.5.1", "7.5.1, Copyright Apple Computer")},
		{Type: "vers", ID: 2, Data: makeVers(0x01, 0x00, 0x60, 2, 0, "1.0b2", "ResFork Test Suite")},
		{Type: "STR ", ID: 128, Name: "Greeting", Data: makeSTR("Hello Classic Mac")},
		{Type: "STR#", ID: 129, Name: "Menu", Data: makeSTRList("Open", "Save", "Quit")},
		{Type: "FREF", ID: 128, Data: makeFREF("APPL", 0)},
		{Type: "BNDL", ID: 128, Data: makeBNDL("RFRK", 0, 128)},
		{Type: "ICN#", ID: 128, Name: "AppIcon", Data: icn},
		{Type: "ics#", ID: 128, Data: ics},
		{Type: "icl8", ID: 128, Data: icl8},
	})

	f, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(f.Resources) != 9 {
		t.Fatalf("got %d resources, want 9", len(f.Resources))
	}

	res := Inspect(f)
	if res.Count != 9 {
		t.Fatalf("Count=%d want 9", res.Count)
	}
	if len(res.Versions) != 2 {
		t.Fatalf("Versions=%d want 2", len(res.Versions))
	}
	if res.Versions[0].Major != 7 || res.Versions[0].Minor != 5 || res.Versions[0].Bugfix != 1 || res.Versions[0].Stage != "final" || res.Versions[0].Short != "7.5.1" {
		t.Fatalf("unexpected vers #1: %+v", res.Versions[0])
	}
	if res.Versions[1].Stage != "beta" || res.Versions[1].NonFinal != 2 {
		t.Fatalf("unexpected vers #2: %+v", res.Versions[1])
	}
	if len(res.Strings) != 1 || res.Strings[0].Value != "Hello Classic Mac" || res.Strings[0].Name != "Greeting" {
		t.Fatalf("unexpected STR : %+v", res.Strings)
	}
	if len(res.StringLists) != 1 || len(res.StringLists[0].Values) != 3 || res.StringLists[0].Values[2] != "Quit" {
		t.Fatalf("unexpected STR#: %+v", res.StringLists)
	}
	if len(res.Bundles) != 1 || res.Bundles[0].Owner != "RFRK" || len(res.Bundles[0].FileTypes) != 1 || res.Bundles[0].FileTypes[0] != "APPL" {
		t.Fatalf("unexpected BNDL: %+v", res.Bundles)
	}
	if len(res.Icons) != 3 {
		t.Fatalf("got %d icons, want 3", len(res.Icons))
	}
	for _, ic := range res.Icons {
		if !strings.HasPrefix(ic.DataURL, "data:image/png;base64,") {
			t.Fatalf("icon %s #%d missing data URL prefix", ic.Type, ic.ID)
		}
		pngBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ic.DataURL, "data:image/png;base64,"))
		if err != nil {
			t.Fatalf("icon %s #%d bad base64: %v", ic.Type, ic.ID, err)
		}
		img, err := png.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			t.Fatalf("icon %s #%d bad PNG: %v", ic.Type, ic.ID, err)
		}
		b := img.Bounds()
		if b.Dx() != ic.Width || b.Dy() != ic.Height {
			t.Fatalf("icon %s #%d size %dx%d, want %dx%d", ic.Type, ic.ID, b.Dx(), b.Dy(), ic.Width, ic.Height)
		}
		if ic.Type == "icl8" {
			r, g, bl, a := img.At(0, 0).RGBA()
			if r == 0 || g == 0 || bl == 0 || a != 0xFFFF {
				t.Fatalf("icl8 (0,0) = %d,%d,%d,%d want opaque white", r, g, bl, a)
			}
			_, _, _, a2 := img.At(0, 31).RGBA()
			if a2 != 0 {
				t.Fatalf("icl8 (0,31) alpha=%d want 0 (masked out by ICN#)", a2)
			}
		}
	}
}

func TestParseEmptyFork(t *testing.T) {
	raw := buildTestFork(0, nil)
	f, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse empty fork failed: %v", err)
	}
	if len(f.Resources) != 0 {
		t.Fatalf("got %d resources, want 0", len(f.Resources))
	}
}

func TestParseCorruptInputsNeverPanic(t *testing.T) {
	cases := [][]byte{
		nil,
		{},
		{0, 1, 2, 3},
		make([]byte, 16),
		make([]byte, 256),
		{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF},
	}
	valid := buildTestFork(0, []Resource{
		{Type: "STR ", ID: 128, Name: "Test", Data: makeSTR("abc")},
	})
	for n := 0; n < len(valid); n += 7 {
		cases = append(cases, valid[:n])
	}
	bad1 := append([]byte(nil), valid...)
	mapOff := binary.BigEndian.Uint32(bad1[4:8])
	binary.BigEndian.PutUint16(bad1[mapOff+24:mapOff+26], 0x9999)
	cases = append(cases, bad1)

	bad2 := append([]byte(nil), valid...)
	binary.BigEndian.PutUint16(bad2[mapOff+26:mapOff+28], 0x9999)
	cases = append(cases, bad2)

	for i, c := range cases {
		_, err := Parse(c)
		if err == nil {
			t.Errorf("case %d (len %d): expected error for corrupt fork, got nil", i, len(c))
		}
	}
}
