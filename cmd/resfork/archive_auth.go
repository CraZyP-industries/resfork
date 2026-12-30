package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// archiveAuthConfig describes where to load the server's or CLI's Internet
// Archive credentials from. Credential values are kept out of API responses.
type archiveAuthConfig struct {
	AccessKey  string
	SecretKey  string
	CookieUser string
	CookieSig  string
	File       string
	FlagFile   string
	Store      string
}

type archiveSecretData struct {
	AccessKey  string `json:"access_key"`
	SecretKey  string `json:"secret_key"`
	CookieUser string `json:"logged_in_user,omitempty"`
	CookieSig  string `json:"logged_in_sig,omitempty"`
}

type archiveCredentials struct {
	data *archiveSecretData
}

func (c *archiveCredentials) String() string               { return "[REDACTED]" }
func (c *archiveCredentials) GoString() string             { return "[REDACTED]" }
func (c *archiveCredentials) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

func (c *archiveCredentials) secrets() []string {
	if c == nil || c.data == nil {
		return nil
	}
	d := c.data
	var out []string
	add := func(s string) {
		if s == "" {
			return
		}
		out = append(out, s)
		if e := url.QueryEscape(s); e != s {
			out = append(out, e)
		}
		if e := url.PathEscape(s); e != s {
			out = append(out, e)
		}
	}
	add(d.AccessKey + ":" + d.SecretKey)
	add(d.AccessKey)
	add(d.SecretKey)
	add(d.CookieUser)
	add(d.CookieSig)
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

func (c *archiveCredentials) contains(s string) bool {
	for _, secret := range c.secrets() {
		if strings.Contains(s, secret) {
			return true
		}
	}
	return false
}

func (c *archiveCredentials) redact(s string) string {
	for _, secret := range c.secrets() {
		s = strings.ReplaceAll(s, secret, "[REDACTED]")
	}
	return s
}

type redactedArchiveError struct {
	message string
	matches []error
}

func (e *redactedArchiveError) Error() string   { return e.message }
func (e *redactedArchiveError) Unwrap() []error { return e.matches }

func (c *archiveCredentials) redactError(err error) error {
	if err == nil || c == nil {
		return err
	}
	msg := err.Error()
	clean := c.redact(msg)
	if clean == msg {
		return err
	}
	out := &redactedArchiveError{message: clean}
	for _, known := range []error{errFetchPrivateIP, errFetchTooLarge, errFetchExists, fs.ErrNotExist, fs.ErrPermission} {
		if errors.Is(err, known) {
			out.matches = append(out.matches, known)
		}
	}
	return out
}

func validArchiveValue(s string, cookie bool) bool {
	if s == "" || len(s) > 4096 {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b <= 0x20 || b >= 0x7f {
			return false
		}
		if cookie && (b == ';' || b == ',' || b == '"' || b == '\\') {
			return false
		}
	}
	return true
}

func makeArchiveCredentials(d archiveSecretData, source string) (*archiveCredentials, error) {
	if !validArchiveValue(d.AccessKey, false) || !validArchiveValue(d.SecretKey, false) || strings.Contains(d.AccessKey, ":") {
		return nil, fmt.Errorf("invalid Internet Archive credentials in %s: provide both a valid access key and secret key", source)
	}
	if d.CookieUser != "" || d.CookieSig != "" {
		if !validArchiveValue(d.CookieUser, true) || !validArchiveValue(d.CookieSig, true) {
			return nil, fmt.Errorf("invalid Internet Archive login cookies in %s: provide both logged_in_user and logged_in_sig", source)
		}
	}
	return &archiveCredentials{data: &d}, nil
}

func decodeArchiveSecrets(data []byte) (archiveSecretData, error) {
	var d archiveSecretData
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, errors.New("credentials must be a JSON object with access_key and secret_key, and optional logged_in_user and logged_in_sig")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return d, errors.New("credentials contain extra data after the JSON object")
	}
	return d, nil
}

func readArchiveCredentialsFile(path, source string) (*archiveCredentials, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read Internet Archive credentials from %s", source)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("Internet Archive credentials from %s must be a regular file", source)
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
	if err != nil || len(data) > 64<<10 {
		return nil, fmt.Errorf("cannot read Internet Archive credentials from %s, or file is too large", source)
	}
	d, err := decodeArchiveSecrets(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	return makeArchiveCredentials(d, source)
}

func envArchiveData() (archiveSecretData, bool) {
	d := archiveSecretData{
		AccessKey:  os.Getenv("RESFORK_ARCHIVE_ACCESS_KEY"),
		SecretKey:  os.Getenv("RESFORK_ARCHIVE_SECRET_KEY"),
		CookieUser: os.Getenv("RESFORK_ARCHIVE_LOGGED_IN_USER"),
		CookieSig:  os.Getenv("RESFORK_ARCHIVE_LOGGED_IN_SIG"),
	}
	return d, d != (archiveSecretData{})
}

func (a archiveAuthConfig) inline() archiveSecretData {
	return archiveSecretData{AccessKey: a.AccessKey, SecretKey: a.SecretKey, CookieUser: a.CookieUser, CookieSig: a.CookieSig}
}

// resolve returns credentials from one source only. Different sources are
// never combined, so keys from different accounts can't be mixed.
func (a archiveAuthConfig) resolve() (*archiveCredentials, string, error) {
	inline := a.inline()
	if inline != (archiveSecretData{}) && a.File != "" {
		return nil, "", errors.New("config file sets both inline Internet Archive credentials and archive_credentials_file; use only one")
	}
	if a.FlagFile != "" {
		c, err := readArchiveCredentialsFile(a.FlagFile, "--archive-credentials-file")
		return c, "flag", err
	}
	env, hasEnv := envArchiveData()
	envFile := os.Getenv("RESFORK_ARCHIVE_CREDENTIALS_FILE")
	if hasEnv && envFile != "" {
		return nil, "", errors.New("set either Internet Archive credential environment variables or RESFORK_ARCHIVE_CREDENTIALS_FILE, not both")
	}
	if hasEnv {
		c, err := makeArchiveCredentials(env, "environment variables")
		return c, "environment", err
	}
	if envFile != "" {
		c, err := readArchiveCredentialsFile(envFile, "RESFORK_ARCHIVE_CREDENTIALS_FILE")
		return c, "environment file", err
	}
	if a.File != "" {
		c, err := readArchiveCredentialsFile(a.File, "archive_credentials_file")
		return c, "config file reference", err
	}
	if inline != (archiveSecretData{}) {
		c, err := makeArchiveCredentials(inline, "config file")
		return c, "config", err
	}
	if a.Store != "" {
		if _, err := os.Lstat(a.Store); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, "", nil
			}
			return nil, "", errors.New("cannot read saved Internet Archive credentials")
		}
		c, err := readArchiveCredentialsFile(a.Store, "archive_credentials_store")
		return c, "saved", err
	}
	return nil, "", nil
}

func isArchiveHost(u *url.URL) bool {
	if u == nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "archive.org" {
		return true
	}
	if !strings.HasSuffix(h, ".archive.org") {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" {
			return false
		}
		for i := 0; i < len(label); i++ {
			b := label[i]
			if !((b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-' || b == '_') {
				return false
			}
		}
	}
	return true
}

func archiveAuthAllowed(u *url.URL) bool {
	if u == nil || !isArchiveHost(u) || u.User != nil || u.Opaque != "" {
		return false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	return u.Port() == "" || u.Port() == "443"
}

func isArchiveLogin(u *url.URL) bool {
	if !isArchiveHost(u) {
		return false
	}
	p := strings.TrimSuffix(strings.ToLower(path.Clean("/"+u.Path)), "/")
	return p == "/account/login" || p == "/account/login.php" || p == "/account/signin"
}

// archiveTransport sets or removes credentials immediately before every
// request, including redirects. Once a chain leaves trusted hosts, credentials
// stay off for the rest of that download.
type archiveTransport struct {
	base   http.RoundTripper
	creds  *archiveCredentials
	active bool
	sent   bool
}

func (t *archiveTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Del("Authorization")
	r.Header.Del("Cookie")
	// The previous URL could be a signed archive URL. Don't forward a Referer
	// from an archive.org download to another host.
	if !archiveAuthAllowed(r.URL) {
		r.Header.Del("Referer")
	}
	t.active = t.active && archiveAuthAllowed(r.URL) && (r.Host == "" || strings.EqualFold(r.Host, r.URL.Host))
	if t.active && t.creds != nil {
		d := t.creds.data
		r.Header.Set("Authorization", "LOW "+d.AccessKey+":"+d.SecretKey)
		if d.CookieUser != "" && d.CookieSig != "" {
			r.Header.Set("Cookie", "logged-in-user="+d.CookieUser+"; logged-in-sig="+d.CookieSig)
		}
		t.sent = true
	}
	return t.base.RoundTrip(r)
}

func archiveDeniedError(status int, sent bool, creds *archiveCredentials, initial *url.URL) error {
	prefix := "Internet Archive redirected to its login page"
	if status != 0 {
		prefix = fmt.Sprintf("remote server returned HTTP %d %s", status, http.StatusText(status))
	}
	if !sent {
		if creds != nil {
			return errors.New(prefix + ": this Internet Archive item may require a login; use a direct https://archive.org URL to download with your configured keys")
		}
		return errors.New(prefix + ": this Internet Archive item may require a login; configure your own archive.org access and secret keys and use an HTTPS URL")
	}
	if status == http.StatusUnauthorized {
		return errors.New(prefix + ": Internet Archive rejected the configured credentials; check or replace your archive.org keys")
	}
	if status == http.StatusForbidden {
		return errors.New(prefix + ": Internet Archive denied access; check your archive.org keys and this account's permission to download the item")
	}
	return errors.New(prefix + ": Internet Archive still requires a login; check your archive.org credentials and this account's permission to download the item")
}

// resolvedArchivePath resolves symlinks in a path, including a missing final
// file, through its deepest existing parent.
func resolvedArchivePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur := abs
	var rest []string
	for {
		real, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				real = filepath.Join(real, rest[i])
			}
			return real, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		// A dangling symlink is unsafe to treat as an ordinary missing file.
		if st, e := os.Lstat(cur); e == nil && st.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("credentials path contains a dangling symlink")
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		rest = append(rest, filepath.Base(cur))
		cur = parent
	}
}

func checkArchivePathOutside(p string, roots ...string) error {
	if p == "" {
		return nil
	}
	real, err := resolvedArchivePath(p)
	if err != nil {
		return errors.New("cannot resolve Internet Archive credentials or config file path")
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		rr, err := resolvedArchivePath(root)
		if err != nil {
			return errors.New("cannot resolve server directory for Internet Archive credentials check")
		}
		if within(rr, real) {
			return errors.New("Internet Archive credentials and any config file containing them must be outside the server's root and watch directories")
		}
	}
	return nil
}

func (d *daemon) loadArchiveCredentials() (*archiveCredentials, string, error) {
	d.archiveMu.Lock()
	defer d.archiveMu.Unlock()
	return d.loadArchiveCredentialsLocked()
}

func (d *daemon) loadArchiveCredentialsLocked() (*archiveCredentials, string, error) {
	a := d.cfg.ArchiveAuth
	paths := []string{a.File, a.FlagFile, a.Store, os.Getenv("RESFORK_ARCHIVE_CREDENTIALS_FILE"), d.archiveConfigPath}
	for _, p := range paths {
		if err := checkArchivePathOutside(p, d.root, d.cfg.Root, d.cfg.Watch); err != nil {
			return nil, "", err
		}
	}
	return a.resolve()
}
