package hotline

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/remote"
)

func buildFILPFixture(typ, creator string, flags uint16, name string, data, rsrc []byte) []byte {
	var info bytes.Buffer
	info.WriteString("AMAC")
	info.WriteString(typ)
	info.WriteString(creator)
	var f32 [4]byte
	binary.BigEndian.PutUint32(f32[:], uint32(flags))
	info.Write(f32[:])
	info.Write(make([]byte, 4+32+8+8+2)) // platform flags + rsvd + dates + script
	var nlen [2]byte
	binary.BigEndian.PutUint16(nlen[:], uint16(len(name)))
	info.Write(nlen[:])
	info.WriteString(name)
	info.Write([]byte{0, 0}) // comment size 0

	forkCount := uint16(2)
	if len(rsrc) > 0 {
		forkCount = 3
	}
	var out bytes.Buffer
	out.WriteString("FILP")
	out.Write([]byte{0, 1}) // version 1
	out.Write(make([]byte, 16))
	var fc [2]byte
	binary.BigEndian.PutUint16(fc[:], forkCount)
	out.Write(fc[:])

	writeFork := func(kind string, payload []byte) {
		out.WriteString(kind)
		out.Write(make([]byte, 8)) // comp + rsvd
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(payload)))
		out.Write(sz[:])
		out.Write(payload)
	}
	writeFork("INFO", info.Bytes())
	writeFork("DATA", data)
	if len(rsrc) > 0 {
		writeFork("MACR", rsrc)
	}
	return out.Bytes()
}

func TestParseFILPAndWriteFlatFile(t *testing.T) {
	raw := buildFILPFixture("APPL", "MPNT", 0x0100, "MacPaint", []byte("data-fork"), []byte("rsrc-fork-bytes"))
	ff, err := ParseFILP(bytes.NewReader(raw), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(ff.Type[:]) != "APPL" || string(ff.Creator[:]) != "MPNT" || ff.FinderFlags != 0x0100 {
		t.Fatalf("unexpected meta: %+v", ff)
	}
	if string(ff.DataFork) != "data-fork" || string(ff.ResourceFork) != "rsrc-fork-bytes" {
		t.Fatalf("unexpected forks: data=%q rsrc=%q", ff.DataFork, ff.ResourceFork)
	}

	dir := t.TempDir()
	dst := filepath.Join(dir, "MacPaint")
	if _, err := WriteFlatFile(dst, ff, fork.BackendAppleDouble, false); err != nil {
		t.Fatal(err)
	}
	gotData, err := os.ReadFile(dst)
	if err != nil || string(gotData) != "data-fork" {
		t.Fatalf("data fork mismatch: %q %v", gotData, err)
	}
	obj, err := fork.Load(dst)
	if err != nil {
		t.Fatal(err)
	}
	m := obj.Meta; if string(m.FinderInfo.Type()) != "APPL" || string(m.FinderInfo.Creator()) != "MPNT" {
		t.Fatalf("type/creator mismatch: %q/%q", m.FinderInfo.Type(), m.FinderInfo.Creator())
	}
	if string(m.ResourceFork) != "rsrc-fork-bytes" {
		t.Fatalf("resource fork mismatch: %q", m.ResourceFork)
	}
}

func TestQueryTrackerMock(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var req [6]byte
		if _, err := io.ReadFull(conn, req[:]); err != nil {
			return
		}
		var body bytes.Buffer
		body.Write([]byte{198, 51, 100, 7}) // IP
		body.Write([]byte{0x15, 0x7c})      // port 5500
		body.Write([]byte{0, 3})            // 3 users
		body.Write([]byte{0, 0})            // unused
		body.WriteByte(byte(len("MacArchive")))
		body.WriteString("MacArchive")
		body.WriteByte(byte(len("Classic Mac files")))
		body.WriteString("Classic Mac files")

		var resp bytes.Buffer
		resp.WriteString("HTRK")
		resp.Write([]byte{0, 1}) // version 1
		resp.Write([]byte{0, 1}) // msgType 1
		var sz [2]byte
		binary.BigEndian.PutUint16(sz[:], uint16(4+body.Len()))
		resp.Write(sz[:])
		resp.Write([]byte{0, 1, 0, 1}) // count, count
		resp.Write(body.Bytes())
		_, _ = conn.Write(resp.Bytes())
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := QueryTracker(ctx, ln.Addr().String(), time.Second, false); !errors.Is(err, remote.ErrPrivateIP) {
		t.Fatalf("expected ErrPrivateIP, got %v", err)
	}
	servers, err := QueryTracker(ctx, ln.Addr().String(), time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].Name != "MacArchive" || servers[0].Port != 5500 || servers[0].Users != 3 {
		t.Fatalf("unexpected servers: %+v", servers)
	}
}

func TestHotlineClientListAndFolderDownloadMock(t *testing.T) {
	// Bind two consecutive TCP ports: base and base+1.
	var baseLn, xferLn net.Listener
	var basePort int
	for p := 25500; p < 25600; p += 2 {
		l1, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", itoa(p)))
		if err != nil {
			continue
		}
		l2, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", itoa(p+1)))
		if err != nil {
			_ = l1.Close()
			continue
		}
		baseLn, xferLn, basePort = l1, l2, p
		break
	}
	if baseLn == nil {
		t.Fatal("could not allocate consecutive ports")
	}
	defer baseLn.Close()
	defer xferLn.Close()

	filpMap := map[uint32][]byte{
		101: buildFILPFixture("TEXT", "ttxt", 0, "ReadMe", []byte("hello hotline"), nil),
		102: buildFILPFixture("APPL", "GAME", 0x0100, "SpaceApp", []byte("app-data"), []byte("app-rsrc")),
	}
	go func() {
		for {
			xc, err := xferLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var h [16]byte
				if _, err := io.ReadFull(c, h[:]); err != nil {
					return
				}
				ref := binary.BigEndian.Uint32(h[4:8])
				if payload, ok := filpMap[ref]; ok {
					_, _ = c.Write(payload)
				}
			}(xc)
		}
	}()

	makeFileEntry := func(typ, creator string, sz uint32, name string) []byte {
		var b bytes.Buffer
		b.WriteString(typ)
		b.WriteString(creator)
		var s [4]byte
		binary.BigEndian.PutUint32(s[:], sz)
		b.Write(s[:])
		b.Write(make([]byte, 6))
		var nl [2]byte
		binary.BigEndian.PutUint16(nl[:], uint16(len(name)))
		b.Write(nl[:])
		b.WriteString(name)
		return b.Bytes()
	}

	go func() {
		conn, err := baseLn.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var hello [12]byte
		if _, err := io.ReadFull(conn, hello[:]); err != nil {
			return
		}
		_, _ = conn.Write([]byte{'T', 'R', 'T', 'P', 0, 0, 0, 0})
		for {
			req, err := readTransaction(conn)
			if err != nil {
				return
			}
			switch req.Type {
			case tranLogin:
				_ = writeTransaction(conn, transaction{
					IsReply: 1, ID: req.ID,
					Fields: []field{intField(fieldVersion, 185), strField(fieldServerName, "TestHL")},
				})
			case tranAgreed:
				_ = writeTransaction(conn, transaction{IsReply: 1, ID: req.ID})
			case tranGetFileNameList:
				fp, hasFP := req.getField(fieldFilePath)
				var flds []field
				if !hasFP || len(fp) == 0 {
					flds = []field{
						binField(fieldFileNameWithInfo, makeFileEntry("fldr", "\x00\x00\x00\x00", 1, "Games")),
						binField(fieldFileNameWithInfo, makeFileEntry("TEXT", "ttxt", 13, "ReadMe")),
					}
				} else {
					flds = []field{
						binField(fieldFileNameWithInfo, makeFileEntry("APPL", "GAME", 8, "SpaceApp")),
					}
				}
				_ = writeTransaction(conn, transaction{IsReply: 1, ID: req.ID, Fields: flds})
			case tranDownloadFile:
				nameB, _ := req.getField(fieldFileName)
				ref := uint32(101)
				if string(nameB) == "SpaceApp" {
					ref = 102
				}
				_ = writeTransaction(conn, transaction{
					IsReply: 1, ID: req.ID,
					Fields: []field{intField(fieldRefNum, ref), intField(fieldTransferSize, uint32(len(filpMap[ref])))},
				})
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	addr := net.JoinHostPort("127.0.0.1", itoa(basePort))
	c, err := Dial(ctx, addr, Options{AllowPrivate: true, ClientName: "ResFork/test"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Login(ctx, "", ""); err != nil {
		t.Fatal(err)
	}
	if c.ServerName != "TestHL" {
		t.Fatalf("unexpected server name %q", c.ServerName)
	}
	root, err := c.ListFiles(ctx, nil)
	if err != nil || len(root) != 2 {
		t.Fatalf("root list: %+v %v", root, err)
	}
	outDir := filepath.Join(t.TempDir(), "dl")
	sum, err := c.DownloadFolder(ctx, nil, outDir, FolderDownloadOptions{
		Backend: fork.BackendAppleDouble,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Files != 2 || sum.Dirs != 2 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	appPath := filepath.Join(outDir, "Games", "SpaceApp")
	obj, err := fork.Load(appPath)
	if err != nil {
		t.Fatal(err)
	}
	m := obj.Meta; if string(m.FinderInfo.Type()) != "APPL" || string(m.FinderInfo.Creator()) != "GAME" || string(m.ResourceFork) != "app-rsrc" {
		t.Fatalf("folder download lost forks/meta: %+v", m)
	}
}

func itoa(n int) string {
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
