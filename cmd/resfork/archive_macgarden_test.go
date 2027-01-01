package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func startGardenMockFTP(t *testing.T, files map[string][]byte, listLines []string, listCalls *atomic.Int32) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				w := bufio.NewWriter(c)
				write := func(s string) {
					_, _ = w.WriteString(s + "\r\n")
					_ = w.Flush()
				}
				write("220 Mock Garden FTP")
				sc := bufio.NewScanner(c)
				var dln net.Listener
				defer func() {
					if dln != nil {
						_ = dln.Close()
					}
				}()
				for sc.Scan() {
					cmd, arg, _ := strings.Cut(strings.TrimSpace(sc.Text()), " ")
					switch strings.ToUpper(cmd) {
					case "USER":
						write("331 Password")
					case "PASS":
						write("230 OK")
					case "TYPE":
						write("200 Binary")
					case "EPSV":
						if dln != nil {
							_ = dln.Close()
						}
						dln, _ = net.Listen("tcp", "127.0.0.1:0")
						write(fmt.Sprintf("229 EPSV (|||%d|)", dln.Addr().(*net.TCPAddr).Port))
					case "LIST":
						listCalls.Add(1)
						write("150 Listing")
						dc, err := dln.Accept()
						_ = dln.Close()
						dln = nil
						if err == nil {
							for _, l := range listLines {
								_, _ = dc.Write([]byte(l + "\r\n"))
							}
							_ = dc.Close()
						}
						write("226 Done")
					case "RETR":
						data, ok := files[arg]
						if !ok {
							write("550 Not found")
							continue
						}
						write("150 Sending")
						dc, err := dln.Accept()
						_ = dln.Close()
						dln = nil
						if err == nil {
							_, _ = dc.Write(data)
							_ = dc.Close()
						}
						write("226 Done")
					case "QUIT":
						write("221 Bye")
						return
					default:
						write("502 Unknown")
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func TestMacintoshGardenFTPConnector(t *testing.T) {
	var listCalls atomic.Int32
	files := map[string][]byte{
		"MacPaint_2.0.sit": []byte("stuffit-mock-bytes"),
	}
	list := []string{
		"-rw-r--r-- 1 mirror mirror 18 Dec 31 2025 MacPaint_2.0.sit",
		"-rw-r--r-- 1 mirror mirror 99 Dec 31 2025 HyperCard.img_.bin",
	}
	addr := startGardenMockFTP(t, files, list, &listCalls)

	d := archiveTestDaemon(t, false, false, "")
	d.cfg.AllowPrivateFetch = true
	d.cfg.setExtra(keyGardenHost, addr)
	h := d.routes()

	if w := doArchiveReq(h, "GET", "/api/archive/macintosh-garden/search?q=macpaint", "", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("disabled garden: status %d", w.Code)
	}

	d.cfg.setExtra(keyGardenEnabled, "true")

	w := doArchiveReq(h, "GET", "/api/archive/macintosh-garden/search?q=macpaint", "", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("search 1: %d %s", w.Code, w.Body.String())
	}
	var sr archiveSearchResult
	if err := json.Unmarshal(w.Body.Bytes(), &sr); err != nil || len(sr.Results) != 1 || sr.Results[0].Title != "MacPaint_2.0.sit" {
		t.Fatalf("unexpected search 1: %+v %v", sr, err)
	}

	w = doArchiveReq(h, "GET", "/api/archive/macintosh-garden/search?q=hypercard", "", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "HyperCard.img_.bin") {
		t.Fatalf("search 2: %d %s", w.Code, w.Body.String())
	}
	if got := listCalls.Load(); got != 1 {
		t.Fatalf("expected 1 cached FTP LIST call, got %d", got)
	}

	w = doArchiveReq(h, "POST", "/api/archive/macintosh-garden/download", "{\"id\":\"\",\"file\":\"MacPaint_2.0.sit\"}", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("download: %d %s", w.Code, w.Body.String())
	}
	got, err := os.ReadFile(filepath.Join(d.root, "MacPaint_2.0.sit"))
	if err != nil || string(got) != "stuffit-mock-bytes" {
		t.Fatalf("downloaded file mismatch: %q %v", got, err)
	}
}

func TestMacintoshGardenDefaultsAndConfig(t *testing.T) {
	c, ok := findConnector(connectorMacGarden)
	if !ok {
		t.Fatal("Macintosh Garden connector is not registered")
	}
	cfg := defaultServerConfig()
	if c.enabledIn(cfg) {
		t.Fatal("Macintosh Garden must be off by default")
	}
	if c.minSpacing() != 5*time.Second {
		t.Fatalf("spacing = %v, want 5s", c.minSpacing())
	}
	host, user, pass, err := gardenConnSettings(cfg, nil)
	if err != nil || host != "ftp.macintosh.garden:21" || user != "mirror" || pass != "mirror" {
		t.Fatalf("default FTP settings = %q %q (password matches default: %v), %v", host, user, pass == "mirror", err)
	}
	p := filepath.Join(t.TempDir(), "resfork.yaml")
	if err := os.WriteFile(p, []byte("archive_macintosh_garden_enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadConfigFile(p, &cfg); err != nil {
		t.Fatal(err)
	}
	if !c.enabledIn(cfg) {
		t.Fatal("config did not enable Macintosh Garden")
	}
}
