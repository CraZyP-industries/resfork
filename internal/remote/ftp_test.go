package remote

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func startMockFTP(t *testing.T, files map[string][]byte, listLines []string) string {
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
			go handleMockFTPConn(conn, files, listLines)
		}
	}()
	return ln.Addr().String()
}

func handleMockFTPConn(conn net.Conn, files map[string][]byte, listLines []string) {
	defer conn.Close()
	w := bufio.NewWriter(conn)
	write := func(s string) {
		_, _ = w.WriteString(s + "\r\n")
		_ = w.Flush()
	}
	write("220 Mock FTP ready")
	sc := bufio.NewScanner(conn)
	var dataLn net.Listener
	defer func() {
		if dataLn != nil {
			_ = dataLn.Close()
		}
	}()
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		cmd, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(cmd) {
		case "USER":
			write("331 Password required")
		case "PASS":
			if arg == "bad" {
				write("530 Login incorrect")
			} else {
				write("230 Logged in")
			}
		case "TYPE":
			write("200 Type set to I")
		case "EPSV":
			if dataLn != nil {
				_ = dataLn.Close()
			}
			var err error
			dataLn, err = net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				write("425 Can't open data connection")
				continue
			}
			port := dataLn.Addr().(*net.TCPAddr).Port
			write(fmt.Sprintf("229 Entering Extended Passive Mode (|||%d|)", port))
		case "LIST":
			if dataLn == nil {
				write("425 Use EPSV first")
				continue
			}
			write("150 Opening data connection")
			dc, err := dataLn.Accept()
			_ = dataLn.Close()
			dataLn = nil
			if err == nil {
				for _, l := range listLines {
					_, _ = dc.Write([]byte(l + "\r\n"))
				}
				_ = dc.Close()
			}
			write("226 Transfer complete")
		case "RETR":
			data, ok := files[arg]
			if !ok {
				write("550 File not found")
				continue
			}
			if dataLn == nil {
				write("425 Use EPSV first")
				continue
			}
			write("150 Opening binary mode data connection")
			dc, err := dataLn.Accept()
			_ = dataLn.Close()
			dataLn = nil
			if err == nil {
				_, _ = dc.Write(data)
				_ = dc.Close()
			}
			write("226 Transfer complete")
		case "QUIT":
			write("221 Goodbye")
			return
		default:
			write("502 Not implemented")
		}
	}
}

func TestFTPClientListAndRetrieve(t *testing.T) {
	files := map[string][]byte{
		"MacPaint 2.0.sit": []byte("hello macpaint payload"),
	}
	list := []string{
		"total 4",
		"drwxr-xr-x 2 mirror mirror 4096 Jan 02 2024 Apps",
		"-rw-r--r-- 1 mirror mirror 22 Dec 31 2025 MacPaint 2.0.sit",
		"-rw-r--r-- 1 mirror mirror 10 Dec 31 2025 .",
		"-rw-r--r-- 1 mirror mirror 10 Dec 31 2025 ..",
	}
	addr := startMockFTP(t, files, list)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Private IP must be rejected by default.
	if _, err := DialFTP(ctx, addr, FTPOptions{AllowPrivate: false}); !errors.Is(err, ErrPrivateIP) {
		t.Fatalf("expected ErrPrivateIP, got %v", err)
	}

	c, err := DialFTP(ctx, addr, FTPOptions{AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Login(ctx, "mirror", "mirror"); err != nil {
		t.Fatal(err)
	}
	entries, err := c.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d: %+v", len(entries), entries)
	}
	if !entries[0].IsDir || entries[0].Name != "Apps" {
		t.Fatalf("unexpected entry 0: %+v", entries[0])
	}
	if entries[1].IsDir || entries[1].Name != "MacPaint 2.0.sit" || entries[1].Size != 22 {
		t.Fatalf("unexpected entry 1: %+v", entries[1])
	}

	var buf bytes.Buffer
	n, err := c.Retrieve(ctx, "MacPaint 2.0.sit", &buf, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if n != 22 || buf.String() != "hello macpaint payload" {
		t.Fatalf("got %d %q", n, buf.String())
	}

	// Enforce MaxBytes.
	buf.Reset()
	if _, err := c.Retrieve(ctx, "MacPaint 2.0.sit", &buf, 5); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}
}

func TestParsePASVAndEPSV(t *testing.T) {
	if p, ok := parseEPSVPort("229 Entering Extended Passive Mode (|||54321|)"); !ok || p != 54321 {
		t.Fatalf("EPSV got %d %v", p, ok)
	}
	if h, p, ok := parsePASVAddr("227 Entering Passive Mode (192,0,2,10,195,80)"); !ok || h != "192.0.2.10" || p != 195*256+80 {
		t.Fatalf("PASV got %s %d %v", h, p, ok)
	}
}
