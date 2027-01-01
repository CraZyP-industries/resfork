package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func TestInfoMacConnectorSearchBrowseDownload(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/infomac/help/all-files.txt":
			_, _ = w.Write([]byte(";All files\n-r    147800 Feb 23 2000 ./game/3d-brick-bash-14-68k.hqx\n-r    200000 Mar 01 2000 ./app/bbedit-lite-46.hqx\n"))
		case "/infomac/game/00game-abstracts.txt":
			_, _ = w.Write([]byte("#### BINHEX 3d-brick-bash-14-68k.hqx ****\nSubject: 3d Brick Bash! 1.4\n"))
		case "/infomac/game/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><body><a href=\"../\">../</a><a href=\"arc/\">arc/</a><a href=\"3d-brick-bash-14-68k.hqx\">3d-brick-bash-14-68k.hqx</a></body></html>"))
		case "/infomac/game/3d-brick-bash-14-68k.hqx":
			w.Header().Set("Content-Type", "application/mac-binhex40")
			_, _ = w.Write([]byte("(This file must be converted with BinHex 4.0)\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	oldHook := fetchTestHook
	fetchTestHook = func(tr *http.Transport) {
		tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	}
	defer func() { fetchTestHook = oldHook }()

	d := archiveTestDaemon(t, false, false, "")
	d.cfg.AllowPrivateFetch = true
	d.cfg.ArchiveInfoMacMirror = srv.URL + "/infomac/"
	h := d.routes()

	if w := doArchiveReq(h, "GET", "/api/archive/info-mac/search?q=brick", "", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("disabled info-mac: status %d", w.Code)
	}

	d.cfg.ArchiveInfoMacEnabled = true

	w := doArchiveReq(h, "GET", "/api/archive/info-mac/search?q=brick", "", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("search: status %d: %s", w.Code, w.Body.String())
	}
	var sres archiveSearchResult
	if err := json.Unmarshal(w.Body.Bytes(), &sres); err != nil || len(sres.Results) != 1 || sres.Results[0].Identifier != "game" {
		t.Fatalf("unexpected search result: %+v %v", sres, err)
	}

	w = doArchiveReq(h, "GET", "/api/archive/info-mac/search?q=game:brick", "", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "3d Brick Bash! 1.4") {
		t.Fatalf("abstracts search: status %d: %s", w.Code, w.Body.String())
	}

	w = doArchiveReq(h, "GET", "/api/archive/info-mac/item?id=game", "", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("browse: status %d: %s", w.Code, w.Body.String())
	}
	var ires archiveItemResult
	if err := json.Unmarshal(w.Body.Bytes(), &ires); err != nil || len(ires.Files) != 2 || !ires.Files[0].IsDir {
		t.Fatalf("unexpected browse result: %+v %v", ires, err)
	}

	w = doArchiveReq(h, "POST", "/api/archive/info-mac/download", "{\"id\":\"game\",\"file\":\"game/3d-brick-bash-14-68k.hqx\"}", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("download: status %d: %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(d.root, "3d-brick-bash-14-68k.hqx")); err != nil {
		t.Fatalf("downloaded file missing: %v", err)
	}
}

func TestAsimovConnectorSearchBrowseDownloadAndKeepSHK(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/asimov/site_index.txt":
			_, _ = w.Write([]byte("./images/games/action/ae/ae1.dsk\n./images/utility/shrink.shk\n"))
		case "/asimov/images/utility/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><body><a href=\"shrink.shk\">shrink.shk</a></body></html>"))
		case "/asimov/images/utility/shrink.shk":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("NuFile\x00shrinkit-payload"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	oldHook := fetchTestHook
	fetchTestHook = func(tr *http.Transport) {
		tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	}
	defer func() { fetchTestHook = oldHook }()

	d := archiveTestDaemon(t, false, false, "")
	d.cfg.AllowPrivateFetch = true
	d.cfg.ArchiveAsimovMirror = srv.URL + "/asimov/"
	d.cfg.ArchiveAsimovEnabled = true
	h := d.routes()

	w := doArchiveReq(h, "GET", "/api/archive/asimov/search?q=ae1", "", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "images/games/action/ae") {
		t.Fatalf("asimov search: %d %s", w.Code, w.Body.String())
	}

	w = doArchiveReq(h, "GET", "/api/archive/asimov/item?id=images/utility", "", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ShrinkIt") {
		t.Fatalf("asimov item: %d %s", w.Code, w.Body.String())
	}

	w = doArchiveReq(h, "POST", "/api/archive/asimov/download", "{\"id\":\"images/utility\",\"file\":\"images/utility/shrink.shk\",\"unpack\":true}", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "kept as-is") {
		t.Fatalf("asimov download .shk: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(d.root, "shrink.shk")); err != nil {
		t.Fatalf("shrink.shk missing: %v", err)
	}
}

func TestHotlineConnectorFolderDownloadAPI(t *testing.T) {
	var baseLn, xferLn net.Listener
	var basePort int
	for p := 26500; p < 26600; p += 2 {
		l1, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", itoaTest(p)))
		if err != nil {
			continue
		}
		l2, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", itoaTest(p+1)))
		if err != nil {
			_ = l1.Close()
			continue
		}
		baseLn, xferLn, basePort = l1, l2, p
		break
	}
	if baseLn == nil {
		t.Fatal("could not allocate consecutive ports")
	}
	defer baseLn.Close()
	defer xferLn.Close()

	buildFILP := func(typ, cre, name string, data, rsrc []byte) []byte {
		var info bytes.Buffer
		info.WriteString("AMAC" + typ + cre)
		info.Write(make([]byte, 4+4+32+8+8+2))
		var nl [2]byte
		binary.BigEndian.PutUint16(nl[:], uint16(len(name)))
		info.Write(nl[:])
		info.WriteString(name)
		info.Write([]byte{0, 0})
		var out bytes.Buffer
		out.WriteString("FILP")
		out.Write([]byte{0, 1})
		out.Write(make([]byte, 16))
		out.Write([]byte{0, 3})
		wf := func(k string, b []byte) {
			out.WriteString(k)
			out.Write(make([]byte, 8))
			var sz [4]byte
			binary.BigEndian.PutUint32(sz[:], uint32(len(b)))
			out.Write(sz[:])
			out.Write(b)
		}
		wf("INFO", info.Bytes())
		wf("DATA", data)
		wf("MACR", rsrc)
		return out.Bytes()
	}
	filp := buildFILP("APPL", "MPNT", "Paint", []byte("paint-data"), []byte("paint-rsrc"))

	go func() {
		for {
			xc, err := xferLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var h [16]byte
				if _, err := io.ReadFull(c, h[:]); err == nil {
					_, _ = c.Write(filp)
				}
			}(xc)
		}
	}()

	writeTran := func(w io.Writer, id uint32, fields [][2][]byte) {
		var body bytes.Buffer
		var cnt [2]byte
		binary.BigEndian.PutUint16(cnt[:], uint16(len(fields)))
		body.Write(cnt[:])
		for _, f := range fields {
			body.Write(f[0])
			var sz [2]byte
			binary.BigEndian.PutUint16(sz[:], uint16(len(f[1])))
			body.Write(sz[:])
			body.Write(f[1])
		}
		var hdr [20]byte
		hdr[1] = 1
		binary.BigEndian.PutUint32(hdr[4:8], id)
		binary.BigEndian.PutUint32(hdr[12:16], uint32(body.Len()))
		binary.BigEndian.PutUint32(hdr[16:20], uint32(body.Len()))
		_, _ = w.Write(hdr[:])
		_, _ = w.Write(body.Bytes())
	}
	mkEntry := func(typ, cre, name string, sz uint32) []byte {
		var b bytes.Buffer
		b.WriteString(typ + cre)
		var s [4]byte
		binary.BigEndian.PutUint32(s[:], sz)
		b.Write(s[:])
		b.Write(make([]byte, 6))
		var nl [2]byte
		binary.BigEndian.PutUint16(nl[:], uint16(len(name)))
		b.Write(nl[:])
		b.WriteString(name)
		return b.Bytes()
	}

	go func() {
		for {
			conn, err := baseLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var hello [12]byte
				if _, err := io.ReadFull(c, hello[:]); err != nil {
					return
				}
				_, _ = c.Write([]byte{'T', 'R', 'T', 'P', 0, 0, 0, 0})
				for {
					var hdr [20]byte
					if _, err := io.ReadFull(c, hdr[:]); err != nil {
						return
					}
					typ := binary.BigEndian.Uint16(hdr[2:4])
					id := binary.BigEndian.Uint32(hdr[4:8])
					dsz := binary.BigEndian.Uint32(hdr[16:20])
					payload := make([]byte, dsz)
					if dsz > 0 {
						if _, err := io.ReadFull(c, payload); err != nil {
							return
						}
					}
					switch typ {
					case 107:
						writeTran(c, id, [][2][]byte{{{0, 160}, {0, 185}}, {{0, 162}, []byte("RetroHL")}})
					case 121:
						writeTran(c, id, nil)
					case 200:
						if len(payload) <= 2 {
							writeTran(c, id, [][2][]byte{{{0, 200}, mkEntry("fldr", "\x00\x00\x00\x00", "Pack", 1)}})
						} else {
							writeTran(c, id, [][2][]byte{{{0, 200}, mkEntry("APPL", "MPNT", "Paint", 10)}})
						}
					case 202:
						writeTran(c, id, [][2][]byte{{{0, 107}, {0, 0, 0, 7}}})
					}
				}
			}(conn)
		}
	}()

	addr := net.JoinHostPort("127.0.0.1", itoaTest(basePort))
	d := archiveTestDaemon(t, false, false, "")
	d.cfg.Backend = fork.BackendAppleDouble
	d.cfg.AllowPrivateFetch = true
	d.cfg.ArchiveHotlineEnabled = true
	d.cfg.ArchiveHotlineServers = "Retro=" + addr
	h := d.routes()

	w := doArchiveReq(h, "GET", "/api/archive/hotline/search?q=Retro", "", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), addr) {
		t.Fatalf("hotline search: %d %s", w.Code, w.Body.String())
	}

	w = doArchiveReq(h, "GET", "/api/archive/hotline/item?id="+addr, "", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\"Pack\"") {
		t.Fatalf("hotline item: %d %s", w.Code, w.Body.String())
	}

	w = doArchiveReq(h, "POST", "/api/archive/hotline/download", "{\"id\":\""+addr+"\",\"file\":\"Pack\",\"backend\":\"appledouble\"}", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\"is_folder\":true") {
		t.Fatalf("hotline folder download: %d %s", w.Code, w.Body.String())
	}
	obj, err := fork.Load(filepath.Join(d.root, "Pack", "Paint"))
	if err != nil {
		t.Fatalf("load downloaded hotline file: %v", err)
	}
	if string(obj.Meta.FinderInfo.Type()) != "APPL" || string(obj.Meta.FinderInfo.Creator()) != "MPNT" || string(obj.Meta.ResourceFork) != "paint-rsrc" {
		t.Fatalf("forks/meta mismatch: %+v", obj.Meta)
	}
}

func itoaTest(n int) string {
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
