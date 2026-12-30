package main

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var fakeFileBody = []byte("Classic Mac software bytes\r")

func sumMD5(b []byte) string  { s := md5.Sum(b); return hex.EncodeToString(s[:]) }
func sumSHA1(b []byte) string { s := sha1.Sum(b); return hex.EncodeToString(s[:]) }

type fakeIA struct {
	mu       sync.Mutex
	counts   map[string]int
	ua       []string
	auth     []string
	queries  []string
	throttle int // status to return for API calls, 0 = normal
	retry    string
}

func (f *fakeIA) count(k string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[k]
}

func (f *fakeIA) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.counts {
		n += c
	}
	return n
}

func itemJSON(id string, meta map[string]any, files []map[string]any) string {
	meta["identifier"] = id
	b, _ := json.Marshal(map[string]any{"metadata": meta, "files": files})
	return string(b)
}

func startFakeIA(t *testing.T) *fakeIA {
	t.Helper()
	f := &fakeIA{counts: map[string]int{}}
	good := fakeFileBody
	newFakeArchive(t, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.counts[r.URL.Path]++
		f.ua = append(f.ua, r.Header.Get("User-Agent"))
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		throttle, retry := f.throttle, f.retry
		f.mu.Unlock()
		p := r.URL.Path
		if throttle != 0 && (p == "/advancedsearch.php" || strings.HasPrefix(p, "/metadata/")) {
			if retry != "" {
				w.Header().Set("Retry-After", retry)
			}
			w.WriteHeader(throttle)
			return
		}
		switch {
		case p == "/advancedsearch.php":
			f.mu.Lock()
			f.queries = append(f.queries, r.URL.Query().Get("q"))
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"response":{"numFound":2,"start":0,"docs":[{"identifier":"mac_Paint_2","title":"MacPaint","creator":"Bill Atkinson","year":1985,"mediatype":"software","downloads":12},{"identifier":"other-item","title":["Other"],"creator":["A","B"],"mediatype":"software"}]}}`)
		case p == "/metadata/mac_Paint_2":
			fmt.Fprint(w, itemJSON("mac_Paint_2", map[string]any{"title": "MacPaint", "mediatype": "software", "creator": "Bill Atkinson"}, []map[string]any{
				{"name": "Paint_2.dsk", "source": "original", "format": "Unknown", "size": fmt.Sprint(len(good)), "md5": sumMD5(good), "sha1": sumSHA1(good)},
				{"name": "bad.sit", "source": "original", "size": "5", "md5": sumMD5([]byte("other")), "sha1": sumSHA1([]byte("other"))},
				{"name": "page.bin", "source": "original", "size": "20"},
				{"name": "big.img", "source": "original", "size": "999999999999"},
				{"name": "mac_Paint_2_meta.xml", "source": "original", "format": "Metadata"},
				{"name": "thumb_thumb.jpg", "source": "derivative", "format": "JPEG Thumb"},
			}))
		case p == "/metadata/dark-item":
			fmt.Fprint(w, `{"is_dark":true,"metadata":{"identifier":"dark-item","title":"Dark"},"files":[{"name":"a.sit","source":"original","size":"3"}]}`)
		case p == "/metadata/locked-item":
			fmt.Fprint(w, itemJSON("locked-item", map[string]any{"title": "Locked", "access-restricted-item": "true"}, []map[string]any{
				{"name": "locked.sit", "source": "original", "size": fmt.Sprint(len(good)), "private": "true", "md5": sumMD5(good)},
			}))
		case p == "/metadata/nodl-item":
			fmt.Fprint(w, itemJSON("nodl-item", map[string]any{"title": "No DL", "collection": []string{"nodownload"}}, []map[string]any{
				{"name": "x.sit", "source": "original", "size": "3"},
			}))
		case strings.HasPrefix(p, "/metadata/"):
			fmt.Fprint(w, `{}`)
		case p == "/download/mac_Paint_2/Paint_2.dsk":
			http.Redirect(w, r, "https://dn700000.ca.archive.org/0/items/mac_Paint_2/Paint_2.dsk", http.StatusFound)
		case p == "/0/items/mac_Paint_2/Paint_2.dsk":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(good)
		case p == "/download/mac_Paint_2/bad.sit":
			w.Write([]byte("wrong"))
		case p == "/download/mac_Paint_2/page.bin":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<!DOCTYPE html><html><body>login</body></html>")
		case p == "/download/mac_Paint_2/big.img":
			w.Write([]byte("x"))
		case p == "/download/locked-item/locked.sit":
			if r.Header.Get("Authorization") != testIAHeader {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Write(good)
		default:
			http.NotFound(w, r)
		}
	})
	return f
}

func testRuntime(t *testing.T, enabled bool) *archiveRuntime {
	t.Helper()
	rt := newArchiveRuntime(archiveSettings{Enabled: enabled, CacheDir: t.TempDir()})
	rt.sleep = func(context.Context, time.Duration) error { return nil }
	return rt
}

func TestArchiveSearchDisabledMakesNoRequests(t *testing.T) {
	f := startFakeIA(t)
	rt := testRuntime(t, false)
	if _, err := archiveSearch(context.Background(), rt, archiveSearchOptions{Query: "macpaint"}); err != errConnectorDisabled {
		t.Fatalf("search err = %v", err)
	}
	if _, err := archiveItem(context.Background(), rt, "mac_Paint_2", false); err != errConnectorDisabled {
		t.Fatalf("item err = %v", err)
	}
	if _, err := archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: "mac_Paint_2", File: "Paint_2.dsk", Dir: t.TempDir()}); err != errConnectorDisabled {
		t.Fatalf("download err = %v", err)
	}
	if f.total() != 0 {
		t.Fatalf("disabled connector made %d requests", f.total())
	}
}

func TestArchiveSearchAndCache(t *testing.T) {
	f := startFakeIA(t)
	rt := testRuntime(t, true)
	res, err := archiveSearch(context.Background(), rt, archiveSearchOptions{Query: "macpaint"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 2 || len(res.Results) != 2 || res.Results[0].ItemURL != "https://archive.org/details/mac_Paint_2" {
		t.Fatalf("unexpected result %+v", res)
	}
	if res.Results[0].Year != "1985" || res.Results[1].Creator != "A, B" || res.Results[1].Title != "Other" {
		t.Fatalf("flexible fields: %+v", res.Results)
	}
	if f.queries[0] != `"macpaint" AND mediatype:software` {
		t.Fatalf("query = %q", f.queries[0])
	}
	if !strings.HasPrefix(f.ua[0], "ResFork/") || !strings.Contains(f.ua[0], "archive-integration") {
		t.Fatalf("user agent = %q", f.ua[0])
	}
	res2, err := archiveSearch(context.Background(), rt, archiveSearchOptions{Query: "macpaint"})
	if err != nil || !res2.Cached || f.count("/advancedsearch.php") != 1 {
		t.Fatalf("cache miss: err=%v cached=%v count=%d", err, res2.Cached, f.count("/advancedsearch.php"))
	}
	// A new runtime with the same cache dir reads the disk cache.
	rt2 := newArchiveRuntime(archiveSettings{Enabled: true, CacheDir: rt.settings.CacheDir})
	res3, err := archiveSearch(context.Background(), rt2, archiveSearchOptions{Query: "macpaint"})
	if err != nil || !res3.Cached || f.count("/advancedsearch.php") != 1 {
		t.Fatalf("disk cache miss: err=%v cached=%v count=%d", err, res3.Cached, f.count("/advancedsearch.php"))
	}
	if _, err := archiveSearch(context.Background(), rt, archiveSearchOptions{Query: "macpaint", AllMedia: true}); err != nil {
		t.Fatal(err)
	}
	if f.queries[len(f.queries)-1] != `"macpaint"` {
		t.Fatalf("all-media query = %q", f.queries[len(f.queries)-1])
	}
	for _, o := range []archiveSearchOptions{{Query: ""}, {Query: "x", Rows: 500}, {Query: "x", Page: 1000, Rows: 100}} {
		if _, err := archiveSearch(context.Background(), rt, o); err == nil {
			t.Fatalf("expected input error for %+v", o)
		}
	}
}

func TestArchiveItemListing(t *testing.T) {
	startFakeIA(t)
	rt := testRuntime(t, true)
	res, err := archiveItem(context.Background(), rt, "mac_Paint_2", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Access != "open" || len(res.Files) != 4 || res.HiddenFiles != 2 || res.ItemURL != "https://archive.org/details/mac_Paint_2" {
		t.Fatalf("listing %+v", res)
	}
	all, err := archiveItem(context.Background(), rt, "mac_Paint_2", true)
	if err != nil || len(all.Files) != 6 || !all.Cached {
		t.Fatalf("show derived %+v err=%v", all, err)
	}
	if _, err := archiveItem(context.Background(), rt, "missing-item", false); err != errArchiveNotFound {
		t.Fatalf("missing err = %v", err)
	}
	if _, err := archiveItem(context.Background(), rt, "../etc", false); err == nil {
		t.Fatal("expected invalid identifier error")
	}

	dark, err := archiveItem(context.Background(), rt, "dark-item", false)
	if err != nil || dark.Access != "dark" || dark.Files[0].Available {
		t.Fatalf("dark %+v err=%v", dark, err)
	}
	locked, err := archiveItem(context.Background(), rt, "locked-item", false)
	if err != nil || locked.Access != "restricted" || locked.Files[0].Available || locked.Files[0].Status != "restricted" {
		t.Fatalf("restricted %+v err=%v", locked, err)
	}
	nodl, err := archiveItem(context.Background(), rt, "nodl-item", false)
	if err != nil || nodl.Access != "nodownload" || nodl.Files[0].Available {
		t.Fatalf("nodownload %+v err=%v", nodl, err)
	}
}

func TestArchiveDownload(t *testing.T) {
	f := startFakeIA(t)
	rt := testRuntime(t, true)
	dir := t.TempDir()
	res, err := archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: "mac_Paint_2", File: "Paint_2.dsk", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Verified || res.ItemURL != "https://archive.org/details/mac_Paint_2" || res.Name != "Paint_2.dsk" {
		t.Fatalf("download %+v", res)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "Paint_2.dsk"))
	if string(got) != string(fakeFileBody) {
		t.Fatalf("content %q", got)
	}
	for _, ua := range f.ua {
		if !strings.Contains(ua, "archive-integration") {
			t.Fatalf("download user agent %q", ua)
		}
	}
	// No silent overwrite.
	if _, err := archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: "mac_Paint_2", File: "Paint_2.dsk", Dir: dir}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("overwrite err = %v", err)
	}
	// Bad checksum is rejected and nothing is saved.
	if _, err := archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: "mac_Paint_2", File: "bad.sit", Dir: dir}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("checksum err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.sit")); err == nil {
		t.Fatal("bad checksum file was saved")
	}
	// HTML page instead of a file.
	if _, err := archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: "mac_Paint_2", File: "page.bin", Dir: dir}); err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("html err = %v", err)
	}
	// Known size over the limit is refused before downloading.
	before := f.count("/download/mac_Paint_2/big.img")
	if _, err := archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: "mac_Paint_2", File: "big.img", Dir: dir, MaxBytes: 1 << 20}); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("size err = %v", err)
	}
	if f.count("/download/mac_Paint_2/big.img") != before {
		t.Fatal("oversized file was requested")
	}
	// Dark, nodownload and restricted without credentials.
	for _, c := range []struct{ id, file, want string }{{
		"dark-item", "a.sit", "dark"}, {"nodl-item", "x.sit", "not downloadable"}, {"locked-item", "locked.sit", "access-restricted"}} {
		if _, err := archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: c.id, File: c.file, Dir: dir}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s err = %v", c.id, err)
		}
	}
	if f.count("/download/locked-item/locked.sit") != 0 {
		t.Fatal("restricted file was requested without credentials")
	}
	// Restricted with credentials.
	creds, err := makeArchiveCredentials(archiveSecretData{AccessKey: testIAAccess, SecretKey: testIASecret}, "test")
	if err != nil {
		t.Fatal(err)
	}
	rt.settings.Creds = creds
	res, err = archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: "locked-item", File: "locked.sit", Dir: dir})
	if err != nil || !res.Verified {
		t.Fatalf("restricted download err=%v res=%+v", err, res)
	}
	// Unknown file.
	if _, err := archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: "mac_Paint_2", File: "nope", Dir: dir}); err == nil {
		t.Fatal("expected missing file error")
	}
	if _, err := archiveDownload(context.Background(), rt, archiveDownloadOptions{Identifier: "mac_Paint_2", File: "../../etc/passwd", Dir: dir}); err == nil {
		t.Fatal("expected traversal error")
	}
}

func TestArchiveBackoffPersists(t *testing.T) {
	f := startFakeIA(t)
	f.throttle, f.retry = http.StatusTooManyRequests, "120"
	rt := testRuntime(t, true)
	_, err := archiveSearch(context.Background(), rt, archiveSearchOptions{Query: "macpaint"})
	if err == nil || !strings.Contains(err.Error(), "slow down") {
		t.Fatalf("429 err = %v", err)
	}
	n := f.total()
	if _, err := archiveSearch(context.Background(), rt, archiveSearchOptions{Query: "other"}); err == nil || !strings.Contains(err.Error(), "slow down") {
		t.Fatalf("paused err = %v", err)
	}
	if f.total() != n {
		t.Fatal("request sent during pause")
	}
	// Pause survives a restart.
	rt2 := newArchiveRuntime(archiveSettings{Enabled: true, CacheDir: rt.settings.CacheDir})
	if _, err := archiveItem(context.Background(), rt2, "mac_Paint_2", false); err == nil || !strings.Contains(err.Error(), "slow down") {
		t.Fatalf("persisted pause err = %v", err)
	}
	if _, err := archiveDownload(context.Background(), rt2, archiveDownloadOptions{Identifier: "mac_Paint_2", File: "Paint_2.dsk", Dir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "slow down") {
		t.Fatalf("download during pause err = %v", err)
	}
	if f.total() != n {
		t.Fatal("request sent during persisted pause")
	}
	// After the pause ends, requests go out again.
	f.mu.Lock()
	f.throttle = 0
	f.mu.Unlock()
	rt2.now = func() time.Time { return time.Now().Add(3 * time.Minute) }
	if _, err := archiveItem(context.Background(), rt2, "mac_Paint_2", false); err != nil {
		t.Fatalf("after pause: %v", err)
	}
}

func TestRetryAfterParsing(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	if d, ok := parseRetryAfter("90", now); !ok || d != 90*time.Second {
		t.Fatalf("seconds: %v %v", d, ok)
	}
	if d, ok := parseRetryAfter(now.Add(5*time.Minute).Format(http.TimeFormat), now); !ok || d != 5*time.Minute {
		t.Fatalf("date: %v %v", d, ok)
	}
	if _, ok := parseRetryAfter("", now); ok {
		t.Fatal("empty should be unset")
	}
	if ttl := cacheTTL(http.Header{"Cache-Control": {"no-store"}}, time.Hour); ttl != 0 {
		t.Fatalf("no-store ttl %v", ttl)
	}
	if ttl := cacheTTL(http.Header{"Cache-Control": {"max-age=60"}}, time.Hour); ttl != time.Minute {
		t.Fatalf("max-age ttl %v", ttl)
	}
}

func TestArchiveCLI(t *testing.T) {
	f := startFakeIA(t)
	cache := t.TempDir()
	code, _, errOut := cli(t, "archive", "search", "--archive-cache-dir", cache, "macpaint")
	if code == 0 || !strings.Contains(errOut, "turned off") {
		t.Fatalf("disabled CLI: code=%d err=%q", code, errOut)
	}
	if f.total() != 0 {
		t.Fatal("disabled CLI contacted Internet Archive")
	}
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfg, []byte("archive_internet_archive_enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := mustCLI(t, "archive", "search", "--config", cfg, "--archive-cache-dir", cache, "--json", "macpaint")
	var res archiveSearchResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || len(res.Results) != 2 {
		t.Fatalf("search json %q err=%v", out, err)
	}
	out = mustCLI(t, "archive", "files", "--enable-internet-archive", "--archive-cache-dir", cache, "--json", "mac_Paint_2")
	var item archiveItemResult
	if err := json.Unmarshal([]byte(out), &item); err != nil || len(item.Files) != 4 {
		t.Fatalf("files json %q err=%v", out, err)
	}
	dir := t.TempDir()
	out = mustCLI(t, "archive", "download", "--enable-internet-archive", "--archive-cache-dir", cache, "--dir", dir, "--json", "mac_Paint_2", "Paint_2.dsk")
	if !strings.Contains(out, `"checksum_verified": true`) || !strings.Contains(out, "details/mac_Paint_2") {
		t.Fatalf("download json %q", out)
	}
	out = mustCLI(t, "archive", "status", "--json")
	if !strings.Contains(out, `"enabled": false`) {
		t.Fatalf("status %q", out)
	}
}

func archiveTestDaemon(t *testing.T, enabled, readOnly bool, token string) *daemon {
	t.Helper()
	root := t.TempDir()
	cfg := defaultServerConfig()
	cfg.Root = root
	cfg.ReadOnly = readOnly
	cfg.AuthToken = token
	cfg.MDNS = false
	cfg.ArchiveInternetArchiveEnabled = enabled
	cfg.ArchiveCacheDir = t.TempDir()
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func doArchiveReq(h http.Handler, method, path, body, token string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://resfork.local"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestArchiveAPI(t *testing.T) {
	f := startFakeIA(t)
	off := archiveTestDaemon(t, false, false, "").routes()
	for _, p := range []string{"/api/archive/internet-archive/search?q=macpaint", "/api/archive/internet-archive/item?id=mac_Paint_2"} {
		if w := doArchiveReq(off, "GET", p, "", "", nil); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "turned off") {
			t.Fatalf("disabled %s: %d %s", p, w.Code, w.Body.String())
		}
	}
	if w := doArchiveReq(off, "POST", "/api/archive/internet-archive/download", `{"id":"mac_Paint_2","file":"Paint_2.dsk"}`, "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("disabled download: %d", w.Code)
	}
	if w := doArchiveReq(off, "GET", "/api/archive/connectors", "", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("connectors: %d %s", w.Code, w.Body.String())
	}
	if f.total() != 0 {
		t.Fatal("disabled API contacted Internet Archive")
	}

	on := archiveTestDaemon(t, true, false, "secret").routes()
	if w := doArchiveReq(on, "GET", "/api/archive/internet-archive/search?q=macpaint", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", w.Code)
	}
	w := doArchiveReq(on, "GET", "/api/archive/internet-archive/search?q=macpaint", "", "secret", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "mac_Paint_2") {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	w = doArchiveReq(on, "GET", "/api/archive/internet-archive/item?id=dark-item", "", "secret", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"access":"dark"`) {
		t.Fatalf("item: %d %s", w.Code, w.Body.String())
	}
	w = doArchiveReq(on, "GET", "/api/archive/internet-archive/item?id=missing-item", "", "secret", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing: %d %s", w.Code, w.Body.String())
	}
	w = doArchiveReq(on, "POST", "/api/archive/internet-archive/download", `{"id":"mac_Paint_2","file":"Paint_2.dsk"}`, "secret", map[string]string{"Origin": "http://evil.example"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross origin: %d %s", w.Code, w.Body.String())
	}
	w = doArchiveReq(on, "POST", "/api/archive/internet-archive/download", `{"id":"mac_Paint_2","file":"Paint_2.dsk"}`, "secret", map[string]string{"Origin": "http://resfork.local"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"checksum_verified":true`) || !strings.Contains(w.Body.String(), `"fetched":"Paint_2.dsk"`) {
		t.Fatalf("download: %d %s", w.Code, w.Body.String())
	}
	w = doArchiveReq(on, "POST", "/api/archive/internet-archive/download", `{"id":"mac_Paint_2","file":"Paint_2.dsk"}`, "secret", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("exists: %d %s", w.Code, w.Body.String())
	}

	ro := archiveTestDaemon(t, true, true, "").routes()
	if w := doArchiveReq(ro, "GET", "/api/archive/internet-archive/search?q=macpaint", "", "", nil); w.Code != 200 {
		t.Fatalf("read-only search: %d", w.Code)
	}
	if w := doArchiveReq(ro, "POST", "/api/archive/internet-archive/download", `{"id":"mac_Paint_2","file":"Paint_2.dsk"}`, "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("read-only download: %d %s", w.Code, w.Body.String())
	}
}
