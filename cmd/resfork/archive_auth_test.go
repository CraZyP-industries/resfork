package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const (
	testIAAccess = "FakeAccessKey111"
	testIASecret = "FakeSecretKey222"
	testIAUser   = "fake-user%40example.invalid"
	testIASig    = "FakeCookieSignature333"
)

var testIAHeader = "LOW " + testIAAccess + ":" + testIASecret

func clearArchiveEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"RESFORK_ARCHIVE_ACCESS_KEY", "RESFORK_ARCHIVE_SECRET_KEY",
		"RESFORK_ARCHIVE_CREDENTIALS_FILE", "RESFORK_ARCHIVE_LOGGED_IN_USER",
		"RESFORK_ARCHIVE_LOGGED_IN_SIG",
	} {
		t.Setenv(k, "")
	}
}

func writeArchiveJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

type archiveSeen struct {
	scheme, host, path string
	auth, cookie       string
	referer            string
}

type fakeArchive struct {
	mu   sync.Mutex
	seen []archiveSeen
}

func (f *fakeArchive) requests() []archiveSeen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]archiveSeen(nil), f.seen...)
}

func newFakeArchive(t *testing.T, handler http.HandlerFunc) *fakeArchive {
	t.Helper()
	clearArchiveEnv(t)
	f := &fakeArchive{}
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		f.mu.Lock()
		f.seen = append(f.seen, archiveSeen{scheme, r.Host, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Cookie"), r.Header.Get("Referer")})
		f.mu.Unlock()
		handler(w, r)
	})
	secure := httptest.NewTLSServer(wrapped)
	plain := httptest.NewServer(wrapped)
	t.Cleanup(secure.Close)
	t.Cleanup(plain.Close)
	pool := x509.NewCertPool()
	pool.AddCert(secure.Certificate())
	old := fetchTestHook
	fetchTestHook = func(tr *http.Transport) {
		// The fake HTTPS server has one certificate for all simulated hosts.
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, InsecureSkipVerify: true}
		original := tr.DialContext
		tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if ip := net.ParseIP(host); host == "private.archive.org" || (ip != nil && isBlockedFetchIP(ip)) {
				return original(ctx, network, plain.Listener.Addr().String())
			}
			target := plain.Listener.Addr().String()
			if port == "443" || port == "8443" {
				target = secure.Listener.Addr().String()
			}
			return (&net.Dialer{}).DialContext(ctx, network, target)
		}
	}
	t.Cleanup(func() { fetchTestHook = old })
	return f
}

func testArchiveCreds(t *testing.T, cookies bool) *archiveCredentials {
	t.Helper()
	d := archiveSecretData{AccessKey: testIAAccess, SecretKey: testIASecret}
	if cookies {
		d.CookieUser, d.CookieSig = testIAUser, testIASig
	}
	c, err := makeArchiveCredentials(d, "test")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func assertNoArchiveSecrets(t *testing.T, values ...string) {
	t.Helper()
	for _, v := range values {
		for _, secret := range []string{testIAAccess, testIASecret, testIAUser, testIASig} {
			if strings.Contains(v, secret) {
				t.Errorf("output contains a test credential: %s", strings.ReplaceAll(v, secret, "[test credential]"))
			}
		}
	}
}

func TestArchiveHostAllowlist(t *testing.T) {
	cases := map[string]bool{
		"https://archive.org/download/item/a":           true,
		"https://ARCHIVE.ORG/download/item/a":           true,
		"https://archive.org:443/download/item/a":       true,
		"https://dn790001.ca.archive.org/0/items/a/b":   true,
		"https://ia800.us.archive.org/0/items/a/b":      true,
		"https://s3.us.archive.org/item/a":              true,
		"http://archive.org/download/item/a":            false,
		"https://archive.org:8443/download/item/a":      false,
		"https://evilarchive.org/a":                     false,
		"https://archive.org.evil.example/a":            false,
		"https://archive.org./a":                        false,
		"https://user:pass@archive.org/a":               false,
		"https://example.com/archive.org/a":             false,
		"https://example.com/?next=https://archive.org": false,
		"https://.archive.org/a":                        false,
	}
	for raw, want := range cases {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got := archiveAuthAllowed(u); got != want {
			t.Errorf("%s: allowed=%v, want %v", raw, got, want)
		}
	}
}

func TestArchiveAuthenticatedDownloadAndRedirects(t *testing.T) {
	f := newFakeArchive(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/item/file.sit":
			http.Redirect(w, r, "https://dn790001.ca.archive.org/0/items/item/file.sit", http.StatusFound)
		case "/leave":
			http.Redirect(w, r, "https://external.example/external", http.StatusFound)
		case "/external":
			http.Redirect(w, r, "https://archive.org/return", http.StatusFound)
		case "/downgrade":
			http.Redirect(w, r, "http://ia800.us.archive.org/plain", http.StatusFound)
		case "/start-external":
			http.Redirect(w, r, "https://archive.org/return", http.StatusFound)
		default:
			if r.URL.Path == "/0/items/item/file.sit" && r.Header.Get("Authorization") != testIAHeader {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, "file content")
		}
	})
	creds := testArchiveCreds(t, true)
	res, err := downloadURL(context.Background(), fetchOptions{
		URL: "https://archive.org/download/item/file.sit", Dir: t.TempDir(), ArchiveAuth: creds,
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(res.Path)
	if string(b) != "file content" {
		t.Fatalf("unexpected content %q", b)
	}
	seen := f.requests()
	if len(seen) != 2 {
		t.Fatalf("requests: %d", len(seen))
	}
	for _, s := range seen {
		if s.auth != testIAHeader || s.cookie != "logged-in-user="+testIAUser+"; logged-in-sig="+testIASig {
			t.Errorf("trusted request missing credentials: host=%s", s.host)
		}
	}

	for _, raw := range []string{
		"https://archive.org/leave",
		"https://archive.org/downgrade",
		"https://external.example/start-external",
		"https://archive.org.evil.example/file",
		"http://archive.org/plain",
		"https://archive.org:8443/file",
	} {
		before := len(f.requests())
		_, err := downloadURL(context.Background(), fetchOptions{
			URL: raw, Dir: t.TempDir(), ArchiveAuth: creds,
		})
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		for i, s := range f.requests()[before:] {
			if i == 0 && (raw == "https://archive.org/leave" || raw == "https://archive.org/downgrade") {
				if s.auth != testIAHeader {
					t.Errorf("%s: initial request wasn't authenticated", raw)
				}
				continue
			}
			if s.auth != "" || s.cookie != "" {
				t.Errorf("%s leaked credentials to %s://%s%s", raw, s.scheme, s.host, s.path)
			}
		}
	}
}

func TestArchiveRedirectKeepsPrivateAddressProtection(t *testing.T) {
	newFakeArchive(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-private":
			http.Redirect(w, r, "https://private.archive.org/file", http.StatusFound)
		case "/to-loopback":
			http.Redirect(w, r, "http://127.0.0.1/file", http.StatusFound)
		default:
			t.Error("private address was reached")
		}
	})
	for _, raw := range []string{"https://archive.org/to-private", "https://archive.org/to-loopback", "https://private.archive.org/file"} {
		_, err := downloadURL(context.Background(), fetchOptions{
			URL: raw, Dir: t.TempDir(), ArchiveAuth: testArchiveCreds(t, false),
		})
		if !errors.Is(err, errFetchPrivateIP) {
			t.Errorf("%s: got %v, want private address error", raw, err)
		}
	}
}

func TestArchiveErrorsAndAnonymousFetch(t *testing.T) {
	f := newFakeArchive(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/401":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, testIAHeader)
		case "/403":
			w.WriteHeader(http.StatusForbidden)
		case "/login":
			http.Redirect(w, r, "https://archive.org/account/login", http.StatusFound)
		case "/account/login":
			_, _ = io.WriteString(w, "<html>login</html>")
		default:
			_, _ = io.WriteString(w, "public")
		}
	})
	creds := testArchiveCreds(t, false)
	cases := []struct {
		url   string
		creds *archiveCredentials
		want  string
	}{
		{"https://archive.org/401", nil, "may require a login"},
		{"https://archive.org/403", nil, "configure your own archive.org"},
		{"https://archive.org/login", nil, "may require a login"},
		{"https://archive.org/401", creds, "rejected the configured credentials"},
		{"https://archive.org/403", creds, "this account's permission"},
		{"https://archive.org/login", creds, "still requires a login"},
		{"http://archive.org/401", creds, "use a direct https://archive.org URL"},
		{"https://external.example/401", creds, "remote server returned HTTP 401 Unauthorized"},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		_, err := downloadURL(context.Background(), fetchOptions{URL: tc.url, Dir: dir, ArchiveAuth: tc.creds})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error=%v, want %q", tc.url, err, tc.want)
		}
		if err != nil {
			assertNoArchiveSecrets(t, err.Error())
		}
		entries, _ := os.ReadDir(dir)
		if len(entries) != 0 {
			t.Errorf("%s: saved a file after an error", tc.url)
		}
	}
	before := len(f.requests())
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	if code := run([]string{"fetch", "--dir", dir, "--json", "https://archive.org/public"}, &out, &errOut); code != 0 {
		t.Fatalf("anonymous fetch failed: %s", errOut.String())
	}
	t.Setenv("RESFORK_ARCHIVE_ACCESS_KEY", testIAAccess)
	t.Setenv("RESFORK_ARCHIVE_SECRET_KEY", testIASecret)
	if code := run([]string{"fetch", "--anonymous", "--dir", dir, "--filename", "other", "https://archive.org/public"}, &out, &errOut); code != 0 {
		t.Fatalf("--anonymous fetch failed: %s", errOut.String())
	}
	for _, s := range f.requests()[before:] {
		if s.auth != "" || s.cookie != "" {
			t.Error("anonymous request sent credentials")
		}
	}
}

func TestArchiveCredentialSources(t *testing.T) {
	f := newFakeArchive(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, "ok")
	})
	dir := t.TempDir()
	file := filepath.Join(dir, "secret.json")
	envFile := filepath.Join(dir, "env-secret.json")
	config := filepath.Join(dir, "config.yaml")
	writeArchiveJSON(t, file, archiveSecretData{AccessKey: "fileAccess", SecretKey: "fileSecret"})
	writeArchiveJSON(t, envFile, archiveSecretData{AccessKey: "envFileAccess", SecretKey: "envFileSecret"})
	if err := os.WriteFile(config, []byte("archive_access_key: configAccess\narchive_secret_key: configSecret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runFetch := func(args ...string) (int, string, string) {
		t.Helper()
		var out, stderr bytes.Buffer
		all := append([]string{"fetch", "--dir", t.TempDir(), "--json"}, args...)
		all = append(all, "https://archive.org/download/item/a")
		code := run(all, &out, &stderr)
		return code, out.String(), stderr.String()
	}
	check := func(want string, args ...string) {
		t.Helper()
		before := len(f.requests())
		code, out, stderr := runFetch(args...)
		if code != 0 {
			t.Fatalf("fetch failed: %s %s", out, stderr)
		}
		seen := f.requests()
		if len(seen) != before+1 || seen[len(seen)-1].auth != "LOW "+want {
			t.Fatalf("unexpected authentication; wanted %s", want)
		}
	}
	check("configAccess:configSecret", "--config", config)
	refConfig := filepath.Join(dir, "ref.yaml")
	if err := os.WriteFile(refConfig, []byte("archive_credentials_file: "+file+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("fileAccess:fileSecret", "--config", refConfig)
	t.Setenv("RESFORK_ARCHIVE_CREDENTIALS_FILE", envFile)
	check("envFileAccess:envFileSecret", "--config", config)
	t.Setenv("RESFORK_ARCHIVE_CREDENTIALS_FILE", "")
	t.Setenv("RESFORK_ARCHIVE_ACCESS_KEY", testIAAccess)
	t.Setenv("RESFORK_ARCHIVE_SECRET_KEY", testIASecret)
	check(testIAAccess+":"+testIASecret, "--config", config)
	check("fileAccess:fileSecret", "--archive-credentials-file", file)

	t.Setenv("RESFORK_ARCHIVE_SECRET_KEY", "")
	before := len(f.requests())
	code, out, stderr := runFetch("--config", config)
	if code == 0 || len(f.requests()) != before {
		t.Fatal("partial credentials should fail before sending a request")
	}
	assertNoArchiveSecrets(t, out, stderr)

	var otherOut, otherErr bytes.Buffer
	if code := run([]string{"fetch", "--dir", t.TempDir(), "https://external.example/a"}, &otherOut, &otherErr); code == 0 {
		t.Fatal("expected remote error")
	}
	if !strings.Contains(otherErr.String(), "remote server returned HTTP 401") {
		t.Fatalf("other website affected by archive configuration: %s", otherErr.String())
	}

	t.Setenv("RESFORK_ARCHIVE_ACCESS_KEY", "")
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{\""+testIASecret+"\": 1}"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = runFetch("--archive-credentials-file", bad)
	if code == 0 {
		t.Fatal("invalid credentials file accepted")
	}
	assertNoArchiveSecrets(t, out, stderr)
}

func archiveAPIRequest(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://resfork.local"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func jsonBody(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestArchiveCredentialsAPI(t *testing.T) {
	f := newFakeArchive(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	root := t.TempDir()
	store := filepath.Join(t.TempDir(), "private", "archive.json")
	cfg := defaultServerConfig()
	cfg.Root = root
	cfg.MDNS = false
	cfg.AuthToken = "server-token"
	cfg.ArchiveAuth.Store = store
	var logs bytes.Buffer
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	h := d.routes()
	body := jsonBody(archiveSecretData{AccessKey: testIAAccess, SecretKey: testIASecret, CookieUser: testIAUser, CookieSig: testIASig})

	var responses strings.Builder
	call := func(h http.Handler, method, path, body, token string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := archiveAPIRequest(t, h, method, path, body, token)
		responses.Write(w.Body.Bytes())
		if w.Code != want {
			t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	call(h, "GET", "/api/archive-credentials", "", "", 401)
	call(h, "PUT", "/api/archive-credentials", body, "", 401)
	call(h, "DELETE", "/api/archive-credentials", "", "", 401)
	call(h, "GET", "/api/archive-credentials", "", "server-token", 200)

	req := httptest.NewRequest("PUT", "http://resfork.local/api/archive-credentials", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer server-token")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("cross-origin write: %d", w.Code)
	}

	call(h, "PUT", "/api/archive-credentials", body, "server-token", 200)
	st, err := os.Stat(store)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("saved permissions=%o, want 600", st.Mode().Perm())
	}
	if err := os.Chmod(store, 0o644); err != nil {
		t.Fatal(err)
	}
	call(h, "PUT", "/api/archive-credentials", body, "server-token", 200)
	st, _ = os.Stat(store)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("replacement permissions=%o, want 600", st.Mode().Perm())
	}

	call(h, "POST", "/api/fetch", jsonBody(map[string]any{"url": "https://archive.org/download/item/a"}), "server-token", 200)
	call(h, "POST", "/api/fetch", jsonBody(map[string]any{"url": "https://archive.org/download/item/b", "anonymous": true}), "server-token", 200)
	seen := f.requests()
	if len(seen) != 2 || seen[0].auth != testIAHeader || seen[1].auth != "" {
		t.Fatal("server fetch used unexpected credentials")
	}

	d2, err := newDaemon(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if c, source, err := d2.loadArchiveCredentials(); err != nil || c == nil || source != "saved" {
		t.Fatalf("saved credentials not reloaded: source=%s err=%v", source, err)
	}

	roCfg := cfg
	roCfg.ReadOnly = true
	ro, err := newDaemon(roCfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	call(ro.routes(), "GET", "/api/archive-credentials", "", "server-token", 200)
	call(ro.routes(), "PUT", "/api/archive-credentials", body, "server-token", 403)
	call(ro.routes(), "DELETE", "/api/archive-credentials", "", "server-token", 403)

	t.Setenv("RESFORK_ARCHIVE_ACCESS_KEY", "EnvAccess")
	t.Setenv("RESFORK_ARCHIVE_SECRET_KEY", "EnvSecret")
	call(h, "PUT", "/api/archive-credentials", body, "server-token", 409)
	call(h, "DELETE", "/api/archive-credentials", "", "server-token", 409)
	t.Setenv("RESFORK_ARCHIVE_ACCESS_KEY", "")
	t.Setenv("RESFORK_ARCHIVE_SECRET_KEY", "")

	call(h, "PUT", "/api/archive-credentials", jsonBody(map[string]string{"access_key": testIAAccess}), "server-token", 400)
	call(h, "PUT", "/api/archive-credentials", jsonBody(map[string]string{"access_key": testIAAccess, "secret_key": testIASecret, "password": "x"}), "server-token", 400)
	call(h, "GET", "/api/status", "", "server-token", 200)
	call(h, "GET", "/api/activity", "", "server-token", 200)
	call(h, "DELETE", "/api/archive-credentials", "", "server-token", 200)
	if _, err := os.Stat(store); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credentials file still exists: %v", err)
	}

	disabled := cfg
	disabled.ArchiveAuth = archiveAuthConfig{}
	dd, _ := newDaemon(disabled, slog.New(slog.NewTextHandler(io.Discard, nil)))
	call(dd.routes(), "PUT", "/api/archive-credentials", body, "server-token", 400)

	inside := cfg
	inside.ArchiveAuth.Store = filepath.Join(root, "archive.json")
	di, _ := newDaemon(inside, slog.New(slog.NewTextHandler(io.Discard, nil)))
	call(di.routes(), "PUT", "/api/archive-credentials", body, "server-token", 403)
	if _, err := os.Stat(inside.ArchiveAuth.Store); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("credentials saved inside share")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if err := checkArchivePathOutside(filepath.Join(link, "archive.json"), root); err == nil {
		t.Fatal("symlink into share accepted")
	}
	assertNoArchiveSecrets(t, responses.String(), logs.String())
}

func TestArchiveCredentialRedaction(t *testing.T) {
	newFakeArchive(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/filename":
			w.Header().Set("Content-Disposition", "attachment; filename=\""+testIASecret+".txt\"")
			_, _ = io.WriteString(w, "ok")
		case "/redirect":
			http.Redirect(w, r, "https://external.example/file?echo="+testIASecret, http.StatusFound)
		case "/bad-redirect":
			w.Header().Set("Location", "ftp://external.example/"+testIASecret)
			w.WriteHeader(http.StatusFound)
		case "/network":
			http.Redirect(w, r, "https://private.archive.org/"+testIASecret, http.StatusFound)
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, testIAHeader)
		}
	})
	t.Setenv("RESFORK_ARCHIVE_ACCESS_KEY", testIAAccess)
	t.Setenv("RESFORK_ARCHIVE_SECRET_KEY", testIASecret)

	var globalLogs, logs, output bytes.Buffer
	oldWriter := log.Writer()
	log.SetOutput(&globalLogs)
	t.Cleanup(func() { log.SetOutput(oldWriter) })

	cfg := defaultServerConfig()
	cfg.Root = t.TempDir()
	cfg.MDNS = false
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	h := d.routes()
	for _, p := range []string{"/filename", "/redirect", "/bad-redirect", "/network", "/denied"} {
		var out, stderr bytes.Buffer
		run([]string{"fetch", "--dir", t.TempDir(), "--json", "https://archive.org" + p}, &out, &stderr)
		run([]string{"fetch", "--dir", t.TempDir(), "https://archive.org" + p}, &out, &stderr)
		output.Write(out.Bytes())
		output.Write(stderr.Bytes())
		w := archiveAPIRequest(t, h, "POST", "/api/fetch", jsonBody(map[string]string{"url": "https://archive.org" + p}), "")
		if w.Code == 200 {
			t.Errorf("%s: expected download to fail", p)
		}
		output.Write(w.Body.Bytes())
	}
	events, _ := json.Marshal(d.events.list())
	c := testArchiveCreds(t, true)
	encoded, _ := json.Marshal(c)
	output.Write(encoded)
	output.WriteString(fmt.Sprintf("%v %+v %#v", c, c, c))
	assertNoArchiveSecrets(t, output.String(), logs.String(), globalLogs.String(), string(events))

	err = c.redactError(fmt.Errorf("%s: %w", testIASecret, errFetchPrivateIP))
	if !errors.Is(err, errFetchPrivateIP) || strings.Contains(err.Error(), testIASecret) {
		t.Fatalf("redaction lost error identity or leaked data: %v", err)
	}
}
