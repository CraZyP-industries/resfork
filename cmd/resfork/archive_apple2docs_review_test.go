package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func apple2ReviewFixture(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *url.URL, *archiveRuntime, serverConfig) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	oldHook := fetchTestHook
	fetchTestHook = func(tr *http.Transport) {
		tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	}
	t.Cleanup(func() { fetchTestHook = oldHook })
	cfg := defaultServerConfig()
	cfg.ArchiveApple2DocsEnabled = true
	cfg.ArchiveApple2DocsMirror = srv.URL + "/Apple%20II%20Documentation%20Project/"
	base, err := apple2DocsMirrorBase(cfg)
	if err != nil {
		t.Fatal(err)
	}
	rt := newArchiveRuntime(archiveSettings{ConnectorID: connectorApple2Docs, Enabled: true, AllowPrivate: true, MinSpacing: 2 * time.Second})
	// Advance a fake clock instead of waiting for request spacing.
	var mu sync.Mutex
	now := time.Now()
	rt.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	rt.sleep = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
		return ctx.Err()
	}
	return srv, base, rt, cfg
}

func TestRobotsNormalizedPaths(t *testing.T) {
	cases := []struct {
		name   string
		robots string
		path   string
		want   bool
	}{
		{"literal spaces", "User-agent: *\nDisallow: /Apple II Documentation Project/Private/\n", "/Apple%20II%20Documentation%20Project/Private/a.pdf", false},
		{"encoded spaces", "User-agent: *\nDisallow: /Apple%20II/Private/\n", "/Apple II/Private/a.pdf", false},
		{"public sibling", "User-agent: *\nDisallow: /Apple II/Private/\n", "/Apple%20II/Public/a.pdf", true},
		{"lowercase encoding", "User-agent: *\nDisallow: /Café/\n", "/Caf%c3%a9/a.pdf", false},
		{"encoded unreserved", "User-agent: *\nDisallow: /%70rivate/\n", "/private/a.pdf", false},
		{"equivalent rules prefer allow", "User-agent: *\nDisallow: /A B/\nAllow: /A%20B/\n", "/A%20B/a.pdf", true},
		{"longer encoded rule", "User-agent: *\nAllow: /A B/\nDisallow: /A%20B/Private/\n", "/A B/Private/a.pdf", false},
		{"wildcard and anchor", "User-agent: *\nDisallow: /A B/*.pdf$\n", "/A%20B/Manual.pdf", false},
		{"anchor mismatch", "User-agent: *\nDisallow: /A B/*.pdf$\n", "/A%20B/Manual.pdf.txt", true},
		{"encoded wildcard is literal", "User-agent: *\nDisallow: /a%2A.pdf$\n", "/abc.pdf", true},
		{"encoded wildcard matches literal", "User-agent: *\nDisallow: /a%2A.pdf$\n", "/a*.pdf", false},
		{"BOM", "\ufeffUser-agent: *\nDisallow: /private/\n", "/private/a.pdf", false},
		{"versioned agent", "User-agent: *\nAllow: /\n\nUser-agent: RESFORK/1.0\nDisallow: /private/\n", "/private/a.pdf", false},
		{"agent followed by details", "User-agent: *\nAllow: /\n\nUser-agent: ResFork (+https://example.org)\nDisallow: /private/\n", "/private/a.pdf", false},
		{"different agent", "User-agent: *\nAllow: /\n\nUser-agent: ResForkBot\nDisallow: /private/\n", "/private/a.pdf", true},
		{"merged equivalent agents", "User-agent: ResFork\nDisallow: /one/\n\nUser-agent: resfork/2.0\nDisallow: /private/\n", "/private/a.pdf", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := robotsAllows([]byte(c.robots), c.path); got != c.want {
				t.Errorf("robotsAllows(%q) = %v, want %v", c.path, got, c.want)
			}
		})
	}
}

func TestApple2DocsRobotsSpacesBeforeDownload(t *testing.T) {
	var files atomic.Int32
	_, _, rt, cfg := apple2ReviewFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "\ufeffUser-agent: ResFork/1.0\nDisallow: /Apple II Documentation Project/Private Manuals/\n")
			return
		}
		files.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "manual")
	})
	ctx := context.Background()
	c := apple2DocsConnector{}
	_, err := c.download(ctx, rt, cfg, archiveDownloadOptions{File: "Private Manuals/a.txt", Dir: t.TempDir()})
	if !errors.Is(err, errArchiveUnavailable) {
		t.Fatalf("download error = %v, want robots refusal", err)
	}
	if _, err := c.item(ctx, rt, cfg, "Private Manuals", false); !errors.Is(err, errArchiveUnavailable) {
		t.Fatalf("browse error = %v, want robots refusal", err)
	}
	if files.Load() != 0 {
		t.Fatalf("made %d requests to disallowed paths", files.Load())
	}
	if _, err := c.download(ctx, rt, cfg, archiveDownloadOptions{File: "Public/a.txt", Dir: t.TempDir()}); err != nil {
		t.Fatalf("allowed download: %v", err)
	}
}

func TestApple2DocsDownloadHoldsRequestSlot(t *testing.T) {
	const root = "/Apple II Documentation Project/"
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	var mu sync.Mutex
	hits := map[string]int{}
	// Release blocked handlers before the server cleanup waits for them.
	defer unblock()
	_, base, rt, cfg := apple2ReviewFixture(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
		case root + "first.txt":
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "first part\n")
			w.(http.Flusher).Flush()
			close(started)
			<-release
			fmt.Fprint(w, "second part\n")
		case root + "missing.txt":
			http.NotFound(w, r)
		default:
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "manual")
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := apple2DocsConnector{}
	dir := t.TempDir()
	if err := checkApple2DocsRobots(ctx, rt, base, "first.txt", false); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	rt.cachePut(rt.connID()+"|"+rt.accountKey()+"|cached", []byte("cached"), time.Hour)
	rt.mu.Unlock()

	first := make(chan error, 1)
	go func() {
		_, err := c.download(ctx, rt, cfg, archiveDownloadOptions{File: "first.txt", Dir: dir})
		first <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first download did not start")
	}

	second := make(chan error, 1)
	listing := make(chan error, 1)
	go func() {
		_, err := c.download(ctx, rt, cfg, archiveDownloadOptions{File: "second.txt", Dir: dir})
		second <- err
	}()
	go func() {
		_, err := rt.getBytes(ctx, joinMirrorURL(base, "Books", true), "dir|Books", apple2DocsTTL, "text/html", sameHTTPSHost(base))
		listing <- err
	}()

	// Cached data and runtime bookkeeping remain available during the transfer.
	cached, err := rt.getBytes(ctx, joinMirrorURL(base, "cached", false), "cached", time.Hour, "", sameHTTPSHost(base))
	if err != nil || string(cached.Body) != "cached" {
		t.Fatalf("cached read: %q, %v", cached.Body, err)
	}
	cancelCtx, cancelWait := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancelWait()
	_, err = c.download(cancelCtx, rt, cfg, archiveDownloadOptions{File: "canceled.txt", Dir: dir})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting download cancellation = %v", err)
	}
	mu.Lock()
	for _, p := range []string{"second.txt", "Books/", "canceled.txt"} {
		if hits[root+p] != 0 {
			t.Errorf("%s started before the first transfer finished", p)
		}
	}
	mu.Unlock()

	unblock()
	for name, ch := range map[string]chan error{"first": first, "second": second, "listing": listing} {
		select {
		case err := <-ch:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-ctx.Done():
			t.Fatalf("%s did not finish", name)
		}
	}
	// A failed download must release the slot; its status callback also needs rt.mu.
	if _, err := c.download(ctx, rt, cfg, archiveDownloadOptions{File: "missing.txt", Dir: dir}); err == nil {
		t.Fatal("missing download succeeded")
	}
	if _, err := c.download(ctx, rt, cfg, archiveDownloadOptions{File: "after.txt", Dir: dir}); err != nil {
		t.Fatalf("download after failure: %v", err)
	}
}

func TestApple2DocsCrawlChecksEachFolder(t *testing.T) {
	f := &apple2DocsFake{
		noIndex: true,
		robots:  "User-agent: *\nDisallow: /docs/Software/\nDisallow: /docs/Private Books/\n",
	}
	srv := startApple2DocsFake(t, f)
	cfg := defaultServerConfig()
	cfg.ArchiveApple2DocsMirror = srv.URL + "/docs/"
	base, err := apple2DocsMirrorBase(cfg)
	if err != nil {
		t.Fatal(err)
	}
	rt := newArchiveRuntime(archiveSettings{ConnectorID: connectorApple2Docs, Enabled: true, AllowPrivate: true})
	rt.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	// A previously cached folder must not leak into a crawl after being disallowed.
	rt.mu.Lock()
	rt.cachePut(rt.connID()+"|"+rt.accountKey()+"|dir|Software", []byte("<a href=\"Hidden.pdf\">Hidden</a>"), time.Hour)
	rt.mu.Unlock()
	files, _, err := apple2DocsIndex(context.Background(), rt, base)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"readme.txt", "Books/Beneath Apple DOS.pdf", "Books/Beneath Apple ProDOS.pdf"}
	if !reflect.DeepEqual(files, want) {
		t.Errorf("files = %v, want %v", files, want)
	}
	if f.count("/docs/Software/") != 0 || f.count("/docs/Software/Broderbund/") != 0 {
		t.Errorf("disallowed folders were fetched: %v", f.requests)
	}
	if f.count("/robots.txt") != 1 {
		t.Errorf("robots.txt fetched %d times, want 1", f.count("/robots.txt"))
	}
}

func TestApple2DocsCrawlFailsClosedWhenRobotsUnavailable(t *testing.T) {
	const root = "/Apple II Documentation Project/"
	var robots, children atomic.Int32
	_, base, rt, _ := apple2ReviewFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			if robots.Add(1) == 1 {
				w.Header().Set("Cache-Control", "no-store")
				fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			} else {
				w.WriteHeader(http.StatusInternalServerError)
			}
		case root:
			fmt.Fprint(w, "<a href=\"Private%20Books/\">Private</a>")
		default:
			children.Add(1)
			fmt.Fprint(w, "<a href=\"manual.pdf\">manual</a>")
		}
	})
	_, _, err := crawlApple2Docs(context.Background(), rt, base)
	if err == nil {
		t.Fatal("crawl should fail when robots.txt cannot be checked")
	}
	if children.Load() != 0 {
		t.Fatal("crawl fetched a child folder without checking robots.txt")
	}
}

func TestApple2DocsCrawlSkipsDisallowedFolderWithSpaces(t *testing.T) {
	const root = "/Apple II Documentation Project/"
	var private atomic.Int32
	_, base, rt, _ := apple2ReviewFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /Apple II Documentation Project/Private Books/\n")
		case root:
			fmt.Fprint(w, "<a href=\"Private%20Books/\">Private</a><a href=\"Public/\">Public</a>")
		case root + "Public/":
			fmt.Fprint(w, "<a href=\"manual.pdf\">manual</a>")
		case root + "index.txt":
			http.NotFound(w, r)
		default:
			private.Add(1)
			fmt.Fprint(w, "<a href=\"private.pdf\">private</a>")
		}
	})
	files, _, err := apple2DocsIndex(context.Background(), rt, base)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(files, []string{"Public/manual.pdf"}) || private.Load() != 0 {
		t.Fatalf("files = %v, private requests = %d", files, private.Load())
	}
}

func TestApple2DocsMirrorCredentialsAndRedirectPorts(t *testing.T) {
	cfg := defaultServerConfig()
	for _, raw := range []string{
		"https://user:secret@example.org/docs/",
		"https://user@example.org/docs/",
		"https://@example.org/docs/",
	} {
		cfg.ArchiveApple2DocsMirror = raw
		_, err := apple2DocsMirrorBase(cfg)
		if !errors.Is(err, errArchiveBadInput) {
			t.Errorf("mirror with user info was not rejected: %v", err)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("error exposed credentials: %v", err)
		}
	}
	parse := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	cfg.ArchiveApple2DocsMirror = "https://example.org:8443/docs/"
	if _, err := apple2DocsMirrorBase(cfg); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		base, target string
		want         bool
	}{
		{"https://example.org/", "https://EXAMPLE.org/a", true},
		{"https://example.org/", "https://example.org:443/a", true},
		{"https://example.org:443/", "https://example.org/a", true},
		{"https://example.org/", "https://example.org:8443/a", false},
		{"https://example.org:8443/", "https://example.org:8443/a", true},
		{"https://example.org:8443/", "https://example.org/a", false},
		{"https://example.org/", "https://other.example/a", false},
		{"https://example.org/", "http://example.org/a", false},
	}
	for _, c := range cases {
		if got := sameHTTPSHost(parse(c.base))(parse(c.target)); got != c.want {
			t.Errorf("sameHTTPSHost(%s)(%s) = %v, want %v", c.base, c.target, got, c.want)
		}
	}
}

func TestIsDOS33(t *testing.T) {
	const off = 17 * 16 * 256
	makeImage := func(sector byte) []byte {
		img := make([]byte, 143360)
		img[off+1] = 17
		img[off+2] = sector
		img[off+0x27] = 122
		img[off+0x34] = 35
		return img
	}
	for _, sector := range []byte{15, 13} {
		if !isDOS33(makeImage(sector)) {
			t.Errorf("valid VTOC with catalog sector %d not recognized", sector)
		}
	}
	valid := makeImage(15)
	for name, img := range map[string][]byte{
		"nil":        nil,
		"empty":      {},
		"truncated":  valid[:off+255],
		"zeros":      make([]byte, 143360),
		"ProDOS":     makeProDOSImage("TEST", nil),
		"bad sector": makeImage(14),
	} {
		if isDOS33(img) {
			t.Errorf("%s recognized as DOS 3.3", name)
		}
	}
	if !isDOS33(valid[:off+256]) {
		t.Error("image ending exactly after the VTOC should be recognized")
	}
	for _, field := range []int{1, 0x27, 0x34} {
		img := makeImage(15)
		img[off+field] = 0
		if isDOS33(img) {
			t.Errorf("invalid VTOC field %#x recognized", field)
		}
	}
}

func TestApple2DocsPartialCrawlCache(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	_, base, rt, _ := apple2ReviewFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
		default:
			http.NotFound(w, r)
		}
	})
	// Serve the directory listings from cache so the cap can be tested without
	// making thousands of network requests.
	rt.mu.Lock()
	var root strings.Builder
	for i := 0; i < apple2DocsMaxCrawlDirs; i++ {
		fmt.Fprintf(&root, "<a href=\"d%d/\">d</a>", i)
	}
	put := func(key, body string) {
		rt.cachePut(rt.connID()+"|"+rt.accountKey()+"|"+key, []byte(body), time.Hour)
	}
	put("dir|", root.String())
	for i := 0; i < apple2DocsMaxCrawlDirs; i++ {
		put(fmt.Sprintf("dir|d%d", i), "<a href=\"manual.pdf\">manual</a>")
	}
	rt.mu.Unlock()

	now := rt.now()
	rt.now = func() time.Time { return now }
	rt.sleep = func(ctx context.Context, d time.Duration) error {
		now = now.Add(d)
		return ctx.Err()
	}
	files, cached, err := apple2DocsIndex(context.Background(), rt, base)
	if err != nil {
		t.Fatal(err)
	}
	if cached || len(files) != apple2DocsMaxCrawlDirs-1 {
		t.Fatalf("files = %d, cached = %v", len(files), cached)
	}
	if !strings.Contains(logs.String(), "partial list") {
		t.Errorf("partial crawl was not logged: %s", logs.String())
	}
	if _, ok := rt.cachedBytes("crawl-index"); !ok {
		t.Fatal("partial crawl should be cached briefly")
	}
	now = now.Add(apple2DocsPartialTTL + time.Second)
	if _, ok := rt.cachedBytes("crawl-index"); ok {
		t.Fatal("partial crawl remained cached after its short TTL")
	}
}
