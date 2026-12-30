package main

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"testing"
)

func TestArchiveWebUIAssets(t *testing.T) {
	f := startFakeIA(t)
	d := archiveTestDaemon(t, false, false, "test-web-token")
	h := d.routes()
	w := doArchiveReq(h, "GET", "/static/archive.js", "", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("archive.js: status %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "innerHTML") || strings.Contains(w.Body.String(), "insertAdjacentHTML") {
		t.Fatal("archive page must render untrusted text without HTML")
	}
	page := doArchiveReq(h, "GET", "/", "", "", nil)
	if !strings.Contains(page.Body.String(), "/static/archive.js") || !strings.Contains(page.Body.String(), "data-tab=\"archive\"") {
		t.Fatal("web UI does not include the archive page")
	}
	d.cfg.ArchiveAuth.AccessKey = "fake-ui-access-key"
	d.cfg.ArchiveAuth.SecretKey = "fake-ui-secret-key"
	for _, p := range []string{"/api/archive/connectors", "/api/archive-credentials", "/api/status"} {
		if w := doArchiveReq(h, "GET", p, "", "", nil); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without token: status %d", p, w.Code)
		}
		w := doArchiveReq(h, "GET", p, "", "test-web-token", nil)
		if w.Code != http.StatusOK {
			t.Errorf("%s: status %d: %s", p, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "fake-ui-access-key") || strings.Contains(w.Body.String(), "fake-ui-secret-key") {
			t.Errorf("%s exposed credentials", p)
		}
	}
	w = doArchiveReq(h, "GET", "/api/archive-credentials", "", "test-web-token", nil)
	var status struct {
		Configured bool `json:"configured"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || !status.Configured {
		t.Fatalf("credential status: %s", w.Body.String())
	}
	if f.total() != 0 {
		t.Fatal("loading the archive page contacted Internet Archive")
	}
}

func TestArchiveWebUIBehavior(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; skipping browser script tests")
	}
	out, err := exec.Command(node, "testdata/archive_ui_test.cjs", "web").CombinedOutput()
	if err != nil {
		t.Fatalf("%s", string(out))
	}
}
