package main

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const apple2DocsTestIndex = "Books/Beneath Apple ProDOS.pdf\n" +
	"Books/Beneath Apple DOS.pdf\n" +
	"Software/Broderbund/Prince of Persia/Manuals/Prince of Persia - Manual.pdf\n" +
	"Software/Broderbund/Prince of Persia/Disk Images/Prince of Persia.2mg\n" +
	"Software/Broderbund/Print Shop/Manuals/Print Shop Companion Manual.pdf\n" +
	"Software/Broderbund/Print Shop/Manuals/Print Shop Manual.pdf\n" +
	"Computers/Apple IIe/Manuals/Apple IIe Reference Manual.pdf\n" +
	"Software/Beagle Bros/BeagleWrite/Manuals/BeagleWrite.txt\n" +
	"readme.txt\n"

type apple2DocsFake struct {
	mu       sync.Mutex
	hits     map[string]int
	agents   []string
	robots   string
	noIndex  bool
	index    string
	requests []string
}

func (f *apple2DocsFake) count(p string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[p]
}

func startApple2DocsFake(t *testing.T, f *apple2DocsFake) *httptest.Server {
	t.Helper()
	f.hits = map[string]int{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits[r.URL.Path]++
		f.agents = append(f.agents, r.Header.Get("User-Agent"))
		f.requests = append(f.requests, r.URL.Path)
		f.mu.Unlock()
		listing := func(links ...string) {
			w.Header().Set("Content-Type", "text/html")
			var b strings.Builder
			b.WriteString(`<html><body><a href="../">../</a>`)
			for _, l := range links {
				b.WriteString(`<a href="` + l + `">` + l + `</a>`)
			}
			b.WriteString("</body></html>")
			_, _ = w.Write([]byte(b.String()))
		}
		switch p := r.URL.Path; p {
		case "/robots.txt":
			if f.robots == "" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(f.robots))
		case "/docs/index.txt":
			if f.noIndex {
				http.NotFound(w, r)
				return
			}
			f.mu.Lock()
			index := f.index
			f.mu.Unlock()
			if index != "" {
				_, _ = w.Write([]byte(index))
			} else {
				_, _ = w.Write([]byte(apple2DocsTestIndex))
			}
		case "/docs/":
			listing("Books/", "Software/", "readme.txt")
		case "/docs/Books/":
			listing("Beneath Apple ProDOS.pdf", "Beneath Apple DOS.pdf")
		case "/docs/Software/":
			listing("Broderbund/")
		case "/docs/Software/Broderbund/":
			listing("Prince of Persia/")
		case "/docs/Software/Broderbund/Prince of Persia/":
			listing("Manuals/")
		case "/docs/Software/Broderbund/Prince of Persia/Manuals/":
			listing("Prince of Persia - Manual.pdf")
		case "/docs/Books/Beneath Apple ProDOS.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("%PDF-1.4 fake manual"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	oldHook := fetchTestHook
	fetchTestHook = func(tr *http.Transport) {
		tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	}
	t.Cleanup(func() { fetchTestHook = oldHook })
	return srv
}

func apple2DocsDaemon(t *testing.T, srv *httptest.Server, enabled bool) *daemon {
	t.Helper()
	d := archiveTestDaemon(t, false, false, "")
	d.cfg.ArchiveApple2DocsEnabled = enabled
	d.cfg.AllowPrivateFetch = true
	d.cfg.ArchiveApple2DocsMirror = srv.URL + "/docs/"
	return d
}

// makeProDOSImage builds a 140K ProDOS-order image with a volume name and files.
func makeProDOSImage(vol string, files []string) []byte {
	img := make([]byte, 143360)
	blk := img[2*512 : 3*512]
	blk[4] = 0xF0 | byte(len(vol))
	copy(blk[5:], vol)
	blk[0x23] = 0x27
	blk[0x24] = 13
	binary.LittleEndian.PutUint16(blk[0x29:], 280)
	for i, name := range files {
		if i >= 12 {
			break
		}
		e := blk[4+0x27*(i+1):]
		e[0] = 0x20 | byte(len(name))
		copy(e[1:], name)
	}
	return img
}

func prodosToDOSOrder(po []byte) []byte {
	dosToPhys := [16]int{0, 13, 11, 9, 7, 5, 3, 1, 14, 12, 10, 8, 6, 4, 2, 15}
	prodosToPhys := [16]int{0, 2, 4, 6, 8, 10, 12, 14, 1, 3, 5, 7, 9, 11, 13, 15}
	out := make([]byte, len(po))
	for tr := 0; tr < 35; tr++ {
		for d := 0; d < 16; d++ {
			phys := dosToPhys[d]
			p := 0
			for i, v := range prodosToPhys {
				if v == phys {
					p = i
				}
			}
			src := (tr*16 + p) * 256
			dst := (tr*16 + d) * 256
			copy(out[dst:dst+256], po[src:src+256])
		}
	}
	return out
}

func TestApple2DocsSearchBrowseDownload(t *testing.T) {
	f := &apple2DocsFake{robots: "User-agent: *\nAllow: /\n"}
	srv := startApple2DocsFake(t, f)
	d := apple2DocsDaemon(t, srv, true)
	h := d.routes()

	w := doArchiveReq(h, "GET", "/api/archive/connectors", "", "", nil)
	if !strings.Contains(w.Body.String(), `"id":"apple2-docs"`) {
		t.Fatalf("connectors list missing apple2-docs: %s", w.Body.String())
	}

	w = doArchiveReq(h, "GET", "/api/archive/apple2-docs/search?q=prince+manual", "", "", nil)
	if w.Code != 200 {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	var sr archiveSearchResult
	if err := json.Unmarshal(w.Body.Bytes(), &sr); err != nil {
		t.Fatal(err)
	}
	if sr.Total != 1 || sr.Results[0].Title != "Prince of Persia - Manual.pdf" || sr.Results[0].Identifier != "Software/Broderbund/Prince of Persia/Manuals" {
		t.Fatalf("unexpected search result: %+v", sr)
	}
	if f.requests[0] != "/robots.txt" {
		t.Fatalf("robots.txt should be checked first, got %v", f.requests)
	}
	// Cached index: a second search makes no new index request.
	doArchiveReq(h, "GET", "/api/archive/apple2-docs/search?q=prodos", "", "", nil)
	if n := f.count("/docs/index.txt"); n != 1 {
		t.Fatalf("index.txt fetched %d times, want 1", n)
	}

	w = doArchiveReq(h, "GET", "/api/archive/apple2-docs/item?id=Books", "", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Books/Beneath Apple ProDOS.pdf") || !strings.Contains(w.Body.String(), "PDF (saved as-is)") {
		t.Fatalf("browse: %d %s", w.Code, w.Body.String())
	}

	w = doArchiveReq(h, "POST", "/api/archive/apple2-docs/download", `{"id":"Books","file":"Books/Beneath Apple ProDOS.pdf","unpack":true}`, "", nil)
	if w.Code != 200 {
		t.Fatalf("download: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "saved as-is") || strings.Contains(w.Body.String(), `"unpack":`) {
		t.Fatalf("PDF should be saved as-is: %s", w.Body.String())
	}
	got, err := os.ReadFile(filepath.Join(d.root, "Beneath Apple ProDOS.pdf"))
	if err != nil || !strings.HasPrefix(string(got), "%PDF") {
		t.Fatalf("downloaded PDF missing or changed: %v", err)
	}
	w = doArchiveReq(h, "GET", "/api/archive/apple2-docs/item?id=../etc", "", "", nil)
	if w.Code != 400 {
		t.Fatalf("dot-dot path: %d", w.Code)
	}
	for _, ua := range f.agents {
		if !strings.HasPrefix(ua, "ResFork/") {
			t.Fatalf("unexpected User-Agent %q", ua)
		}
	}
}

func TestApple2DocsDisabledMakesNoRequests(t *testing.T) {
	f := &apple2DocsFake{}
	srv := startApple2DocsFake(t, f)
	d := apple2DocsDaemon(t, srv, false)
	if err := os.WriteFile(filepath.Join(d.root, "Prince of Persia.po"), makeProDOSImage("PERSIA", nil), 0o644); err != nil {
		t.Fatal(err)
	}
	h := d.routes()
	for _, req := range [][3]string{
		{"GET", "/api/archive/apple2-docs/search?q=prodos", ""},
		{"GET", "/api/archive/apple2-docs/item?id=", ""},
		{"POST", "/api/archive/apple2-docs/download", `{"file":"readme.txt"}`},
		{"GET", "/api/archive/apple2-docs/suggest?path=Prince%20of%20Persia.po", ""},
	} {
		w := doArchiveReq(h, req[0], req[1], req[2], "", nil)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "archive_apple2_docs_enabled") {
			t.Errorf("%s %s disabled: %d %s", req[0], req[1], w.Code, w.Body.String())
		}
	}
	if len(f.requests) != 0 {
		t.Fatalf("disabled connector contacted the mirror: %v", f.requests)
	}
}

func TestApple2DocsRobotsDisallow(t *testing.T) {
	f := &apple2DocsFake{robots: "User-agent: *\nDisallow: /docs/\n"}
	srv := startApple2DocsFake(t, f)
	d := apple2DocsDaemon(t, srv, true)
	w := doArchiveReq(d.routes(), "GET", "/api/archive/apple2-docs/search?q=prodos", "", "", nil)
	if w.Code == 200 || !strings.Contains(w.Body.String(), "robots.txt") {
		t.Fatalf("robots disallow not honored: %d %s", w.Code, w.Body.String())
	}
	if f.count("/docs/index.txt") != 0 {
		t.Fatal("fetched index despite robots.txt disallow")
	}
}

func TestRobotsAllows(t *testing.T) {
	mirror := []byte("# ai list\nUser-agent: GPTBot\nUser-agent: ClaudeBot\nDisallow: /\n\nUser-agent: *\nAllow: /\n")
	if !robotsAllows(mirror, "/Apple%20II%20Documentation%20Project/index.txt") {
		t.Error("mirror robots.txt allows *")
	}
	if robotsAllows([]byte("User-agent: *\nDisallow: /\n"), "/x") {
		t.Error("Disallow / should block")
	}
	if !robotsAllows([]byte("User-agent: *\nDisallow: /\n\nUser-agent: ResFork\nAllow: /\n"), "/x") {
		t.Error("ResFork group should win over *")
	}
	if robotsAllows([]byte("User-agent: *\nDisallow: /private/\nAllow: /private/public/\n"), "/private/secret") {
		t.Error("longest match should disallow")
	}
	if !robotsAllows([]byte("User-agent: *\nDisallow: /*.zip$\n"), "/a.pdf") {
		t.Error("anchored rule should not match pdf")
	}
}

func TestApple2DocsCrawlFallback(t *testing.T) {
	f := &apple2DocsFake{noIndex: true}
	srv := startApple2DocsFake(t, f)
	d := apple2DocsDaemon(t, srv, true)
	w := doArchiveReq(d.routes(), "GET", "/api/archive/apple2-docs/search?q=prince", "", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Prince of Persia - Manual.pdf") {
		t.Fatalf("crawl search: %d %s", w.Code, w.Body.String())
	}
	before := len(f.requests)
	doArchiveReq(d.routes(), "GET", "/api/archive/apple2-docs/search?q=beneath", "", "", nil)
	for _, p := range f.requests[before:] {
		if strings.HasPrefix(p, "/docs/") && p != "/docs/index.txt" {
			t.Fatalf("second search crawled again: %v", f.requests[before:])
		}
	}
}

func TestApple2ManualMatching(t *testing.T) {
	index := parseApple2DocsIndex([]byte(apple2DocsTestIndex))
	got := suggestApple2Manuals(index, []string{"PRINCE.OF.PERSIA", "Prince of Persia"}, 5)
	if len(got) == 0 || got[0].Record.Title != "Prince of Persia - Manual.pdf" {
		t.Fatalf("prince: %+v", got)
	}
	for _, s := range got {
		if strings.Contains(s.Record.Title, "Print Shop") || strings.HasSuffix(s.Record.Title, ".2mg") {
			t.Errorf("unexpected suggestion %+v", s)
		}
	}
	got = suggestApple2Manuals(index, []string{"PRINTSHOP"}, 5)
	if len(got) == 0 || !strings.HasPrefix(got[0].Record.Title, "Print Shop") {
		t.Fatalf("print shop fuzzy: %+v", got)
	}
	if got := suggestApple2Manuals(index, []string{"ZZQXWV"}, 5); len(got) != 0 {
		t.Fatalf("unrelated name matched: %+v", got)
	}
	if got := suggestApple2Manuals(index, []string{"DISK 2"}, 5); len(got) != 0 {
		t.Fatalf("stop-word-only name matched: %+v", got)
	}
}

func TestApple2DocsSuggestEndpoint(t *testing.T) {
	f := &apple2DocsFake{}
	srv := startApple2DocsFake(t, f)
	d := apple2DocsDaemon(t, srv, true)
	po := makeProDOSImage("PRINCE.PERSIA", []string{"PRODOS", "PRINCE"})
	files := map[string][]byte{
		"Prince.po":     po,
		"Prince DO.do":  prodosToDOSOrder(po),
		"Ultima II.dsk": nil,
	}
	for name, data := range files {
		if data == nil {
			continue
		}
		if err := os.WriteFile(filepath.Join(d.root, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mac, err := os.ReadFile("testdata/synth.hfs")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.root, "Mac Disk.dsk"), mac, 0o644); err != nil {
		t.Fatal(err)
	}
	h := d.routes()
	for _, name := range []string{"Prince.po", "Prince%20DO.do"} {
		w := doArchiveReq(h, "GET", "/api/archive/apple2-docs/suggest?path="+name, "", "", nil)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
		var res apple2SuggestResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if !res.Apple2 || res.VolumeName != "PRINCE.PERSIA" {
			t.Fatalf("%s: apple2=%v volume=%q", name, res.Apple2, res.VolumeName)
		}
		if len(res.Suggestions) == 0 || res.Suggestions[0].Record.Title != "Prince of Persia - Manual" || res.Suggestions[0].Record.SourceURL == "" {
			t.Fatalf("%s: suggestions %+v", name, res.Suggestions)
		}
	}
	w := doArchiveReq(h, "GET", "/api/archive/apple2-docs/suggest?path=Mac%20Disk.dsk", "", "", nil)
	var res apple2SuggestResult
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 200 || res.Apple2 || len(res.Suggestions) != 0 {
		t.Fatalf("Mac disk should not be treated as Apple II: %d %s", w.Code, w.Body.String())
	}
	w = doArchiveReq(h, "GET", "/api/archive/apple2-docs/suggest?path=../x.po", "", "", nil)
	if w.Code == 200 {
		t.Fatalf("path escape allowed: %s", w.Body.String())
	}
}

func TestApple2DocsConfig(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "resfork.yaml")
	if err := os.WriteFile(p, []byte("archive_apple2_docs_enabled: true\narchive_apple2_docs_mirror: https://example.org/docs/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := defaultServerConfig()
	if err := loadConfigFile(p, &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.ArchiveApple2DocsEnabled || cfg.ArchiveApple2DocsMirror != "https://example.org/docs/" {
		t.Fatalf("config not loaded: %+v", cfg)
	}
	if defaultServerConfig().ArchiveApple2DocsEnabled {
		t.Fatal("apple2-docs must be off by default")
	}
}
