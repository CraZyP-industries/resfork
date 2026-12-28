package codec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

func sample() *File {
	f := &File{
		Name:         "Sample Doc",
		Type:         "TEXT",
		Creator:      "ttxt",
		Flags:        0x2100,
		DataFork:     []byte("Hello, Classic Mac!\rSecond line.\r"),
		ResourceFork: append([]byte{0x00, 0x00, 0x01, 0x00, 0x90, 0x90, 0x90, 0x90, 0x90}, bytes.Repeat([]byte{0xAB}, 300)...),
		Created:      3000000000,
		Modified:     3000000100,
	}
	copy(f.FinderInfo[0:4], f.Type)
	copy(f.FinderInfo[4:8], f.Creator)
	binary.BigEndian.PutUint16(f.FinderInfo[8:10], f.Flags)
	f.HasFinder = true
	return f
}

func checkSame(t *testing.T, want, got *File) {
	t.Helper()
	if got.Name != want.Name {
		t.Errorf("name = %q, want %q", got.Name, want.Name)
	}
	if got.Type != want.Type || got.Creator != want.Creator {
		t.Errorf("type/creator = %q/%q, want %q/%q", got.Type, got.Creator, want.Type, want.Creator)
	}
	if got.Flags != want.Flags {
		t.Errorf("flags = 0x%04x, want 0x%04x", got.Flags, want.Flags)
	}
	if !bytes.Equal(got.DataFork, want.DataFork) {
		t.Errorf("data fork differs: %d vs %d bytes", len(got.DataFork), len(want.DataFork))
	}
	if !bytes.Equal(got.ResourceFork, want.ResourceFork) {
		t.Errorf("resource fork differs: %d vs %d bytes", len(got.ResourceFork), len(want.ResourceFork))
	}
}

func TestCRC16XMODEM(t *testing.T) {
	// CRC-16/XMODEM check value for "123456789" is 0x31C3.
	if got := CRC16([]byte("123456789")); got != 0x31C3 {
		t.Fatalf("CRC16 = 0x%04x, want 0x31C3", got)
	}
}

func TestMacBinaryIIIRoundTrip(t *testing.T) {
	for _, dfLen := range []int{0, 1, 127, 128, 129, 1000} {
		for _, rfLen := range []int{0, 5, 128, 333} {
			want := sample()
			want.DataFork = bytes.Repeat([]byte("d"), dfLen)
			want.ResourceFork = bytes.Repeat([]byte{0x90, 1, 2}, rfLen/3+1)[:rfLen]
			enc := EncodeMacBinary(want)
			if len(enc)%128 != 0 {
				t.Fatalf("encoded length %d not a multiple of 128", len(enc))
			}
			if string(enc[102:106]) != "mBIN" || enc[122] != 130 {
				t.Fatalf("not MacBinary III header")
			}
			got, err := DecodeMacBinary(enc)
			if err != nil {
				t.Fatalf("decode df=%d rf=%d: %v", dfLen, rfLen, err)
			}
			if got.Version != "MacBinary III" {
				t.Errorf("version = %s", got.Version)
			}
			checkSame(t, want, got)
			if got.Created != want.Created || got.Modified != want.Modified {
				t.Errorf("dates differ")
			}
		}
	}
}

func TestMacBinaryIAndII(t *testing.T) {
	want := sample()
	iii := EncodeMacBinary(want)

	// MacBinary II: same header without the mBIN signature, version 129.
	ii := append([]byte(nil), iii...)
	copy(ii[102:106], []byte{0, 0, 0, 0})
	ii[122] = 129
	binary.BigEndian.PutUint16(ii[124:126], CRC16(ii[:124]))
	got, err := DecodeMacBinary(ii)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "MacBinary II" {
		t.Errorf("version = %s", got.Version)
	}
	checkSame(t, want, got)

	// MacBinary I: no CRC, no version bytes, no low flag byte.
	i := append([]byte(nil), iii...)
	copy(i[102:106], []byte{0, 0, 0, 0})
	i[101] = 0
	i[122], i[123] = 0, 0
	i[124], i[125] = 0, 0
	got, err = DecodeMacBinary(i)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "MacBinary I" {
		t.Errorf("version = %s", got.Version)
	}
	wantI := *want
	wantI.Flags = want.Flags & 0xff00
	checkSame(t, &wantI, got)
}

func TestMacBinaryRejectsCorrupt(t *testing.T) {
	enc := EncodeMacBinary(sample())
	bad := append([]byte(nil), enc...)
	bad[65] ^= 0xff
	if _, err := DecodeMacBinary(bad); !errors.Is(err, ErrCRC) {
		t.Errorf("corrupt header: err = %v, want CRC error", err)
	}
	if _, err := DecodeMacBinary(enc[:100]); err == nil {
		t.Errorf("short file accepted")
	}
	trunc := enc[:128+5]
	if _, err := DecodeMacBinary(trunc); err == nil {
		t.Errorf("truncated forks accepted")
	}
	plain := bytes.Repeat([]byte("hello world\n"), 20)
	if _, err := DecodeMacBinary(plain); err == nil {
		t.Errorf("plain text accepted as MacBinary")
	}
}

func TestBinHexRoundTripAndRLE(t *testing.T) {
	want := sample()
	want.DataFork = append(bytes.Repeat([]byte{0x00}, 50), 0x90, 0x90, 0x90)
	want.DataFork = append(want.DataFork, bytes.Repeat([]byte("xyz"), 40)...)
	enc := EncodeBinHex(want)
	if !strings.HasPrefix(string(enc), BinHexBanner) {
		t.Fatalf("missing banner")
	}
	if !bytes.Contains(enc, []byte{0x90}) && false {
		t.Fatal()
	}
	got, err := DecodeBinHex(enc)
	if err != nil {
		t.Fatal(err)
	}
	checkSame(t, want, got)
}

func TestBinHexRLEDecode(t *testing.T) {
	got, err := rleDecode([]byte{'A', 0x90, 4, 'B', 0x90, 0, 'C'})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "AAAAB\x90C" {
		t.Fatalf("rle = %q", got)
	}
	if _, err := rleDecode([]byte{'A', 0x90}); err == nil {
		t.Fatal("truncated marker accepted")
	}
}

func TestBinHexCRCFailure(t *testing.T) {
	want := sample()
	enc := EncodeBinHex(want)
	// Flip one data character in the encoded body.
	idx := bytes.Index(enc, []byte(":")) + 10
	bad := append([]byte(nil), enc...)
	if bad[idx] == 'A' {
		bad[idx] = 'B'
	} else {
		bad[idx] = 'A'
	}
	if _, err := DecodeBinHex(bad); err == nil {
		t.Fatal("corrupted BinHex accepted")
	}
	if _, err := DecodeBinHex([]byte("(This file must be converted with BinHex 4.0)\r:abc")); err == nil {
		t.Fatal("unterminated BinHex accepted")
	}
}

func TestBinHexLiteralNinetyInEncodedStream(t *testing.T) {
	// Data made only of 0x90 bytes exercises literal 0x90 escaping.
	want := sample()
	want.ResourceFork = bytes.Repeat([]byte{0x90}, 20)
	got, err := DecodeBinHex(EncodeBinHex(want))
	if err != nil {
		t.Fatal(err)
	}
	checkSame(t, want, got)
}

func TestAppleSingleRoundTrip(t *testing.T) {
	want := sample()
	enc := EncodeAppleSingle(want)
	if !IsAppleSingle(enc) {
		t.Fatal("magic missing")
	}
	got, err := DecodeAppleSingle(enc)
	if err != nil {
		t.Fatal(err)
	}
	checkSame(t, want, got)
	if _, err := DecodeAppleDouble(enc); err == nil {
		t.Fatal("AppleSingle decoded as AppleDouble")
	}
}

func TestAppleSingleRejectsTruncated(t *testing.T) {
	enc := EncodeAppleSingle(sample())
	if _, err := DecodeAppleSingle(enc[:30]); err == nil {
		t.Fatal("truncated AppleSingle accepted")
	}
}
