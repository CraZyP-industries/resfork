package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func p16(v int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(v)) }

func pRect(t, l, b, r int) []byte {
	var o []byte
	for _, v := range []int{t, l, b, r} {
		o = append(o, p16(v)...)
	}
	return o
}

// samplePICTv2 is a 30x20 version 2 picture with a black filled rectangle.
func samplePICTv2() []byte {
	out := append(p16(0), pRect(0, 0, 20, 30)...)
	out = append(out, 0x00, 0x11, 0x02, 0xFF, 0x0C, 0x00)
	out = append(out, make([]byte, 24)...)
	out = append(out, p16(0x0034)...)
	out = append(out, pRect(2, 2, 8, 10)...)
	return append(out, 0x00, 0xFF)
}

// oneResourceFork builds a resource fork holding a single resource.
func oneResourceFork(typ string, id int16, data []byte) []byte {
	dataOff := 256
	payload := append(binary.BigEndian.AppendUint32(nil, uint32(len(data))), data...)
	mapLen := 28 + 2 + 8 + 12
	mapOff := dataOff + len(payload)
	b := make([]byte, mapOff+mapLen)
	binary.BigEndian.PutUint32(b[0:], uint32(dataOff))
	binary.BigEndian.PutUint32(b[4:], uint32(mapOff))
	binary.BigEndian.PutUint32(b[8:], uint32(len(payload)))
	binary.BigEndian.PutUint32(b[12:], uint32(mapLen))
	copy(b[dataOff:], payload)
	m := b[mapOff:]
	binary.BigEndian.PutUint16(m[24:], 28) // type list offset
	binary.BigEndian.PutUint16(m[26:], 50) // name list offset
	binary.BigEndian.PutUint16(m[28:], 0)  // one type
	copy(m[30:], typ)
	binary.BigEndian.PutUint16(m[34:], 0) // one resource
	binary.BigEndian.PutUint16(m[36:], 10)
	binary.BigEndian.PutUint16(m[38:], uint16(id))
	binary.BigEndian.PutUint16(m[40:], 0xFFFF)
	return b
}

func sampleMacPaint() []byte {
	data := make([]byte, 512)
	for y := 0; y < 720; y++ {
		row := make([]byte, 72)
		if y < 10 {
			for i := range row {
				row[i] = 0xFF
			}
		}
		data = append(data, 0x80|byte(72-1)&0x7f) // placeholder replaced below
		data = data[:len(data)-1]
		// repeat runs of 72 equal bytes: -71 encoded as 256-71 = 185
		data = append(data, 185, row[0])
	}
	return data
}

type pictureResp struct {
	HasResourceFork bool `json:"has_resource_fork"`
	Pictures        []struct {
		Kind    string `json:"kind"`
		Source  string `json:"source"`
		ID      int16  `json:"id"`
		Width   int    `json:"width"`
		Height  int    `json:"height"`
		Partial bool   `json:"partial"`
		Note    string `json:"note"`
		DataURL string `json:"data_url"`
	} `json:"pictures"`
}

func TestAPIPicturePreviews(t *testing.T) {
	root := t.TempDir()
	pict := samplePICTv2()
	if err := os.WriteFile(filepath.Join(root, "drawing.pict"), append(make([]byte, 512), pict...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "paint.mac"), sampleMacPaint(), 0o644); err != nil {
		t.Fatal(err)
	}
	res := filepath.Join(root, "WithResource")
	if err := os.WriteFile(res, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := fork.StoreMeta(res, fork.BackendAppleDouble, fork.StyleDotUnderscore, fork.Meta{
		ResourceFork: oneResourceFork("PICT", 128, pict), HasResource: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	rootReal, _ := filepath.EvalSymlinks(root)
	d := &daemon{root: rootReal, cfg: serverConfig{Root: rootReal, Backend: "dotunderscore"}}
	ts := httptest.NewServer(d.routes())
	t.Cleanup(ts.Close)

	get := func(name string) pictureResp {
		resp, err := http.Get(ts.URL + "/api/rsrc?path=" + url.QueryEscape(name))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got pictureResp
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("%s: status %d", name, resp.StatusCode)
		}
		return got
	}

	g := get("drawing.pict")
	if len(g.Pictures) != 1 || g.Pictures[0].Kind != "PICT" || g.Pictures[0].Width != 30 || g.Pictures[0].Height != 20 ||
		!strings.HasPrefix(g.Pictures[0].DataURL, "data:image/png;base64,") || g.Pictures[0].Source != "data+512" {
		t.Fatalf("PICT file preview = %+v", g.Pictures)
	}
	g = get("paint.mac")
	if len(g.Pictures) != 1 || g.Pictures[0].Kind != "MacPaint" || g.Pictures[0].Width != 576 || g.Pictures[0].Height != 720 {
		t.Fatalf("MacPaint preview = %+v", g.Pictures)
	}
	g = get("WithResource")
	if !g.HasResourceFork || len(g.Pictures) != 1 || g.Pictures[0].Source != "resource" || g.Pictures[0].ID != 128 {
		t.Fatalf("PICT resource preview = %+v (has rsrc %v)", g.Pictures, g.HasResourceFork)
	}
	_ = bytes.Equal
}
