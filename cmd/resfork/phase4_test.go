package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/codec"
	"github.com/CraZyP-industries/resfork/internal/rsrc"
)

// buildSyntheticRsrcFork constructs a small valid Classic Mac resource fork
// containing vers #1, STR #128, STR# #129, FREF #128, BNDL #128, ICN# #128, and icl8 #128.
func buildSyntheticRsrcFork() []byte {
	const dataOff = 256
	vers := func() []byte {
		var b bytes.Buffer
		b.Write([]byte{0x02, 0x10, 0x80, 0})
		_ = binary.Write(&b, binary.BigEndian, uint16(0))
		s, l := "2.1", "2.1, ResFork Classic App"
		b.WriteByte(byte(len(s)))
		b.WriteString(s)
		b.WriteByte(byte(len(l)))
		b.WriteString(l)
		return b.Bytes()
	}()
	str := append([]byte{5}, []byte("Hello")...)
	var strList bytes.Buffer
	_ = binary.Write(&strList, binary.BigEndian, uint16(2))
	strList.WriteByte(3)
	strList.WriteString("One")
	strList.WriteByte(3)
	strList.WriteString("Two")

	var fref bytes.Buffer
	fref.WriteString("APPL")
	_ = binary.Write(&fref, binary.BigEndian, int16(0))
	fref.WriteByte(0)

	var bndl bytes.Buffer
	bndl.WriteString("RFRK")
	_ = binary.Write(&bndl, binary.BigEndian, int16(0))
	_ = binary.Write(&bndl, binary.BigEndian, uint16(0)) // 1 type
	bndl.WriteString("FREF")
	_ = binary.Write(&bndl, binary.BigEndian, uint16(0)) // 1 mapping
	_ = binary.Write(&bndl, binary.BigEndian, int16(0))
	_ = binary.Write(&bndl, binary.BigEndian, int16(128))

	icn := make([]byte, 256)
	icn[0] = 0xFF
	for i := 128; i < 256; i++ {
		icn[i] = 0xFF
	}
	icl8 := make([]byte, 1024)
	icl8[0] = 215

	items := []rsrc.Resource{
		{Type: "vers", ID: 1, Data: vers},
		{Type: "STR ", ID: 128, Name: "Hi", Data: str},
		{Type: "STR#", ID: 129, Data: strList.Bytes()},
		{Type: "FREF", ID: 128, Data: fref.Bytes()},
		{Type: "BNDL", ID: 128, Data: bndl.Bytes()},
		{Type: "ICN#", ID: 128, Name: "App", Data: icn},
		{Type: "icl8", ID: 128, Data: icl8},
	}

	var dataBuf, nameBuf bytes.Buffer
	type refRec struct {
		typ     string
		id      int16
		nameOff uint16
		dataOff uint32
	}
	var refs []refRec
	for _, it := range items {
		do := uint32(dataBuf.Len())
		_ = binary.Write(&dataBuf, binary.BigEndian, uint32(len(it.Data)))
		dataBuf.Write(it.Data)
		no := uint16(0xFFFF)
		if it.Name != "" {
			no = uint16(nameBuf.Len())
			nameBuf.WriteByte(byte(len(it.Name)))
			nameBuf.WriteString(it.Name)
		}
		refs = append(refs, refRec{typ: it.Type, id: it.ID, nameOff: no, dataOff: do})
	}

	const typeListOff = 28
	var tl, rb bytes.Buffer
	_ = binary.Write(&tl, binary.BigEndian, uint16(len(refs)-1))
	refBase := uint16(2 + len(refs)*8)
	for _, rr := range refs {
		tl.WriteString(rr.typ)
		_ = binary.Write(&tl, binary.BigEndian, uint16(0))
		_ = binary.Write(&tl, binary.BigEndian, refBase+uint16(rb.Len()))
		_ = binary.Write(&rb, binary.BigEndian, rr.id)
		_ = binary.Write(&rb, binary.BigEndian, rr.nameOff)
		rb.WriteByte(0)
		rb.WriteByte(byte(rr.dataOff >> 16))
		rb.WriteByte(byte(rr.dataOff >> 8))
		rb.WriteByte(byte(rr.dataOff))
		_ = binary.Write(&rb, binary.BigEndian, uint32(0))
	}
	tl.Write(rb.Bytes())
	nameListOff := uint16(typeListOff + tl.Len())

	var mb bytes.Buffer
	mb.Write(make([]byte, 16))
	_ = binary.Write(&mb, binary.BigEndian, uint32(0))
	_ = binary.Write(&mb, binary.BigEndian, uint16(0))
	_ = binary.Write(&mb, binary.BigEndian, uint16(0))
	_ = binary.Write(&mb, binary.BigEndian, uint16(typeListOff))
	_ = binary.Write(&mb, binary.BigEndian, nameListOff)
	mb.Write(tl.Bytes())
	mb.Write(nameBuf.Bytes())

	var hdr [16]byte
	binary.BigEndian.PutUint32(hdr[0:4], dataOff)
	binary.BigEndian.PutUint32(hdr[4:8], uint32(dataOff+dataBuf.Len()))
	binary.BigEndian.PutUint32(hdr[8:12], uint32(dataBuf.Len()))
	binary.BigEndian.PutUint32(hdr[12:16], uint32(mb.Len()))
	copy(mb.Bytes()[:16], hdr[:])

	var out bytes.Buffer
	out.Write(hdr[:])
	out.Write(make([]byte, dataOff-16))
	out.Write(dataBuf.Bytes())
	out.Write(mb.Bytes())
	return out.Bytes()
}

func TestPhase4RsrcCLIAndAPI(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "TestApp.bin")
	mb := codec.EncodeMacBinary(&codec.File{
		Name:         "TestApp",
		Type:         "APPL",
		Creator:      "RFRK",
		HasFinder:    true,
		DataFork:     []byte("data"),
		ResourceFork: buildSyntheticRsrcFork(),
	})
	if err := os.WriteFile(binPath, mb, 0o644); err != nil {
		t.Fatal(err)
	}
	plainPath := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(plainPath, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	// CLI --json
	var out, errb bytes.Buffer
	if rc := run([]string{"rsrc", "ls", "--json", binPath}, &out, &errb); rc != 0 {
		t.Fatalf("rsrc ls --json rc=%d stderr=%s", rc, errb.String())
	}
	var cliRes rsrcLSJSON
	if err := json.Unmarshal(out.Bytes(), &cliRes); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	if !cliRes.HasResourceFork || cliRes.Inspect == nil || cliRes.Inspect.Count != 7 || len(cliRes.Inspect.Icons) != 2 {
		t.Fatalf("unexpected CLI rsrc result: %+v", cliRes)
	}

	// CLI text on plain file (no resource fork)
	out.Reset()
	errb.Reset()
	if rc := run([]string{"rsrc", "ls", plainPath}, &out, &errb); rc != 0 {
		t.Fatalf("rsrc ls plain rc=%d stderr=%s", rc, errb.String())
	}
	if !strings.Contains(out.String(), "no resource fork") {
		t.Fatalf("expected no resource fork message, got %q", out.String())
	}

	// HTTP GET /api/rsrc
	cfg := defaultServerConfig()
	cfg.Root = dir
	cfg.Backend = "appledouble"
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(d.routes())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/rsrc?path=TestApp.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/rsrc status=%d", resp.StatusCode)
	}
	var apiRes struct {
		OK              bool               `json:"ok"`
		HasResourceFork bool               `json:"has_resource_fork"`
		Count           int                `json:"count"`
		Versions        []rsrc.VersionInfo `json:"versions"`
		Bundles         []rsrc.BundleInfo  `json:"bundles"`
		Icons           []rsrc.IconInfo    `json:"icons"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&apiRes); err != nil {
		t.Fatal(err)
	}
	if !apiRes.OK || !apiRes.HasResourceFork || apiRes.Count != 7 || len(apiRes.Versions) != 1 || len(apiRes.Bundles) != 1 || len(apiRes.Icons) != 2 {
		t.Fatalf("unexpected /api/rsrc response: %+v", apiRes)
	}
	if !strings.HasPrefix(apiRes.Icons[0].DataURL, "data:image/png;base64,") {
		t.Fatalf("expected PNG data URL, got %q", apiRes.Icons[0].DataURL)
	}
}

func TestPhase4RulesAPIGetPutAndReload(t *testing.T) {
	dir := t.TempDir()
	rulesFile := filepath.Join(dir, "rules.json")
	sample := filepath.Join(dir, "mystery.zzy")
	if err := os.WriteFile(sample, []byte("custom content"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := defaultServerConfig()
	cfg.Root = dir
	cfg.Backend = "appledouble"
	cfg.Rules = rulesFile
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(d.routes())
	defer ts.Close()

	// 1. GET /api/rules before file exists
	r, err := http.Get(ts.URL + "/api/rules")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		OK           bool  `json:"ok"`
		Writable     bool  `json:"writable"`
		BuiltinCount int   `json:"builtin_count"`
		Rules        []any `json:"rules"`
	}
	_ = json.NewDecoder(r.Body).Decode(&got)
	r.Body.Close()
	if r.StatusCode != 200 || !got.Writable || got.BuiltinCount < 300 || len(got.Rules) != 0 {
		t.Fatalf("unexpected initial GET /api/rules: status=%d %+v", r.StatusCode, got)
	}

	// 2. PUT /api/rules with invalid 3-char Type should return 400
	reqBad, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/rules", strings.NewReader(`{"rules":[{"name":"Bad","type":"BAD","creator":"CREA","extensions":[".zzy"]}]}`))
	reqBad.Header.Set("Content-Type", "application/json")
	rBad, err := http.DefaultClient.Do(reqBad)
	if err != nil {
		t.Fatal(err)
	}
	rBad.Body.Close()
	if rBad.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid rule, got %d", rBad.StatusCode)
	}

	// 3. PUT /api/rules with valid custom rule for .zzy
	reqOK, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/rules", strings.NewReader(`{"rules":[{"name":"Custom ZZY","type":"ZZYT","creator":"ZZYC","extensions":["zzy"]}]}`))
	reqOK.Header.Set("Content-Type", "application/json")
	rOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatal(err)
	}
	rOK.Body.Close()
	if rOK.StatusCode != 200 {
		t.Fatalf("expected 200 for valid PUT /api/rules, got %d", rOK.StatusCode)
	}

	// Verify file was written to disk
	if _, err := os.Stat(rulesFile); err != nil {
		t.Fatalf("rules file not written: %v", err)
	}

	// 4. Verify in-memory matcher reloaded immediately without restart via GET /api/inspect
	ri, err := http.Get(ts.URL + "/api/inspect?path=mystery.zzy")
	if err != nil {
		t.Fatal(err)
	}
	var insp struct {
		Suggested struct {
			Type    string `json:"type"`
			Creator string `json:"creator"`
			Rule    string `json:"rule"`
		} `json:"suggested"`
	}
	_ = json.NewDecoder(ri.Body).Decode(&insp)
	ri.Body.Close()
	if insp.Suggested.Type != "ZZYT" || insp.Suggested.Creator != "ZZYC" {
		t.Fatalf("reloaded matcher did not suggest ZZYT/ZZYC: %+v", insp.Suggested)
	}
}

func TestPhase4ReadOnlyAndAuthMiddleware(t *testing.T) {
	dir := t.TempDir()
	rulesFile := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Verify config.yaml parsing for read_only and auth_token
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("read_only: true\nauth_token: \"s3cr3t-tok\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := defaultServerConfig()
	if err := loadConfigFile(cfgPath, &cfg); err != nil {
		t.Fatalf("loadConfigFile: %v", err)
	}
	if !cfg.ReadOnly || cfg.AuthToken != "s3cr3t-tok" {
		t.Fatalf("config parsed wrong: ReadOnly=%v AuthToken=%q", cfg.ReadOnly, cfg.AuthToken)
	}

	cfg.Root = dir
	cfg.Backend = "appledouble"
	cfg.Rules = rulesFile
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(d.routes())
	defer ts.Close()

	// 1. GET /healthz and GET / remain open without auth
	for _, path := range []string{"/healthz", "/"} {
		r, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("GET %s without auth: got %d want 200", path, r.StatusCode)
		}
	}

	// 2. GET /api/status without auth -> 401
	rNoAuth, err := http.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	rNoAuth.Body.Close()
	if rNoAuth.StatusCode != 401 {
		t.Fatalf("GET /api/status without auth: got %d want 401", rNoAuth.StatusCode)
	}

	// 3. Wrong Bearer token -> 401
	reqWrong, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/status", nil)
	reqWrong.Header.Set("Authorization", "Bearer wrong")
	rWrong, _ := http.DefaultClient.Do(reqWrong)
	rWrong.Body.Close()
	if rWrong.StatusCode != 401 {
		t.Fatalf("wrong Bearer: got %d want 401", rWrong.StatusCode)
	}

	// 4. Correct Bearer token -> 200 + read_only/auth_enabled flags
	reqBearer, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/status", nil)
	reqBearer.Header.Set("Authorization", "Bearer s3cr3t-tok")
	rBearer, _ := http.DefaultClient.Do(reqBearer)
	var st map[string]any
	_ = json.NewDecoder(rBearer.Body).Decode(&st)
	rBearer.Body.Close()
	if rBearer.StatusCode != 200 || st["read_only"] != true || st["auth_enabled"] != true {
		t.Fatalf("Bearer /api/status: status=%d body=%v", rBearer.StatusCode, st)
	}

	// 5. HTTP Basic auth (password = token) -> 200
	reqBasic, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/rules", nil)
	reqBasic.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("anyuser:s3cr3t-tok")))
	rBasic, _ := http.DefaultClient.Do(reqBasic)
	rBasic.Body.Close()
	if rBasic.StatusCode != 200 {
		t.Fatalf("Basic /api/rules: got %d want 200", rBasic.StatusCode)
	}

	// 6. Read-only blocks mutating endpoints with 403
	mutating := []struct {
		method, path, body string
	}{
		{http.MethodPost, "/api/set-tc", `{"path":"note.txt","type":"TEXT","creator":"ttxt"}`},
		{http.MethodPost, "/api/fix-tc", `{"path":"note.txt","dry_run":false}`},
		{http.MethodPost, "/api/unpack", `{"path":"note.txt"}`},
		{http.MethodPost, "/api/pack", `{"path":"note.txt"}`},
		{http.MethodPost, "/api/migrate", `{"path":""}`},
		{http.MethodPost, "/api/hfs/extract", `{"path":"disk.dsk"}`},
		{http.MethodPut, "/api/rules", `{"rules":[]}`},
	}
	for _, tc := range mutating {
		req, _ := http.NewRequest(tc.method, ts.URL+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer s3cr3t-tok")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Errorf("read-only %s %s: got %d want 403", tc.method, tc.path, resp.StatusCode)
		}
	}

	// 7. Read-only still allows dry-run POST /api/fix-tc and POST /api/audit
	for _, tc := range []struct{ path, body string }{
		{"/api/fix-tc", `{"path":"note.txt","dry_run":true}`},
		{"/api/audit", `{"path":""}`},
	} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer s3cr3t-tok")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("read-only safe POST %s: got %d want 200", tc.path, resp.StatusCode)
		}
	}
}

func buildRsrcForkWithAV() []byte {
	// Format 1 stdSH 8-bit 22254.54 Hz sound (222 samples)
	var snd bytes.Buffer
	_ = binary.Write(&snd, binary.BigEndian, uint16(1))
	_ = binary.Write(&snd, binary.BigEndian, uint16(0))
	_ = binary.Write(&snd, binary.BigEndian, uint16(1))
	_ = binary.Write(&snd, binary.BigEndian, uint16(0x8051))
	_ = binary.Write(&snd, binary.BigEndian, uint16(0))
	_ = binary.Write(&snd, binary.BigEndian, uint32(14))
	_ = binary.Write(&snd, binary.BigEndian, uint32(0))
	_ = binary.Write(&snd, binary.BigEndian, uint32(222))
	_ = binary.Write(&snd, binary.BigEndian, uint32(0x56EE8BA3))
	_ = binary.Write(&snd, binary.BigEndian, uint32(0))
	_ = binary.Write(&snd, binary.BigEndian, uint32(0))
	snd.WriteByte(0x00)
	snd.WriteByte(60)
	snd.Write(bytes.Repeat([]byte{0x80}, 222))

	items := []rsrc.Resource{
		{Type: "snd ", ID: 128, Name: "Beep", Data: snd.Bytes()},
		{Type: "TEXT", ID: 128, Name: "ReadMe", Data: []byte("Caf\x8e\rWelcome")},
		{Type: "styl", ID: 128, Data: []byte{0x00, 0x01}},
	}

	const dataOff = 256
	var dataBuf, nameBuf bytes.Buffer
	type refRec struct {
		typ     string
		id      int16
		nameOff uint16
		dataOff uint32
	}
	var refs []refRec
	for _, it := range items {
		do := uint32(dataBuf.Len())
		_ = binary.Write(&dataBuf, binary.BigEndian, uint32(len(it.Data)))
		dataBuf.Write(it.Data)
		no := uint16(0xFFFF)
		if it.Name != "" {
			no = uint16(nameBuf.Len())
			nameBuf.WriteByte(byte(len(it.Name)))
			nameBuf.WriteString(it.Name)
		}
		refs = append(refs, refRec{typ: it.Type, id: it.ID, nameOff: no, dataOff: do})
	}
	const typeListOff = 28
	var tl, rb bytes.Buffer
	_ = binary.Write(&tl, binary.BigEndian, uint16(len(refs)-1))
	refBase := uint16(2 + len(refs)*8)
	for _, rr := range refs {
		tl.WriteString(rr.typ)
		_ = binary.Write(&tl, binary.BigEndian, uint16(0))
		_ = binary.Write(&tl, binary.BigEndian, refBase+uint16(rb.Len()))
		_ = binary.Write(&rb, binary.BigEndian, rr.id)
		_ = binary.Write(&rb, binary.BigEndian, rr.nameOff)
		rb.WriteByte(0)
		rb.WriteByte(byte(rr.dataOff >> 16))
		rb.WriteByte(byte(rr.dataOff >> 8))
		rb.WriteByte(byte(rr.dataOff))
		_ = binary.Write(&rb, binary.BigEndian, uint32(0))
	}
	tl.Write(rb.Bytes())
	nameListOff := uint16(typeListOff + tl.Len())

	var mb bytes.Buffer
	mb.Write(make([]byte, 16))
	_ = binary.Write(&mb, binary.BigEndian, uint32(0))
	_ = binary.Write(&mb, binary.BigEndian, uint16(0))
	_ = binary.Write(&mb, binary.BigEndian, uint16(0))
	_ = binary.Write(&mb, binary.BigEndian, uint16(typeListOff))
	_ = binary.Write(&mb, binary.BigEndian, nameListOff)
	mb.Write(tl.Bytes())
	mb.Write(nameBuf.Bytes())

	mapOff := uint32(dataOff + dataBuf.Len())
	dataLen := uint32(dataBuf.Len())
	mapLen := uint32(mb.Len())

	var hdr [16]byte
	binary.BigEndian.PutUint32(hdr[0:4], dataOff)
	binary.BigEndian.PutUint32(hdr[4:8], mapOff)
	binary.BigEndian.PutUint32(hdr[8:12], dataLen)
	binary.BigEndian.PutUint32(hdr[12:16], mapLen)
	copy(mb.Bytes()[:16], hdr[:])

	var out bytes.Buffer
	out.Write(hdr[:])
	out.Write(make([]byte, dataOff-16))
	out.Write(dataBuf.Bytes())
	out.Write(mb.Bytes())
	return out.Bytes()
}

func TestPhase4RsrcSoundsTextsAndCSP(t *testing.T) {
	dir := t.TempDir()
	mb := codec.EncodeMacBinary(&codec.File{
		Name:         "SoundDoc",
		Type:         "APPL",
		Creator:      "RFRK",
		HasFinder:    true,
		DataFork:     []byte("data"),
		ResourceFork: buildRsrcForkWithAV(),
	})
	binPath := filepath.Join(dir, "SoundDoc.bin")
	if err := os.WriteFile(binPath, mb, 0o644); err != nil {
		t.Fatal(err)
	}

	// CLI: resfork rsrc ls --json includes sounds and texts
	var out, errb bytes.Buffer
	if rc := run([]string{"rsrc", "ls", "--json", binPath}, &out, &errb); rc != 0 {
		t.Fatalf("rsrc ls --json rc=%d stderr=%s", rc, errb.String())
	}
	var cliRes struct {
		Inspect *rsrc.InspectResult `json:"inspect"`
	}
	if err := json.Unmarshal(out.Bytes(), &cliRes); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}
	if cliRes.Inspect == nil || len(cliRes.Inspect.Sounds) != 1 || len(cliRes.Inspect.Texts) != 1 {
		t.Fatalf("unexpected CLI inspect sounds/texts: %+v", cliRes.Inspect)
	}

	// HTTP: GET /api/rsrc + CSP media-src header
	cfg := defaultServerConfig()
	cfg.Root = dir
	cfg.Backend = "appledouble"
	d, err := newDaemon(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(d.routes())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/rsrc?path=SoundDoc.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/rsrc status=%d", resp.StatusCode)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "media-src 'self' data:") {
		t.Fatalf("CSP header missing media-src 'self' data:: %q", csp)
	}

	var apiRes struct {
		OK     bool             `json:"ok"`
		Sounds []rsrc.SoundInfo `json:"sounds"`
		Texts  []rsrc.TextInfo  `json:"texts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&apiRes); err != nil {
		t.Fatal(err)
	}
	if !apiRes.OK || len(apiRes.Sounds) != 1 || len(apiRes.Texts) != 1 {
		t.Fatalf("unexpected /api/rsrc sounds/texts: %+v", apiRes)
	}
	s := apiRes.Sounds[0]
	if s.SampleRate != 22255 || s.Channels != 1 || s.BitsPerSample != 8 || !strings.HasPrefix(s.WAVDataURL, "data:audio/wav;base64,") {
		t.Fatalf("unexpected sound payload: %+v", s)
	}
	tx := apiRes.Texts[0]
	if tx.Text != "Café\nWelcome" || !tx.HasStyl || tx.Truncated {
		t.Fatalf("unexpected text payload: %+v", tx)
	}
}
