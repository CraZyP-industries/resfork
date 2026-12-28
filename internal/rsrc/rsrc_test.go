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

func makeFormat1StdSH(sampleRateFixed uint32, pcm []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(1))      // format 1
	_ = binary.Write(&b, binary.BigEndian, uint16(1))      // 1 modifier
	_ = binary.Write(&b, binary.BigEndian, uint16(5))      // sampledSynth
	_ = binary.Write(&b, binary.BigEndian, uint32(0x0080)) // initMono
	_ = binary.Write(&b, binary.BigEndian, uint16(1))      // 1 command
	headerOff := uint32(4 + 6 + 2 + 8)
	_ = binary.Write(&b, binary.BigEndian, uint16(0x8051)) // bufferCmd | dataOffsetFlag
	_ = binary.Write(&b, binary.BigEndian, uint16(0))      // param1
	_ = binary.Write(&b, binary.BigEndian, headerOff)      // param2 = offset to stdSH
	// stdSH (22 bytes)
	_ = binary.Write(&b, binary.BigEndian, uint32(0))        // samplePtr
	_ = binary.Write(&b, binary.BigEndian, uint32(len(pcm))) // length
	_ = binary.Write(&b, binary.BigEndian, sampleRateFixed)  // 16.16 fixed-point Hz
	_ = binary.Write(&b, binary.BigEndian, uint32(0))        // loopStart
	_ = binary.Write(&b, binary.BigEndian, uint32(0))        // loopEnd
	b.WriteByte(0x00)                                        // encode = stdSH
	b.WriteByte(60)                                          // baseFrequency
	b.Write(pcm)
	return b.Bytes()
}

func makeFormat2ExtSH(sampleRateFixed uint32, channels uint32, sampleSize uint16, numFrames uint32, pcmBE []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(2)) // format 2
	_ = binary.Write(&b, binary.BigEndian, uint16(0)) // refCount
	_ = binary.Write(&b, binary.BigEndian, uint16(1)) // 1 command
	headerOff := uint32(6 + 8)
	_ = binary.Write(&b, binary.BigEndian, uint16(0x8050)) // soundCmd | dataOffsetFlag
	_ = binary.Write(&b, binary.BigEndian, uint16(0))      // param1
	_ = binary.Write(&b, binary.BigEndian, headerOff)      // param2 = offset to extSH
	// extSH (64 bytes)
	_ = binary.Write(&b, binary.BigEndian, uint32(0))       // samplePtr
	_ = binary.Write(&b, binary.BigEndian, channels)        // numChannels
	_ = binary.Write(&b, binary.BigEndian, sampleRateFixed) // sampleRate
	_ = binary.Write(&b, binary.BigEndian, uint32(0))       // loopStart
	_ = binary.Write(&b, binary.BigEndian, uint32(0))       // loopEnd
	b.WriteByte(0xFF)                                       // encode = extSH
	b.WriteByte(60)                                         // baseFrequency
	_ = binary.Write(&b, binary.BigEndian, numFrames)       // numFrames
	b.Write(make([]byte, 10))                               // AIFFSampleRate
	_ = binary.Write(&b, binary.BigEndian, uint32(0))       // markerChunk
	_ = binary.Write(&b, binary.BigEndian, uint32(0))       // instrumentChunks
	_ = binary.Write(&b, binary.BigEndian, uint32(0))       // AESRecording
	_ = binary.Write(&b, binary.BigEndian, sampleSize)      // sampleSize
	_ = binary.Write(&b, binary.BigEndian, uint16(0))       // futureUse1
	_ = binary.Write(&b, binary.BigEndian, uint32(0))       // futureUse2
	_ = binary.Write(&b, binary.BigEndian, uint32(0))       // futureUse3
	_ = binary.Write(&b, binary.BigEndian, uint32(0))       // futureUse4
	b.Write(pcmBE)
	return b.Bytes()
}

func makeFormat1CmpSH(sampleRateFixed uint32, channels uint32, formatTag string) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint16(1))
	_ = binary.Write(&b, binary.BigEndian, uint16(0)) // 0 modifiers
	_ = binary.Write(&b, binary.BigEndian, uint16(1)) // 1 command
	headerOff := uint32(4 + 2 + 8)
	_ = binary.Write(&b, binary.BigEndian, uint16(0x8051))
	_ = binary.Write(&b, binary.BigEndian, uint16(0))
	_ = binary.Write(&b, binary.BigEndian, headerOff)
	// cmpSH (64 bytes)
	hdr := make([]byte, 64)
	binary.BigEndian.PutUint32(hdr[4:8], channels)
	binary.BigEndian.PutUint32(hdr[8:12], sampleRateFixed)
	hdr[20] = 0xFE // cmpSH
	copy(hdr[40:44], formatTag)
	binary.BigEndian.PutUint16(hdr[56:58], uint16(3)) // MACE 3:1
	binary.BigEndian.PutUint16(hdr[62:64], 8)
	b.Write(hdr)
	return b.Bytes()
}

func TestDecodeSoundFormat1StdSH(t *testing.T) {
	pcm := make([]byte, 2225) // ~100ms at 22254.54 Hz
	for i := range pcm {
		pcm[i] = byte((i * 13) & 0xFF)
	}
	raw := makeFormat1StdSH(0x56EE8BA3, pcm)
	info, err := DecodeSound(128, "Sosumi", raw)
	if err != nil {
		t.Fatalf("DecodeSound stdSH error: %v", err)
	}
	if info.SampleRate != 22255 || info.Channels != 1 || info.BitsPerSample != 8 {
		t.Fatalf("unexpected stdSH info: %+v", info)
	}
	if info.DurationMS != 100 {
		t.Fatalf("duration_ms = %d, want 100", info.DurationMS)
	}
	if info.Note != "" {
		t.Fatalf("unexpected note: %q", info.Note)
	}
	if !strings.HasPrefix(info.WAVDataURL, "data:audio/wav;base64,") {
		t.Fatalf("unexpected WAVDataURL prefix: %q", info.WAVDataURL)
	}
	wav, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(info.WAVDataURL, "data:audio/wav;base64,"))
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	if len(wav) != 44+len(pcm) {
		t.Fatalf("wav len=%d want %d", len(wav), 44+len(pcm))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " || string(wav[36:40]) != "data" {
		t.Fatalf("invalid RIFF/WAVE header markers")
	}
	if got := binary.LittleEndian.Uint32(wav[4:8]); got != uint32(36+len(pcm)) {
		t.Fatalf("RIFF chunk size=%d want %d", got, 36+len(pcm))
	}
	if got := binary.LittleEndian.Uint16(wav[20:22]); got != 1 {
		t.Fatalf("audio format=%d want 1 (PCM)", got)
	}
	if got := binary.LittleEndian.Uint16(wav[22:24]); got != 1 {
		t.Fatalf("channels=%d want 1", got)
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 22255 {
		t.Fatalf("sampleRate=%d want 22255", got)
	}
	if got := binary.LittleEndian.Uint16(wav[34:36]); got != 8 {
		t.Fatalf("bitsPerSample=%d want 8", got)
	}
	if got := binary.LittleEndian.Uint32(wav[40:44]); got != uint32(len(pcm)) {
		t.Fatalf("data size=%d want %d", got, len(pcm))
	}
	if !bytes.Equal(wav[44:], pcm) {
		t.Fatalf("PCM bytes mismatch")
	}
}

func TestDecodeSoundFormat2ExtSH16BitStereo(t *testing.T) {
	// 2 frames of 16-bit stereo big-endian samples:
	// Frame 0: L=0x1234, R=0xFF80 (-128)
	// Frame 1: L=0x8001, R=0x7FFF
	pcmBE := []byte{
		0x12, 0x34, 0xFF, 0x80,
		0x80, 0x01, 0x7F, 0xFF,
	}
	wantLE := []byte{
		0x34, 0x12, 0x80, 0xFF,
		0x01, 0x80, 0xFF, 0x7F,
	}
	raw := makeFormat2ExtSH(0xAC440000, 2, 16, 2, pcmBE)
	info, err := DecodeSound(129, "StereoChime", raw)
	if err != nil {
		t.Fatalf("DecodeSound extSH error: %v", err)
	}
	if info.SampleRate != 44100 || info.Channels != 2 || info.BitsPerSample != 16 {
		t.Fatalf("unexpected extSH info: %+v", info)
	}
	wav, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(info.WAVDataURL, "data:audio/wav;base64,"))
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("invalid RIFF/WAVE header")
	}
	if got := binary.LittleEndian.Uint16(wav[22:24]); got != 2 {
		t.Fatalf("channels=%d want 2", got)
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 44100 {
		t.Fatalf("sampleRate=%d want 44100", got)
	}
	if got := binary.LittleEndian.Uint32(wav[28:32]); got != 44100*4 {
		t.Fatalf("byteRate=%d want %d", got, 44100*4)
	}
	if got := binary.LittleEndian.Uint16(wav[32:34]); got != 4 {
		t.Fatalf("blockAlign=%d want 4", got)
	}
	if got := binary.LittleEndian.Uint16(wav[34:36]); got != 16 {
		t.Fatalf("bitsPerSample=%d want 16", got)
	}
	if !bytes.Equal(wav[44:], wantLE) {
		t.Fatalf("16-bit LE conversion mismatch: got %x want %x", wav[44:], wantLE)
	}
}

func TestDecodeSoundCompressedAndCorruptSafety(t *testing.T) {
	// Compressed cmpSH should return a clean Note without erroring.
	cmpRaw := makeFormat1CmpSH(0x56EE8BA3, 1, "ima4")
	info, err := DecodeSound(130, "Compressed", cmpRaw)
	if err != nil {
		t.Fatalf("cmpSH should not error, got: %v", err)
	}
	if info.WAVDataURL != "" || !strings.Contains(info.Note, "ima4") {
		t.Fatalf("unexpected cmpSH info: %+v", info)
	}

	// Corrupt / truncated inputs must never panic and must return an error.
	valid := makeFormat1StdSH(0x56EE8BA3, []byte{128, 129, 130, 131})
	badCases := [][]byte{
		nil,
		{},
		{0x00, 0x01},
		{0x00, 0x03, 0x00, 0x00, 0x00, 0x00}, // unsupported format 3
		{0x00, 0x01, 0xFF, 0xFF, 0x00, 0x00}, // huge modifier count
		{0x00, 0x02, 0x00, 0x00, 0x00, 0x00}, // 0 commands
		{0x00, 0x02, 0x00, 0x00, 0x00, 0x05, 0x80, 0x51}, // truncated commands
	}
	for n := 1; n < len(valid); n++ {
		badCases = append(badCases, valid[:n])
	}
	// Header offset out of bounds
	oob := append([]byte(nil), valid...)
	binary.BigEndian.PutUint32(oob[16:20], 0x00FFFFFF)
	badCases = append(badCases, oob)

	for i, c := range badCases {
		if _, err := DecodeSound(1, "Bad", c); err == nil {
			t.Errorf("bad case %d (len %d): expected error, got nil", i, len(c))
		}
	}

	// Inspect on a fork containing a corrupt snd + valid cmpSH + valid TEXT must succeed cleanly.
	rawFork := buildTestFork(0, []Resource{
		{Type: "snd ", ID: 1, Name: "Corrupt", Data: []byte{0x00, 0x01, 0x00, 0x00}},
		{Type: "snd ", ID: 2, Name: "IMA4", Data: cmpRaw},
		{Type: "TEXT", ID: 128, Name: "ReadMe", Data: []byte("Caf\x8e\rLine 2")},
	})
	f, err := Parse(rawFork)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	insp := Inspect(f)
	if len(insp.Sounds) != 1 || insp.Sounds[0].ID != 2 || insp.Sounds[0].Note == "" {
		t.Fatalf("unexpected Sounds in Inspect: %+v", insp.Sounds)
	}
	if len(insp.Texts) != 1 || insp.Texts[0].Text != "Café\nLine 2" {
		t.Fatalf("unexpected Texts in Inspect: %+v", insp.Texts)
	}
}

func TestDecodeTEXTMacRomanNormalizationAndTruncation(t *testing.T) {
	// MacRoman: 0x8E='é', 0xA8='®', CR and CRLF line endings
	raw := []byte("Caf\x8e\xa8\rSecond line\r\nThird line")
	txt := DecodeTEXT(128, "About", raw, true)
	if txt.Text != "Café®\nSecond line\nThird line" {
		t.Fatalf("decoded text = %q", txt.Text)
	}
	if txt.Length != len(raw) || txt.Truncated || !txt.HasStyl {
		t.Fatalf("unexpected TextInfo: %+v", txt)
	}

	// Truncation beyond MaxTextPreviewBytes
	big := bytes.Repeat([]byte("A\r"), MaxTextPreviewBytes)
	bigTxt := DecodeTEXT(129, "Huge", big, false)
	if !bigTxt.Truncated {
		t.Fatalf("expected Truncated=true for %d-byte TEXT", len(big))
	}
	if bigTxt.Length != len(big) {
		t.Fatalf("Length=%d want %d", bigTxt.Length, len(big))
	}
	if len(bigTxt.Text) != MaxTextPreviewBytes {
		t.Fatalf("preview len=%d want %d", len(bigTxt.Text), MaxTextPreviewBytes)
	}
	if strings.Contains(bigTxt.Text, "\r") {
		t.Fatalf("expected all CR normalized to LF")
	}

	// Verify Inspect links matching 'styl' ID to TEXT.HasStyl
	rawFork := buildTestFork(0, []Resource{
		{Type: "TEXT", ID: 100, Name: "Styled", Data: []byte("Hello\rWorld")},
		{Type: "styl", ID: 100, Data: []byte{0x00, 0x01}},
		{Type: "TEXT", ID: 101, Name: "Plain", Data: []byte("Plain")},
	})
	f, err := Parse(rawFork)
	if err != nil {
		t.Fatal(err)
	}
	insp := Inspect(f)
	if len(insp.Texts) != 2 {
		t.Fatalf("got %d texts, want 2", len(insp.Texts))
	}
	if !insp.Texts[0].HasStyl || insp.Texts[0].ID != 100 {
		t.Fatalf("expected TEXT #100 HasStyl=true, got %+v", insp.Texts[0])
	}
	if insp.Texts[1].HasStyl || insp.Texts[1].ID != 101 {
		t.Fatalf("expected TEXT #101 HasStyl=false, got %+v", insp.Texts[1])
	}
}
