package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/fork"
)

func TestCLIJSONOutputs(t *testing.T) {
	dir := t.TempDir()
	txt := filepath.Join(dir, "Read Me.txt")
	if err := os.WriteFile(txt, []byte("hello from a classic mac\r"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "Sample.bin")
	if err := os.WriteFile(bin, codec.EncodeMacBinary(sampleFile()), 0o644); err != nil {
		t.Fatal(err)
	}

	check := func(args ...string) []byte {
		t.Helper()
		codeN, out, errb := cli(t, args...)
		if codeN != 0 {
			t.Fatalf("%v: exit %d stderr %s", args, codeN, errb)
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("%v: invalid JSON %q", args, out)
		}
		return []byte(out)
	}
	var v map[string]string
	_ = json.Unmarshal(check("version", "--json"), &v)
	if v["version"] == "" {
		t.Fatalf("version --json missing version")
	}
	var set []setTCResult
	_ = json.Unmarshal(check("set-tc", "--json", "--backend", "appledouble", "--type", "TEXT", "--creator", "ttxt", txt), &set)
	if len(set) != 1 || set[0].Type != "TEXT" || set[0].Creator != "ttxt" {
		t.Fatalf("set-tc json = %+v", set)
	}
	var fix []fixTCResult
	_ = json.Unmarshal(check("fix-tc", "--json", "--dry-run", "--force", txt), &fix)
	var un []unpackResult
	_ = json.Unmarshal(check("unpack", "--json", "--backend", "appledouble", "--out", filepath.Join(dir, "out"), bin), &un)
	if len(un) != 1 || un[0].Action != "unpacked" {
		t.Fatalf("unpack json = %+v", un)
	}
	var pk []packResult
	_ = json.Unmarshal(check("pack", "--json", "--out", filepath.Join(dir, "pk"), txt), &pk)
	if len(pk) != 1 || pk[0].Action != "packed" {
		t.Fatalf("pack json = %+v", pk)
	}
	check("migrate", "--json", dir)
	check("audit", "--json", dir)
	check("inspect", "--json", txt)

	// Errors: non-zero exit codes.
	for _, args := range [][]string{
		{"inspect", "--json", filepath.Join(dir, "missing")},
		{"unpack", "--json", filepath.Join(dir, "missing")},
		{"pack", "--json", filepath.Join(dir, "missing")},
		{"set-tc", "--json", "--type", "TOOLONG", txt},
		{"migrate", "--json", filepath.Join(dir, "missing")},
		{"audit", "--json", filepath.Join(dir, "missing")},
		{"fix-tc", "--json"},
		{"nosuchcommand"},
	} {
		if codeN, _, _ := cli(t, args...); codeN == 0 {
			t.Errorf("%v: expected non-zero exit", args)
		}
	}
}

func TestConfigFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	content := "# comment\nresfork:\n  listen: 0.0.0.0:8480\n  watch_dir: \"/srv/in\"\n  root: /srv/mac\n  backend: appledouble\n  auto-fix-tc: yes\n  poll_interval: 2s\n  rules: '/etc/r.json' # inline\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := defaultServerConfig()
	if err := loadConfigFile(p, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "0.0.0.0:8480" || cfg.Watch != "/srv/in" || cfg.Root != "/srv/mac" || cfg.Backend != "appledouble" ||
		!cfg.AutoFixTC || cfg.PollInterval != 2*time.Second || cfg.Rules != "/etc/r.json" {
		t.Fatalf("cfg = %+v", cfg)
	}
	bad := filepath.Join(dir, "bad.yaml")
	_ = os.WriteFile(bad, []byte("unknown_key: 1\n"), 0o644)
	if err := loadConfigFile(bad, &cfg); err == nil {
		t.Fatal("expected error for unknown key")
	}
	_ = os.WriteFile(bad, []byte("poll_interval: nope\n"), 0o644)
	if err := loadConfigFile(bad, &cfg); err == nil {
		t.Fatal("expected error for bad duration")
	}
	cfg = defaultServerConfig()
	if cfg.Listen != ":8480" || cfg.Backend != "xattr" || cfg.PollInterval != 5*time.Second {
		t.Fatalf("defaults = %+v", cfg)
	}
	cfg.Backend = "bogus"
	if err := validateServerConfig(&cfg); err == nil {
		t.Fatal("expected backend validation error")
	}
}

func TestEventRingBuffer(t *testing.T) {
	l := newEventLog(3, nil)
	for _, a := range []string{"a", "b", "c", "d"} {
		l.add("info", a, "", "")
	}
	got := l.list()
	if len(got) != 3 || got[0].Action != "d" || got[2].Action != "b" {
		t.Fatalf("ring = %+v", got)
	}
}

type testServer struct {
	d    *daemon
	url  string
	root string
	stop context.CancelFunc
	done chan error
}

func startTestServer(t *testing.T, cfg serverConfig) *testServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.serve(ctx, ln) }()
	return &testServer{d: d, url: "http://" + ln.Addr().String(), root: cfg.Root, stop: cancel, done: done}
}

func (ts *testServer) close(t *testing.T) {
	t.Helper()
	ts.stop()
	select {
	case err := <-ts.done:
		if err != nil {
			t.Errorf("serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("serve did not shut down")
	}
}

func getJSON(t *testing.T, url string, v any) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if v != nil && len(b) > 0 {
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatalf("GET %s: bad json %q: %v", url, b, err)
		}
	}
	return resp.StatusCode
}

func postJSON(t *testing.T, url string, body any, v any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(resp.Body)
	if v != nil && len(rb) > 0 {
		if err := json.Unmarshal(rb, v); err != nil {
			t.Fatalf("POST %s: bad json %q: %v", url, rb, err)
		}
	}
	return resp.StatusCode
}

func TestHTTPHandlers(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644)
	if err := os.WriteFile(filepath.Join(root, "Read Me.txt"), []byte("hello classic mac\r"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Sample.bin"), codec.EncodeMacBinary(sampleFile()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	cfg := defaultServerConfig()
	cfg.Root, cfg.Backend = root, "appledouble"
	ts := startTestServer(t, cfg)
	defer ts.close(t)

	var h map[string]any
	if st := getJSON(t, ts.url+"/healthz", &h); st != 200 || h["status"] != "ok" || h["backend"] != "appledouble" {
		t.Fatalf("healthz %d %v", st, h)
	}
	resp, err := http.Get(ts.url + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "<title>ResFork</title>") {
		t.Fatalf("index %d", resp.StatusCode)
	}
	if strings.Contains(string(body), "http://") || strings.Contains(string(body), "https://") {
		t.Fatal("UI references an external URL")
	}
	var s map[string]any
	if st := getJSON(t, ts.url+"/api/status", &s); st != 200 || s["root"] == nil {
		t.Fatalf("status %d %v", st, s)
	}

	// Path traversal protection.
	for _, p := range []string{"../../etc/passwd", "escape", "escape/secret.txt", outside, "/etc/passwd", "sub/../../x"} {
		var e map[string]any
		st := getJSON(t, ts.url+"/api/inspect?path="+urlEscape(p), &e)
		if st == 200 {
			t.Errorf("inspect %q escaped root: %v", p, e)
		}
		st = postJSON(t, ts.url+"/api/set-tc", map[string]any{"path": p, "type": "TEXT"}, &e)
		if st == 200 {
			t.Errorf("set-tc %q escaped root", p)
		}
	}
	// ".." is clamped to the share root rather than escaping it.
	var clamped struct {
		AtRoot bool `json:"at_root"`
	}
	if st := getJSON(t, ts.url+"/api/browse?path=../", &clamped); st != 200 || !clamped.AtRoot {
		t.Errorf("browse ../ should stay at root: %d %+v", st, clamped)
	}
	if _, err := os.Stat(filepath.Join(outside, "secret.txt")); err != nil {
		t.Fatal(err)
	}

	var br struct {
		Entries []browseEntry `json:"entries"`
	}
	if st := getJSON(t, ts.url+"/api/browse?path=", &br); st != 200 || len(br.Entries) < 3 {
		t.Fatalf("browse %d %+v", st, br)
	}

	// set-tc then inspect.
	var set map[string]any
	if st := postJSON(t, ts.url+"/api/set-tc", map[string]any{"path": "Read Me.txt", "type": "TEXT", "creator": "ttxt", "flags": "0x2000"}, &set); st != 200 {
		t.Fatalf("set-tc %d %v", st, set)
	}
	var insp struct {
		File inspectJSON `json:"file"`
	}
	if st := getJSON(t, ts.url+"/api/inspect?path=Read%20Me.txt", &insp); st != 200 || insp.File.Type != "TEXT" || insp.File.Creator != "ttxt" || insp.File.FinderFlags != "0x2000" {
		t.Fatalf("inspect %d %+v", st, insp)
	}
	if st := postJSON(t, ts.url+"/api/set-tc", map[string]any{"path": "Read Me.txt", "type": "TOOLONG"}, nil); st != 400 {
		t.Fatalf("bad type status %d", st)
	}

	// fix-tc dry run must not write; apply writes.
	plain := filepath.Join(root, "notes.txt")
	_ = os.WriteFile(plain, []byte("plain\r"), 0o644)
	var fx struct {
		Changed int       `json:"changed"`
		Results []fixItem `json:"results"`
	}
	if st := postJSON(t, ts.url+"/api/fix-tc", map[string]any{"path": "notes.txt", "dry_run": true}, &fx); st != 200 || fx.Changed != 1 {
		t.Fatalf("fix preview %d %+v", st, fx)
	}
	_ = getJSON(t, ts.url+"/api/inspect?path=notes.txt", &insp)
	if insp.File.HasFinderInfo {
		t.Fatal("dry-run fix-tc wrote metadata")
	}
	if st := postJSON(t, ts.url+"/api/fix-tc", map[string]any{"path": "", "dry_run": false}, &fx); st != 200 {
		t.Fatalf("fix apply %d", st)
	}
	_ = getJSON(t, ts.url+"/api/inspect?path=notes.txt", &insp)
	if insp.File.Type != "TEXT" {
		t.Fatalf("fix-tc did not apply: %+v", insp.File)
	}

	// unpack preview + apply.
	var up struct {
		Result unpackResult `json:"result"`
	}
	if st := postJSON(t, ts.url+"/api/unpack", map[string]any{"path": "Sample.bin", "dry_run": true}, &up); st != 200 || up.Result.Action != "would_unpack" {
		t.Fatalf("unpack preview %d %+v", st, up)
	}
	if _, err := os.Stat(filepath.Join(root, "Classic Doc")); err == nil {
		t.Fatal("dry-run unpack wrote output")
	}
	if st := postJSON(t, ts.url+"/api/unpack", map[string]any{"path": "Sample.bin"}, &up); st != 200 || up.Result.Action != "unpacked" {
		t.Fatalf("unpack %d %+v", st, up)
	}
	_ = getJSON(t, ts.url+"/api/inspect?path=Classic%20Doc", &insp)
	if insp.File.Type != "TEXT" || insp.File.ResourceForkSize != 256 {
		t.Fatalf("unpacked file %+v", insp.File)
	}

	// pack download.
	resp, err = http.Get(ts.url + "/api/pack?download=1&path=Classic%20Doc")
	if err != nil {
		t.Fatal(err)
	}
	packed, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Disposition"), "Classic%20Doc.bin") {
		t.Fatalf("pack download %d %q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}
	f, err := codec.DecodeMacBinary(packed)
	if err != nil || f.Type != "TEXT" || len(f.ResourceFork) != 256 {
		t.Fatalf("downloaded pack invalid: %v %+v", err, f)
	}

	// migrate preview.
	var mg map[string]any
	if st := postJSON(t, ts.url+"/api/migrate", map[string]any{"path": "", "dry_run": true}, &mg); st != 200 {
		t.Fatalf("migrate %d %v", st, mg)
	}
	var au auditReport
	if st := getJSON(t, ts.url+"/api/audit", &au); st != 200 || au.FilesScanned == 0 {
		t.Fatalf("audit %d %+v", st, au)
	}
	var act struct {
		Events []event `json:"events"`
	}
	if st := getJSON(t, ts.url+"/api/activity", &act); st != 200 || len(act.Events) < 3 {
		t.Fatalf("activity %d %+v", st, act)
	}
}

func TestWatcherUnpacksStableFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := defaultServerConfig()
	cfg.Root, cfg.Watch, cfg.Backend, cfg.AutoFixTC = dir, dir, "appledouble", true
	cfg.PollInterval = 50 * time.Millisecond
	events := newEventLog(50, nil)
	w, err := newWatcher(cfg, events, &sync.Mutex{})
	if err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(dir, "Sample.bin")
	full := codec.EncodeMacBinary(sampleFile())
	// Simulate a slow copy: partial file first.
	if err := os.WriteFile(binPath, full[:len(full)/2], 0o644); err != nil {
		t.Fatal(err)
	}
	w.scan()
	w.scan()
	if _, err := os.Stat(filepath.Join(dir, "Classic Doc")); err == nil {
		t.Fatal("partial copy was unpacked")
	}
	if err := os.WriteFile(binPath, full, 0o644); err != nil {
		t.Fatal(err)
	}
	w.scan() // first sighting of new size
	if _, err := os.Stat(filepath.Join(dir, "Classic Doc")); err == nil {
		t.Fatal("unpacked before stability debounce")
	}
	w.scan() // stable
	obj, err := fork.Load(filepath.Join(dir, "Classic Doc"))
	if err != nil {
		t.Fatalf("unpacked file missing: %v", err)
	}
	if obj.Meta.FinderInfo.Type() != "TEXT" || len(obj.Meta.ResourceFork) != 256 {
		t.Fatalf("unpacked metadata wrong: %+v", obj.Meta)
	}
	_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("plain text\r"), 0o644)
	for i := 0; i < 6; i++ {
		w.scan()
	}
	notes, err := fork.Load(filepath.Join(dir, "notes.txt"))
	if err != nil || notes.Meta.FinderInfo.Type() != "TEXT" || notes.Meta.FinderInfo.Creator() != "ttxt" {
		t.Fatalf("auto fix-tc failed: %v %+v", err, notes)
	}
	counts := map[string]int{}
	for _, e := range events.list() {
		counts[e.Action]++
	}
	if counts["unpack"] != 1 {
		t.Fatalf("unpack count %d, events %+v", counts["unpack"], events.list())
	}
	merged := map[string]int{}
	for _, e := range events.list() {
		if e.Action == "merge" {
			merged[e.Path]++
		}
	}
	for p, n := range merged {
		if n > 1 {
			t.Fatalf("watcher re-merged %s %d times: %+v", p, n, events.list())
		}
	}
	if counts["fix-tc"] > 3 {
		t.Fatalf("watcher looped: %+v %+v", counts, events.list())
	}
}

func TestServeCommandErrors(t *testing.T) {
	if codeN, _, _ := cli(t, "serve", "--backend", "bogus"); codeN == 0 {
		t.Fatal("expected error for bad backend")
	}
	if codeN, _, _ := cli(t, "watch", "--root", filepath.Join(t.TempDir(), "missing")); codeN == 0 {
		t.Fatal("expected error for missing root")
	}
	if codeN, _, _ := cli(t, "serve", "--config", filepath.Join(t.TempDir(), "missing.yaml")); codeN == 0 {
		t.Fatal("expected error for missing config")
	}
}
