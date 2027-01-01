package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const diskwareTestRoot = "/Apple II Diskware/"

type diskwareFake struct {
	mu        sync.Mutex
	requests  []string
	agents    []string
	robots    string
	index     *string
	active    int
	maxActive int
	status    map[string]int
	redirect  map[string]string
	files     map[string][]byte
	block     chan struct{}
	started   chan struct{}
	onRequest func(string)
}

func (f *diskwareFake) count(p string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r == p {
			n++
		}
	}
	return n
}

func (f *diskwareFake) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

type diskwareClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *diskwareClock) get() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}
func (c *diskwareClock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}
func (c *diskwareClock) attach(rt *archiveRuntime) {
	rt.now = c.get
	rt.sleep = func(ctx context.Context, d time.Duration) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.add(d)
		return nil
	}
}

type diskwareFixture struct {
	f     *diskwareFake
	srv   *httptest.Server
	d     *daemon
	rt    *archiveRuntime
	clock *diskwareClock
}

func newDiskwareFixture(t *testing.T, enabled bool) *diskwareFixture {
	t.Helper()
	f := &diskwareFake{
		robots:   "User-agent: GPTBot\nDisallow: /\n\nUser-agent: *\nAllow: /\n",
		files:    map[string][]byte{},
		status:   map[string]int{},
		redirect: map[string]string{},
	}
	f.files["DOS/System Master.dsk"] = prodosToDOSOrder(makeProDOSImage("PRINCE.PERSIA", []string{"PRODOS", "PRINCE"}))
	f.files["DOS/Prince.po"] = makeProDOSImage("PRINCE.PERSIA", []string{"PRODOS"})
	f.files["DOS/Archive.shk"] = append([]byte("NuFile"), make([]byte, 64)...)
	f.files["DOS/Flux.woz"] = append([]byte("WOZ2"), make([]byte, 60)...)

	po := makeProDOSImage("PRINCE.PERSIA", nil)
	two := make([]byte, 64+len(po))
	copy(two, "2IMG")
	binary.LittleEndian.PutUint16(two[12:14], 1)
	binary.LittleEndian.PutUint32(two[24:28], 64)
	binary.LittleEndian.PutUint32(two[28:32], uint32(len(po)))
	copy(two[64:], po)
	f.files["DOS/Wrapped.2mg"] = two
	f.files["Pascal/Apple Pascal: 680-0003.dsk"] = []byte("pascal fixture")
	f.files["Private/Secret.dsk"] = []byte("private fixture")

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.URL.Path)
		f.agents = append(f.agents, r.Header.Get("User-Agent"))
		f.active++
		if f.active > f.maxActive {
			f.maxActive = f.active
		}
		status := f.status[r.URL.Path]
		redirect := f.redirect[r.URL.Path]
		robots := f.robots
		index := f.index
		block, started := f.block, f.started
		onRequest := f.onRequest
		f.mu.Unlock()
		defer func() {
			f.mu.Lock()
			f.active--
			f.mu.Unlock()
		}()
		if onRequest != nil {
			onRequest(r.URL.Path)
		}
		if status != 0 {
			if status == http.StatusTooManyRequests {
				w.Header().Set("Retry-After", "120")
			}
			w.WriteHeader(status)
			return
		}
		if redirect != "" {
			http.Redirect(w, r, redirect, http.StatusFound)
			return
		}
		missing := func() {
			http.Redirect(w, r, "/?404="+url.QueryEscape(filepath.Base(r.URL.Path)), http.StatusFound)
		}
		listing := func(links ...string) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body><nav><a href=\"/\">Home</a><a href=\"../\">Parent</a></nav><table>")
			for _, l := range links {
				dir := strings.HasSuffix(l, "/")
				u := (&url.URL{Path: strings.TrimSuffix(l, "/")}).EscapedPath()
				if dir {
					u += "/"
				}
				fmt.Fprintf(w, "<tr><td><a  href=\"%s\" >%s</a></td></tr>", u, l)
			}
			fmt.Fprint(w, "<a href=\"https://example.org/External.dsk\">External</a></table></body></html>")
		}

		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, robots)
			return
		}
		if r.URL.Path == "/docs/index.txt" {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, apple2DocsTestIndex)
			return
		}
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body>Missing page</body></html>")
			return
		}
		if !strings.HasPrefix(r.URL.Path, diskwareTestRoot) {
			missing()
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, diskwareTestRoot)
		switch rel {
		case "":
			listing("DOS/", "Pascal/", "Private/")
			return
		case "index.txt":
			if index != nil {
				w.Header().Set("Content-Type", "text/plain")
				fmt.Fprint(w, *index)
				return
			}
			missing()
			return
		case "DOS/", "Pascal/", "Private/":
			var links []string
			for p := range f.files {
				if strings.HasPrefix(p, rel) {
					links = append(links, strings.TrimPrefix(p, rel))
				}
			}
			listing(links...)
			return
		}
		if data, ok := f.files[rel]; ok {
			w.Header().Set("Content-Type", "application/octet-stream")
			if block != nil {
				w.Write(data[:1])
				w.(http.Flusher).Flush()
				close(started)
				<-block
				w.Write(data[1:])
				return
			}
			w.Write(data)
			return
		}
		missing()
	}))
	t.Cleanup(srv.Close)
	oldHook := fetchTestHook
	fetchTestHook = func(tr *http.Transport) {
		tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	}
	t.Cleanup(func() { fetchTestHook = oldHook })

	d := archiveTestDaemon(t, false, false, "")
	d.cfg.ArchiveApple2DiskwareEnabled = enabled
	d.cfg.ArchiveApple2DiskwareMirror = srv.URL + "/Apple%20II%20Diskware/"
	d.cfg.AllowPrivateFetch = true
	rt, err := d.archiveRuntimeForConnector(apple2DiskwareConnector{}, false)
	if err != nil {
		t.Fatal(err)
	}
	clock := &diskwareClock{now: time.Now()}
	clock.attach(rt)
	return &diskwareFixture{f: f, srv: srv, d: d, rt: rt, clock: clock}
}

func (x *diskwareFixture) req(t *testing.T, method, p, body string, want int) []byte {
	t.Helper()
	w := doArchiveReq(x.d.routes(), method, p, body, "", nil)
	if w.Code != want {
		t.Fatalf("%s %s: got %d, want %d: %s", method, p, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}

func diskwareDownloadBody(file string, unpack bool) string {
	dir := filepath.ToSlash(filepath.Dir(file))
	b, _ := json.Marshal(map[string]any{"id": dir, "file": file, "unpack": unpack})
	return string(b)
}

func TestApple2DiskwareDisabledAndConfig(t *testing.T) {
	x := newDiskwareFixture(t, false)
	if defaultServerConfig().ArchiveApple2DiskwareEnabled {
		t.Fatal("Apple II Diskware must be off by default")
	}
	list := x.req(t, "GET", "/api/archive/connectors", "", 200)
	var connectors struct {
		Connectors []struct {
			ID      string        `json:"id"`
			Enabled bool          `json:"enabled"`
			Caps    connectorCaps `json:"caps"`
		} `json:"connectors"`
	}
	if err := json.Unmarshal(list, &connectors); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range connectors.Connectors {
		if c.ID == connectorApple2Diskware {
			found = true
			if c.Enabled || !c.Caps.Browse || !c.Caps.Search {
				t.Errorf("unexpected connector info: %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("connector list is missing Apple II Diskware")
	}
	for _, r := range [][3]string{
		{"GET", "/api/archive/apple2-diskware/item?id=", ""},
		{"GET", "/api/archive/apple2-diskware/search?q=dos", ""},
		{"POST", "/api/archive/apple2-diskware/download", diskwareDownloadBody("DOS/Prince.po", false)},
	} {
		b := x.req(t, r[0], r[1], r[2], http.StatusForbidden)
		if !bytes.Contains(b, []byte("archive_apple2_diskware_enabled")) {
			t.Errorf("disabled response: %s", b)
		}
	}
	if x.f.total() != 0 {
		t.Fatal("disabled connector contacted the mirror")
	}

	p := filepath.Join(t.TempDir(), "resfork.yaml")
	cfgText := "archive_apple2_diskware_enabled: true\narchive_apple2_diskware_mirror: https://example.org/disks/\n"
	if err := os.WriteFile(p, []byte(cfgText), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := defaultServerConfig()
	if err := loadConfigFile(p, &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.ArchiveApple2DiskwareEnabled || cfg.ArchiveApple2DiskwareMirror != "https://example.org/disks/" || cfg.ArchiveApple2DocsEnabled {
		t.Fatal("Diskware configuration was not loaded independently")
	}
	for _, bad := range []string{"http://example.org/disks/", "https://user:secret@example.org/disks/", "https://example.org/disks/?x=1", "https://example.org/disks/#x"} {
		cfg.ArchiveApple2DiskwareMirror = bad
		if _, err := apple2DiskwareMirrorBase(cfg); !errors.Is(err, errArchiveBadInput) {
			t.Errorf("mirror %q: error %v", bad, err)
		}
	}
	base, err := apple2DiskwareMirrorBase(defaultServerConfig())
	if err != nil || base.String() != defaultApple2DiskwareMirror {
		t.Fatalf("default mirror: %v %v", base, err)
	}
}

func TestApple2DiskwareBrowseSearchDownload(t *testing.T) {
	x := newDiskwareFixture(t, true)
	var top archiveItemResult
	if err := json.Unmarshal(x.req(t, "GET", "/api/archive/apple2-diskware/item?id=", "", 200), &top); err != nil {
		t.Fatal(err)
	}
	if len(top.Files) != 3 || !top.Files[0].IsDir || top.Files[0].Name != "DOS" {
		t.Fatalf("top level: %+v", top.Files)
	}
	if x.f.requests[0] != "/robots.txt" {
		t.Fatalf("first request should be robots.txt: %v", x.f.requests)
	}
	var folder archiveItemResult
	b := x.req(t, "GET", "/api/archive/apple2-diskware/item?id=Pascal", "", 200)
	if err := json.Unmarshal(b, &folder); err != nil {
		t.Fatal(err)
	}
	if len(folder.Files) != 1 || !strings.Contains(folder.Files[0].URL, "/Apple%20II%20Diskware/Pascal/Apple%20Pascal") || strings.Contains(folder.Files[0].URL, "%2520") {
		t.Fatalf("folder URL: %s", b)
	}

	var sr archiveSearchResult
	b = x.req(t, "GET", "/api/archive/apple2-diskware/search?q=PASCAL+680", "", 200)
	if err := json.Unmarshal(b, &sr); err != nil {
		t.Fatal(err)
	}
	if sr.Total != 1 || sr.Results[0].Identifier != "Pascal" || sr.Results[0].MediaType != "software" || sr.Cached {
		t.Fatalf("search: %s", b)
	}
	if x.f.count("/") != 0 {
		t.Fatal("followed the mirror's missing-index redirect")
	}
	before := x.f.total()
	b = x.req(t, "GET", "/api/archive/apple2-diskware/search?q=", "", 200)
	if err := json.Unmarshal(b, &sr); err != nil {
		t.Fatal(err)
	}
	if sr.Total != int64(len(x.f.files)) || !sr.Cached || x.f.total() != before {
		t.Fatalf("cached search: %s; requests before %d after %d", b, before, x.f.total())
	}
	x.req(t, "GET", "/api/archive/apple2-diskware/item?id=", "", 200)
	if x.f.total() != before {
		t.Fatal("cached browse contacted the mirror")
	}

	x.clock.add(23 * time.Hour)
	b = x.req(t, "GET", "/api/archive/apple2-diskware/search?q=prince", "", 200)
	if !bytes.Contains(b, []byte(`"cached":true`)) {
		t.Fatalf("cache expired before 24 hours: %s", b)
	}

	for _, name := range []string{"DOS/System Master.dsk", "DOS/Prince.po", "DOS/Wrapped.2mg", "DOS/Flux.woz", "DOS/Archive.shk"} {
		var out map[string]any
		b := x.req(t, "POST", "/api/archive/apple2-diskware/download", diskwareDownloadBody(name, true), 200)
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		local := filepath.Base(name)
		got, err := os.ReadFile(filepath.Join(x.d.root, local))
		if err != nil || !bytes.Equal(got, x.f.files[name]) {
			t.Fatalf("%s was not saved as-is: %v", name, err)
		}
		if _, ok := out["unpack"]; ok {
			t.Errorf("%s was unpacked", name)
		}
		if _, ok := out["manuals_url"]; ok {
			t.Errorf("manual link returned while apple2-docs is off")
		}
		info, err := inspectApple2Disk(filepath.Join(x.d.root, local))
		if err != nil || !info.Apple2 {
			t.Errorf("%s not recognized as an Apple II image: %+v %v", name, info, err)
		}
		x.req(t, "GET", "/api/inspect?path="+url.QueryEscape(local), "", 200)
	}
	x.req(t, "POST", "/api/archive/apple2-diskware/download", diskwareDownloadBody("DOS/Prince.po", false), http.StatusConflict)
	x.req(t, "GET", "/api/archive/apple2-diskware/item?id="+url.QueryEscape("../etc"), "", 400)
	x.req(t, "POST", "/api/archive/apple2-diskware/download", `{"file":"../escape.dsk"}`, 400)
	x.req(t, "POST", "/api/archive/apple2-diskware/download", `{"file":"DOS/missing.dsk"}`, 404)

	x.clock.add(2 * time.Hour)
	b = x.req(t, "GET", "/api/archive/apple2-diskware/search?q=prince", "", 200)
	if bytes.Contains(b, []byte(`"cached":true`)) || x.f.count(diskwareTestRoot+"index.txt") != 2 {
		t.Fatalf("search cache did not expire after 24 hours: %s", b)
	}
	for _, ua := range x.f.agents {
		if !strings.HasPrefix(ua, "ResFork/") {
			t.Errorf("unexpected User-Agent %q", ua)
		}
	}
	if x.f.maxActive != 1 {
		t.Errorf("maximum concurrent requests = %d", x.f.maxActive)
	}
}

func TestApple2DiskwareIndexAndManuals(t *testing.T) {
	x := newDiskwareFixture(t, true)
	index := "\ufeffDOS/Prince.po\nDOS/Flux.woz\n../escape.dsk\n"
	x.f.index = &index
	c := apple2DiskwareConnector{}
	ctx := context.Background()
	sr, err := c.search(ctx, x.rt, x.d.cfg, archiveSearchOptions{})
	if err != nil || sr.Total != 2 {
		t.Fatalf("index search: %+v %v", sr, err)
	}
	sr, err = c.search(ctx, x.rt, x.d.cfg, archiveSearchOptions{})
	if err != nil || !sr.Cached || x.f.count(diskwareTestRoot+"index.txt") != 1 || x.f.count(diskwareTestRoot) != 0 {
		t.Fatalf("index cache: %+v %v; requests %v", sr, err, x.f.requests)
	}

	x.d.cfg.ArchiveApple2DocsEnabled = true
	x.d.cfg.ArchiveApple2DocsMirror = x.srv.URL + "/docs/"
	docsRT, err := x.d.archiveRuntimeForConnector(apple2DocsConnector{}, false)
	if err != nil {
		t.Fatal(err)
	}
	x.clock.attach(docsRT)

	var out map[string]any
	b := x.req(t, "POST", "/api/archive/apple2-diskware/download", `{"id":"DOS","file":"Prince.po"}`, 200)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	link, _ := out["manuals_url"].(string)
	if link == "" {
		t.Fatalf("missing manuals link: %s", b)
	}
	var suggestions apple2SuggestResult
	b = x.req(t, "GET", link, "", 200)
	if err := json.Unmarshal(b, &suggestions); err != nil || len(suggestions.Suggestions) == 0 {
		t.Fatalf("manual suggestions: %s %v", b, err)
	}
}

func TestApple2DiskwareRobotsAndRedirects(t *testing.T) {
	x := newDiskwareFixture(t, true)
	x.f.robots = "\ufeffUser-agent: ResFork/1.0\nDisallow: /Apple II Diskware/Private/\nDisallow: /Apple II Diskware/DOS/Flux.woz\n\nUser-agent: *\nAllow: /\n"
	c := apple2DiskwareConnector{}
	ctx := context.Background()
	sr, err := c.search(ctx, x.rt, x.d.cfg, archiveSearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if x.f.count(diskwareTestRoot+"Private/") != 0 {
		t.Fatal("crawled a folder disallowed by robots.txt")
	}
	for _, h := range sr.Results {
		if h.Identifier == "Private" || h.Title == "Flux.woz" {
			t.Errorf("disallowed search result: %+v", h)
		}
	}
	if _, err := c.item(ctx, x.rt, x.d.cfg, "Private", false); !errors.Is(err, errArchiveUnavailable) {
		t.Errorf("disallowed browse: %v", err)
	}
	dir := t.TempDir()
	if _, err := c.download(ctx, x.rt, x.d.cfg, archiveDownloadOptions{File: "DOS/Flux.woz", Dir: dir}); !errors.Is(err, errArchiveUnavailable) {
		t.Errorf("disallowed download: %v", err)
	}

	for _, target := range []string{
		"https://example.org/Apple%20II%20Diskware/DOS/Prince.po",
		"/docs/index.txt",
		"/Apple%20II%20Diskware/DOS/Flux.woz",
	} {
		x.f.mu.Lock()
		x.f.redirect[diskwareTestRoot+"DOS/Redirect.dsk"] = target
		x.f.mu.Unlock()
		if _, err := c.download(ctx, x.rt, x.d.cfg, archiveDownloadOptions{File: "DOS/Redirect.dsk", Dir: dir}); err == nil {
			t.Errorf("followed unsafe redirect to %s", target)
		}
	}
	if x.f.count(diskwareTestRoot+"DOS/Flux.woz") != 0 || x.f.count("/docs/index.txt") != 0 {
		t.Fatal("redirect reached a disallowed target")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed downloads left files: %v %v", entries, err)
	}

	x.f.mu.Lock()
	x.f.redirect[diskwareTestRoot+"Moved/"] = "/Apple%20II%20Diskware/Pascal/"
	x.f.mu.Unlock()
	if item, err := c.item(ctx, x.rt, x.d.cfg, "Moved", false); err != nil || len(item.Files) != 1 {
		t.Errorf("allowed redirect: %+v %v", item, err)
	}
}

func TestApple2DiskwareBackoff(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusForbidden} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			x := newDiskwareFixture(t, true)
			x.f.status[diskwareTestRoot] = status
			c := apple2DiskwareConnector{}
			if _, err := c.item(context.Background(), x.rt, x.d.cfg, "", false); !errors.Is(err, errArchivePaused) {
				t.Fatalf("status %d: %v", status, err)
			}
			before := x.f.total()
			if _, err := c.item(context.Background(), x.rt, x.d.cfg, "DOS", false); !errors.Is(err, errArchivePaused) {
				t.Fatalf("paused request: %v", err)
			}
			if x.f.total() != before {
				t.Fatal("contacted mirror during backoff")
			}
		})
	}
}

func TestApple2DiskwareDownloadHoldsSlot(t *testing.T) {
	x := newDiskwareFixture(t, true)
	c := apple2DiskwareConnector{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	x.d.cfg.ArchiveApple2DocsEnabled = true
	x.d.cfg.ArchiveApple2DocsMirror = x.srv.URL + "/docs/"
	docsRT, err := x.d.archiveRuntimeForConnector(apple2DocsConnector{}, false)
	if err != nil {
		t.Fatal(err)
	}
	docsBase, _ := apple2DocsMirrorBase(x.d.cfg)
	x.clock.attach(docsRT)

	if _, err := c.item(ctx, x.rt, x.d.cfg, "", false); err != nil {
		t.Fatal(err)
	}
	start := x.clock.get()
	if _, err := c.item(ctx, x.rt, x.d.cfg, "DOS", false); err != nil {
		t.Fatal(err)
	}
	if got := x.clock.get().Sub(start); got < 2*time.Second {
		t.Fatalf("request spacing = %v, want at least 2s", got)
	}

	x.f.mu.Lock()
	block := make(chan struct{})
	started := make(chan struct{})
	x.f.block = block
	x.f.started = started
	x.f.mu.Unlock()
	var once sync.Once
	unblock := func() { once.Do(func() { close(block) }) }
	defer unblock()

	dir := t.TempDir()
	first := make(chan error, 1)
	go func() {
		_, err := c.download(ctx, x.rt, x.d.cfg, archiveDownloadOptions{File: "DOS/Prince.po", Dir: dir})
		first <- err
	}()
	select {
	case <-started:
	case err := <-first:
		t.Fatalf("download ended early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	// Cached listings remain available during a transfer.
	if item, err := c.item(ctx, x.rt, x.d.cfg, "DOS", false); err != nil || !item.Cached {
		t.Fatalf("cached item during download: %+v %v", item, err)
	}

	listed := make(chan error, 1)
	go func() {
		_, err := c.item(ctx, x.rt, x.d.cfg, "Pascal", false)
		listed <- err
	}()
	docs := make(chan error, 1)
	go func() {
		docs <- checkApple2DocsRobots(ctx, docsRT, docsBase, "", true)
	}()
	select {
	case err := <-listed:
		t.Fatalf("listing finished during download: %v", err)
	case err := <-docs:
		t.Fatalf("documentation request finished during download: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if x.f.count(diskwareTestRoot+"Pascal/") != 0 {
		t.Fatal("listing overlapped the download")
	}

	// Simulate a long transfer; the following request must wait after it ends.
	x.clock.add(5 * time.Second)
	x.f.mu.Lock()
	x.f.block = nil
	x.f.mu.Unlock()
	unblock()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-listed; err != nil {
		t.Fatal(err)
	}
	if err := <-docs; err != nil {
		t.Fatal(err)
	}
	if x.f.maxActive != 1 {
		t.Fatalf("maximum concurrent requests = %d", x.f.maxActive)
	}

	// A failed download releases the slot too.
	if _, err := c.download(ctx, x.rt, x.d.cfg, archiveDownloadOptions{File: "DOS/missing.dsk", Dir: dir}); err == nil {
		t.Fatal("missing download succeeded")
	}
	if _, err := c.item(ctx, x.rt, x.d.cfg, "Private", false); err != nil {
		t.Fatalf("request after failed download: %v", err)
	}
}

func TestApple2DiskwareDiskCacheRetention(t *testing.T) {
	x := newDiskwareFixture(t, true)
	if _, err := (apple2DiskwareConnector{}).item(context.Background(), x.rt, x.d.cfg, "", false); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(x.d.cfg.ArchiveCacheDir, "cache")
	entries, err := os.ReadDir(cache)
	if err != nil {
		t.Fatal(err)
	}
	old := x.clock.get()
	found := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "apple2-diskware-") {
			found++
			if err := os.Chtimes(filepath.Join(cache, e.Name()), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	if found == 0 {
		t.Fatal("no Diskware cache files")
	}
	x.clock.add(12 * time.Hour)
	rt := newArchiveRuntime(x.rt.settings)
	x.clock.attach(rt)
	rt.mu.Lock()
	rt.pruneDiskLocked(cache)
	rt.mu.Unlock()
	before := x.f.total()
	item, err := (apple2DiskwareConnector{}).item(context.Background(), rt, x.d.cfg, "", false)
	if err != nil || !item.Cached || x.f.total() != before {
		t.Fatalf("disk cache after 12 hours: %+v %v", item, err)
	}
}
