package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/hfs"
	"github.com/CraZyP-industries/resfork/internal/rsrc"
)


func newTestDaemon(t *testing.T, root string, readOnly bool, authToken string) *daemon {
	t.Helper()
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	return &daemon{
		root: rootReal,
		cfg: serverConfig{
			Root:      rootReal,
			Backend:   fork.StyleDotUnderscore,
			ReadOnly:  readOnly,
			AuthToken: authToken,
		},
	}
}

func buildSynthRsrcFork(resources []rsrc.Resource) []byte {
	const dataOff = 256
	type typeGroup struct {
		typ  string
		list []rsrc.Resource
	}
	var groups []typeGroup
	idx := map[string]int{}
	for _, r := range resources {
		i, ok := idx[r.Type]
		if !ok {
			i = len(groups)
			idx[r.Type] = i
			groups = append(groups, typeGroup{typ: r.Type})
		}
		groups[i].list = append(groups[i].list, r)
	}

	var dataBuf bytes.Buffer
	var nameBuf bytes.Buffer
	type refRec struct {
		id      int16
		nameOff uint16
		attrs   uint8
		dataOff uint32
	}
	refs := make([][]refRec, len(groups))
	for gi, g := range groups {
		for _, r := range g.list {
			do := uint32(dataBuf.Len())
			_ = binary.Write(&dataBuf, binary.BigEndian, uint32(len(r.Data)))
			dataBuf.Write(r.Data)

			no := uint16(0xFFFF)
			if r.Name != "" {
				no = uint16(nameBuf.Len())
				nameBuf.WriteByte(byte(len(r.Name)))
				nameBuf.WriteString(r.Name)
			}
			refs[gi] = append(refs[gi], refRec{id: r.ID, nameOff: no, attrs: r.Attributes, dataOff: do})
		}
	}

	const typeListOff = 28
	var typeList bytes.Buffer
	if len(groups) == 0 {
		_ = binary.Write(&typeList, binary.BigEndian, uint16(0xFFFF))
	} else {
		_ = binary.Write(&typeList, binary.BigEndian, uint16(len(groups)-1))
	}
	refStartRel := uint16(2 + len(groups)*8)
	var refBuf bytes.Buffer
	for gi, g := range groups {
		typeList.WriteString(g.typ)
		_ = binary.Write(&typeList, binary.BigEndian, uint16(len(g.list)-1))
		_ = binary.Write(&typeList, binary.BigEndian, refStartRel+uint16(refBuf.Len()))
		for _, rr := range refs[gi] {
			_ = binary.Write(&refBuf, binary.BigEndian, rr.id)
			_ = binary.Write(&refBuf, binary.BigEndian, rr.nameOff)
			refBuf.WriteByte(rr.attrs)
			refBuf.WriteByte(byte(rr.dataOff >> 16))
			refBuf.WriteByte(byte(rr.dataOff >> 8))
			refBuf.WriteByte(byte(rr.dataOff))
			_ = binary.Write(&refBuf, binary.BigEndian, uint32(0))
		}
	}
	typeList.Write(refBuf.Bytes())
	nameListOff := uint16(typeListOff + typeList.Len())

	var mapBuf bytes.Buffer
	mapBuf.Write(make([]byte, 16))
	_ = binary.Write(&mapBuf, binary.BigEndian, uint32(0))
	_ = binary.Write(&mapBuf, binary.BigEndian, uint16(0))
	_ = binary.Write(&mapBuf, binary.BigEndian, uint16(0))
	_ = binary.Write(&mapBuf, binary.BigEndian, uint16(typeListOff))
	_ = binary.Write(&mapBuf, binary.BigEndian, nameListOff)
	mapBuf.Write(typeList.Bytes())
	mapBuf.Write(nameBuf.Bytes())

	mapOff := uint32(dataOff + dataBuf.Len())
	dataLen := uint32(dataBuf.Len())
	mapLen := uint32(mapBuf.Len())

	var hdr [16]byte
	binary.BigEndian.PutUint32(hdr[0:4], dataOff)
	binary.BigEndian.PutUint32(hdr[4:8], mapOff)
	binary.BigEndian.PutUint32(hdr[8:12], dataLen)
	binary.BigEndian.PutUint32(hdr[12:16], mapLen)
	copy(mapBuf.Bytes()[:16], hdr[:])

	var out bytes.Buffer
	out.Write(hdr[:])
	out.Write(make([]byte, dataOff-16))
	out.Write(dataBuf.Bytes())
	out.Write(mapBuf.Bytes())
	return out.Bytes()
}

func writeTestMacFile(t *testing.T, path, typ, creator string, flags uint16, rsrcFork []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("hello mac"), 0o644); err != nil {
		t.Fatal(err)
	}
	var fi fork.FinderInfo
	if typ != "" {
		_ = fi.SetType(typ)
	}
	if creator != "" {
		_ = fi.SetCreator(creator)
	}
	fi.SetFlags(flags)
	m := fork.Meta{
		FinderInfo:   fi,
		HasFinder:    true,
		ResourceFork: rsrcFork,
		HasResource:  len(rsrcFork) > 0,
	}
	if err := fork.WriteSidecar(path, fork.StyleDotUnderscore, m); err != nil {
		t.Fatal(err)
	}
}

func TestFixIconsRulesAndDryRun(t *testing.T) {
	root := t.TempDir()

	// 1. App with BNDL resource and Inited set, missing HasBundle.
	appPath := filepath.Join(root, "MyApp")
	bndlFork := buildSynthRsrcFork([]rsrc.Resource{
		{Type: "BNDL", ID: 128, Data: []byte("APPS\x00\x00\x00\x00")},
	})
	writeTestMacFile(t, appPath, "APPL", "MYAP", fork.FlagHasBeenInited, bndlFork)

	// 2. Document with -16455 ICN# custom icon, missing HasCustomIcon.
	docCustom := filepath.Join(root, "CustomDoc")
	customFork := buildSynthRsrcFork([]rsrc.Resource{
		{Type: "ICN#", ID: -16455, Data: make([]byte, 256)},
	})
	writeTestMacFile(t, docCustom, "TEXT", "ttxt", 0, customFork)

	// 3. Document with stuck HasCustomIcon and NO -16455 resource.
	docStale := filepath.Join(root, "StaleCustom")
	writeTestMacFile(t, docStale, "TEXT", "ttxt", fork.FlagHasCustomIcon, nil)

	// 4. Folder with Icon\r (missing folder HasCustomIcon and missing Icon\r Invisible).
	customFolder := filepath.Join(root, "NiceFolder")
	if err := os.MkdirAll(customFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	iconFile := filepath.Join(customFolder, "Icon\r")
	writeTestMacFile(t, iconFile, "icon", "MACS", 0, customFork)

	// 5. Folder with stuck HasCustomIcon and NO Icon\r.
	staleFolder := filepath.Join(root, "StaleFolder")
	if err := os.MkdirAll(staleFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	var sfFi fork.FinderInfo
	sfFi.SetFlags(fork.FlagHasCustomIcon)
	if err := fork.WriteSidecar(staleFolder, fork.StyleDotUnderscore, fork.Meta{FinderInfo: sfFi, HasFinder: true}); err != nil {
		t.Fatal(err)
	}

	// 6. Stale Desktop DB and Desktop DF files.
	dbPath := filepath.Join(root, "Desktop DB")
	dfPath := filepath.Join(root, "Desktop DF")
	writeTestMacFile(t, dbPath, "`FL", "DMGR", 0, nil)
	writeTestMacFile(t, dfPath, "DTFL", "DMGR", 0, nil)

	// Dry run first: nothing should change on disk.
	var out, errBuf bytes.Buffer
	code := run([]string{"fix-icons", "-r", "--dry-run", "--strip-desktop-db", "--backend", "dotunderscore", "--json", root}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("dry-run exit %d: %s", code, errBuf.String())
	}
	var drySum fixIconsSummary
	if err := json.Unmarshal(out.Bytes(), &drySum); err != nil {
		t.Fatalf("parse dry-run JSON: %v\n%s", err, out.String())
	}
	if !drySum.DryRun || drySum.Deleted != 2 || drySum.Changed < 6 {
		t.Fatalf("unexpected dry-run summary: %+v", drySum)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("Desktop DB deleted during dry-run: %v", err)
	}
	if obj, err := fork.Load(appPath); err != nil || obj.Meta.FinderInfo.Flags() != fork.FlagHasBeenInited {
		t.Fatalf("MyApp modified during dry-run: %+v %v", obj, err)
	}

	// Apply fix-icons!
	out.Reset()
	errBuf.Reset()
	code = run([]string{"fix-icons", "-r", "--strip-desktop-db", "--backend", "dotunderscore", "--json", root}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("apply exit %d: %s", code, errBuf.String())
	}
	var sum fixIconsSummary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatalf("parse apply JSON: %v", err)
	}
	if sum.DryRun || sum.Deleted != 2 || sum.Changed < 6 {
		t.Fatalf("unexpected apply summary: %+v", sum)
	}

	// Check MyApp: HasBundle set, Inited cleared.
	obj, err := fork.Load(appPath)
	if err != nil {
		t.Fatal(err)
	}
	if !obj.Meta.FinderInfo.HasFlag(fork.FlagHasBundle) || obj.Meta.FinderInfo.HasFlag(fork.FlagHasBeenInited) {
		t.Fatalf("MyApp flags = 0x%04x, want HasBundle set and Inited cleared", obj.Meta.FinderInfo.Flags())
	}
	if obj.Meta.FinderInfo.Type() != "APPL" || obj.Meta.FinderInfo.Creator() != "MYAP" {
		t.Fatalf("MyApp Type/Creator lost: %q/%q", obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator())
	}

	// Check CustomDoc: HasCustomIcon set.
	obj, err = fork.Load(docCustom)
	if err != nil {
		t.Fatal(err)
	}
	if !obj.Meta.FinderInfo.HasFlag(fork.FlagHasCustomIcon) {
		t.Fatalf("CustomDoc flags = 0x%04x, want HasCustomIcon set", obj.Meta.FinderInfo.Flags())
	}

	// Check StaleCustom: HasCustomIcon cleared.
	obj, err = fork.Load(docStale)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Meta.FinderInfo.HasFlag(fork.FlagHasCustomIcon) {
		t.Fatalf("StaleCustom flags = 0x%04x, want HasCustomIcon cleared", obj.Meta.FinderInfo.Flags())
	}

	// Check NiceFolder & Icon\r.
	obj, err = fork.Load(customFolder)
	if err != nil {
		t.Fatal(err)
	}
	if !obj.Meta.FinderInfo.HasFlag(fork.FlagHasCustomIcon) {
		t.Fatalf("NiceFolder flags = 0x%04x, want HasCustomIcon set", obj.Meta.FinderInfo.Flags())
	}
	obj, err = fork.Load(iconFile)
	if err != nil {
		t.Fatal(err)
	}
	if !obj.Meta.FinderInfo.HasFlag(fork.FlagIsInvisible) {
		t.Fatalf("Icon\\r flags = 0x%04x, want Invisible set", obj.Meta.FinderInfo.Flags())
	}

	// Check StaleFolder: HasCustomIcon cleared.
	obj, err = fork.Load(staleFolder)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Meta.FinderInfo.HasFlag(fork.FlagHasCustomIcon) {
		t.Fatalf("StaleFolder flags = 0x%04x, want HasCustomIcon cleared", obj.Meta.FinderInfo.Flags())
	}

	// Check Desktop DB & DF removed.
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("Desktop DB still exists")
	}
	if _, err := os.Stat(dfPath); !os.IsNotExist(err) {
		t.Fatalf("Desktop DF still exists")
	}
}

func TestHFSFixIconsRoundTripCLIAndAPI(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")

	bndlFork := buildSynthRsrcFork([]rsrc.Resource{
		{Type: "BNDL", ID: 128, Data: []byte("APPS\x00\x00\x00\x00")},
	})
	customFork := buildSynthRsrcFork([]rsrc.Resource{
		{Type: "ICN#", ID: -16455, Data: make([]byte, 256)},
	})

	writeTestMacFile(t, filepath.Join(srcDir, "MyApp"), "APPL", "MYAP", fork.FlagHasBeenInited, bndlFork)
	writeTestMacFile(t, filepath.Join(srcDir, "CustomDoc"), "TEXT", "ttxt", 0, customFork)
	writeTestMacFile(t, filepath.Join(srcDir, "BrokenDoc"), "TEXT", "ttxt", fork.FlagHasCustomIcon, nil)
	writeTestMacFile(t, filepath.Join(srcDir, "Desktop DB"), "`FL", "DMGR", 0, nil)
	writeTestMacFile(t, filepath.Join(srcDir, "Desktop DF"), "DTFL", "DMGR", 0, nil)

	inImg := filepath.Join(root, "broken.dsk")
	if _, err := hfs.Create(srcDir, inImg, hfs.CreateOptions{
		VolumeName: "ClassicVol",
		Size:       "800K",
		Format:     hfs.FormatRaw,
		Backend:    fork.StyleDotUnderscore,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. CLI round-trip
	outImg := filepath.Join(root, "repaired.dsk")
	var out, errBuf bytes.Buffer
	code := run([]string{"hfs", "fix-icons", "--json", inImg, outImg}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("hfs fix-icons CLI exit %d: %s", code, errBuf.String())
	}
	var cliRes hfsFixIconsResult
	if err := json.Unmarshal(out.Bytes(), &cliRes); err != nil {
		t.Fatalf("parse CLI JSON: %v\n%s", err, out.String())
	}
	if cliRes.VolumeName != "ClassicVol" || cliRes.Deleted != 2 || cliRes.Changed != 3 {
		t.Fatalf("unexpected CLI result: %+v", cliRes)
	}

	verifyRepaired := func(imgPath string) {
		t.Helper()
		v, err := hfs.Open(imgPath)
		if err != nil {
			t.Fatal(err)
		}
		defer v.Close()
		if v.Info().VolumeName != "ClassicVol" {
			t.Fatalf("volume name = %q, want ClassicVol", v.Info().VolumeName)
		}
		byName := map[string]hfs.Entry{}
		for _, e := range v.List() {
			byName[e.Name] = e
		}
		if _, exists := byName["Desktop DB"]; exists {
			t.Fatalf("Desktop DB still present in repaired image")
		}
		if _, exists := byName["Desktop DF"]; exists {
			t.Fatalf("Desktop DF still present in repaired image")
		}
		app, ok := byName["MyApp"]
		if !ok {
			t.Fatalf("MyApp missing from repaired image")
		}
		if app.Type != "APPL" || app.Creator != "MYAP" {
			t.Fatalf("MyApp type/creator = %q/%q", app.Type, app.Creator)
		}
		if app.Flags&fork.FlagHasBundle == 0 || app.Flags&fork.FlagHasBeenInited != 0 {
			t.Fatalf("MyApp flags = 0x%04x, want HasBundle set and Inited clear", app.Flags)
		}
		if app.RsrcSize == 0 {
			t.Fatalf("MyApp resource fork lost")
		}
		cd, ok := byName["CustomDoc"]
		if !ok || cd.Flags&fork.FlagHasCustomIcon == 0 {
			t.Fatalf("CustomDoc flags = 0x%04x, want HasCustomIcon set", cd.Flags)
		}
		bd, ok := byName["BrokenDoc"]
		if !ok || bd.Flags&fork.FlagHasCustomIcon != 0 {
			t.Fatalf("BrokenDoc flags = 0x%04x, want HasCustomIcon cleared", bd.Flags)
		}
	}
	verifyRepaired(outImg)

	// 2. HTTP API round-trip
	d := newTestDaemon(t, root, false, "")
	ts := httptest.NewServer(d.routes())
	defer ts.Close()

	body := bytes.NewBufferString(`{"path":"broken.dsk","out":"api-fixed.dsk"}`)
	resp, err := http.Post(ts.URL+"/api/hfs/fix-icons", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/hfs/fix-icons status = %d", resp.StatusCode)
	}
	var apiRes map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&apiRes); err != nil {
		t.Fatal(err)
	}
	if apiRes["ok"] != true || apiRes["output"] != "api-fixed.dsk" {
		t.Fatalf("unexpected API response: %+v", apiRes)
	}
	verifyRepaired(filepath.Join(root, "api-fixed.dsk"))
}

func TestSetFlagsCLIAndAPIAndInspect(t *testing.T) {
	root := t.TempDir()
	fp := filepath.Join(root, "Note.txt")
	writeTestMacFile(t, fp, "TEXT", "ttxt", 0, nil)

	// 1. CLI set-flags
	var out, errBuf bytes.Buffer
	code := run([]string{
		"set-flags",
		"--label", "Red",
		"--has-bundle", "true",
		"--stationery", "true",
		"--invisible", "false",
		"--backend", "dotunderscore",
		"--json",
		fp,
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("set-flags CLI exit %d: %s", code, errBuf.String())
	}
	var cliRes []setFlagsResult
	if err := json.Unmarshal(out.Bytes(), &cliRes); err != nil {
		t.Fatalf("parse CLI JSON: %v", err)
	}
	if len(cliRes) != 1 || cliRes[0].Label != 6 || cliRes[0].LabelName != "Red" || !cliRes[0].HasBundle || !cliRes[0].Stationery {
		t.Fatalf("unexpected CLI set-flags result: %+v", cliRes)
	}

	// 2. HTTP GET /api/inspect exposes decoded flags and label
	d := newTestDaemon(t, root, false, "")
	ts := httptest.NewServer(d.routes())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/inspect?path=Note.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var insp struct {
		OK   bool        `json:"ok"`
		File inspectJSON `json:"file"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&insp); err != nil {
		t.Fatal(err)
	}
	if !insp.OK || insp.File.Label != 6 || insp.File.LabelName != "Red" || !insp.File.HasBundle || !insp.File.Stationery || insp.File.Type != "TEXT" || insp.File.Creator != "ttxt" {
		t.Fatalf("unexpected inspect response: %+v", insp)
	}

	// 3. HTTP POST /api/set-flags updates label and booleans
	resp2, err := http.Post(ts.URL+"/api/set-flags", "application/json",
		bytes.NewBufferString(`{"path":"Note.txt","label":4,"has_bundle":false,"has_custom_icon":true,"inited":true}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/set-flags status = %d", resp2.StatusCode)
	}
	var sfResp map[string]any
	if err := json.NewDecoder(resp2.Body).Decode(&sfResp); err != nil {
		t.Fatal(err)
	}
	if sfResp["label_name"] != "Blue" || sfResp["has_bundle"] != false || sfResp["has_custom_icon"] != true || sfResp["inited"] != true {
		t.Fatalf("unexpected set-flags API response: %+v", sfResp)
	}
}

func TestReadOnlyEnforcementForFixIconsAndSetFlags(t *testing.T) {
	root := t.TempDir()
	fp := filepath.Join(root, "Doc")
	writeTestMacFile(t, fp, "TEXT", "ttxt", fork.FlagHasCustomIcon, nil)

	d := newTestDaemon(t, root, true, "")
	ts := httptest.NewServer(d.routes())
	defer ts.Close()

	// POST /api/fix-icons dry_run=true -> allowed (200)
	r1, err := http.Post(ts.URL+"/api/fix-icons", "application/json", bytes.NewBufferString(`{"path":"Doc","dry_run":true}`))
	if err != nil {
		t.Fatal(err)
	}
	r1.Body.Close()
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("read-only fix-icons dry_run status = %d, want 200", r1.StatusCode)
	}

	// POST /api/fix-icons dry_run=false -> blocked (403)
	r2, err := http.Post(ts.URL+"/api/fix-icons", "application/json", bytes.NewBufferString(`{"path":"Doc","dry_run":false}`))
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only fix-icons write status = %d, want 403", r2.StatusCode)
	}

	// POST /api/set-flags dry_run=true -> allowed (200)
	r3, err := http.Post(ts.URL+"/api/set-flags", "application/json", bytes.NewBufferString(`{"path":"Doc","label":"Red","dry_run":true}`))
	if err != nil {
		t.Fatal(err)
	}
	r3.Body.Close()
	if r3.StatusCode != http.StatusOK {
		t.Fatalf("read-only set-flags dry_run status = %d, want 200", r3.StatusCode)
	}

	// POST /api/set-flags dry_run=false -> blocked (403)
	r4, err := http.Post(ts.URL+"/api/set-flags", "application/json", bytes.NewBufferString(`{"path":"Doc","label":"Red"}`))
	if err != nil {
		t.Fatal(err)
	}
	r4.Body.Close()
	if r4.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only set-flags write status = %d, want 403", r4.StatusCode)
	}

	// POST /api/hfs/fix-icons -> blocked (403)
	r5, err := http.Post(ts.URL+"/api/hfs/fix-icons", "application/json", bytes.NewBufferString(`{"path":"Doc"}`))
	if err != nil {
		t.Fatal(err)
	}
	r5.Body.Close()
	if r5.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only hfs/fix-icons status = %d, want 403", r5.StatusCode)
	}

	// Outside-root absolute path -> blocked (403)
	outside := t.TempDir()
	r6, err := http.Post(ts.URL+"/api/fix-icons", "application/json", bytes.NewBufferString(`{"path":"`+outside+`","dry_run":true}`))
	if err != nil {
		t.Fatal(err)
	}
	r6.Body.Close()
	if r6.StatusCode != http.StatusForbidden {
		t.Fatalf("path traversal status = %d, want 403", r6.StatusCode)
	}
}
