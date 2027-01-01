package hotline

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/remote"
)

// Options configures a Hotline client connection.
type Options struct {
	Timeout      time.Duration
	AllowPrivate bool
	ClientName   string
}

// FileEntry describes one file or folder returned by GetFileNameList (200).
type FileEntry struct {
	Name    string
	Type    string
	Creator string
	Size    uint32
	IsDir   bool
}

// FolderDownloadOptions controls recursive folder downloads.
type FolderDownloadOptions struct {
	MaxTotalBytes int64
	MaxFiles      int
	MaxDepth      int
	Spacing       time.Duration
	Backend       string
	Force         bool
}

// FolderDownloadSummary reports what DownloadFolder wrote.
type FolderDownloadSummary struct {
	Files      int
	Dirs       int
	TotalBytes int64
	Paths      []string
}

// Client is a clean-room Hotline v1 client.
type Client struct {
	conn          net.Conn
	host          string
	port          int
	timeout       time.Duration
	allowPrivate  bool
	clientName    string
	nextID        uint32
	ServerVersion uint16
	ServerName    string
}

// Dial connects to a Hotline server at addr (host[:port], default port 5500)
// and completes the TRTP session handshake.
func Dial(ctx context.Context, addr string, opts Options) (*Client, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
		portStr = "5500"
		addr = net.JoinHostPort(host, portStr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65534 {
		return nil, fmt.Errorf("invalid hotline port %q", portStr)
	}
	conn, err := remote.DialContext(ctx, "tcp", addr, timeout, opts.AllowPrivate)
	if err != nil {
		return nil, err
	}
	c := &Client{
		conn:         conn,
		host:         host,
		port:         port,
		timeout:      timeout,
		allowPrivate: opts.AllowPrivate,
		clientName:   opts.ClientName,
		nextID:       1,
	}
	if c.clientName == "" {
		c.clientName = "ResFork"
	}
	c.setDeadline(ctx, timeout)

	// Send TRTP handshake (12 bytes): 'TRTP', subProto=0, version=1, subVersion=2.
	var hello [12]byte
	copy(hello[0:4], magicTRTP)
	copy(hello[4:8], "HOTL")
	binary.BigEndian.PutUint16(hello[8:10], 1)
	binary.BigEndian.PutUint16(hello[10:12], 2)
	if _, err := conn.Write(hello[:]); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("sending hotline handshake: %w", err)
	}
	var reply [8]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("reading hotline handshake reply: %w", err)
	}
	if string(reply[0:4]) != magicTRTP {
		_ = conn.Close()
		return nil, fmt.Errorf("unexpected hotline handshake magic %q", string(reply[0:4]))
	}
	if code := binary.BigEndian.Uint32(reply[4:8]); code != 0 {
		_ = conn.Close()
		return nil, fmt.Errorf("hotline server rejected handshake (code %d)", code)
	}
	return c, nil
}

// Close closes the Hotline control connection.
func (c *Client) Close() error {
	if c.conn != nil {
		err := c.conn.Close()
		c.conn = nil
		return err
	}
	return nil
}

func (c *Client) setDeadline(ctx context.Context, d time.Duration) {
	if dl, ok := ctx.Deadline(); ok {
		_ = c.conn.SetDeadline(dl)
		return
	}
	_ = c.conn.SetDeadline(time.Now().Add(d))
}

func (c *Client) call(ctx context.Context, typ uint16, fields []field) (transaction, error) {
	c.setDeadline(ctx, c.timeout)
	id := c.nextID
	c.nextID++
	req := transaction{
		Type:   typ,
		ID:     id,
		Fields: fields,
	}
	if err := writeTransaction(c.conn, req); err != nil {
		return transaction{}, err
	}
	for {
		c.setDeadline(ctx, c.timeout)
		resp, err := readTransaction(c.conn)
		if err != nil {
			return transaction{}, err
		}
		if resp.IsReply == 1 && resp.ID == id {
			if resp.ErrorCode != 0 {
				msg := ""
				if b, ok := resp.getField(fieldErrorText); ok {
					msg = strings.TrimSpace(string(b))
				}
				if msg != "" {
					return resp, fmt.Errorf("hotline error %d: %s", resp.ErrorCode, msg)
				}
				return resp, fmt.Errorf("hotline error %d", resp.ErrorCode)
			}
			return resp, nil
		}
		// Ignore unsolicited server notifications (ShowAgreement, Banner, UserAccess, Chat).
	}
}

// Login authenticates with the Hotline server (empty login/password = guest).
func (c *Client) Login(ctx context.Context, login, password string) error {
	fields := []field{
		binField(fieldUserLogin, xorEncode(login)),
		binField(fieldUserPassword, xorEncode(password)),
		intField(fieldVersion, 185),
		strField(fieldUserName, c.clientName),
		intField(fieldUserIconID, 0),
	}
	resp, err := c.call(ctx, tranLogin, fields)
	if err != nil {
		return fmt.Errorf("hotline login failed: %w", err)
	}
	if b, ok := resp.getField(fieldVersion); ok {
		c.ServerVersion = uint16(decodeUint(b))
	}
	if b, ok := resp.getField(fieldServerName); ok {
		c.ServerName = strings.TrimSpace(string(b))
	}
	if c.ServerVersion >= 151 {
		// Send Agreed (121) to complete login on v1.5+ servers (like Mobius).
		_, _ = c.call(ctx, tranAgreed, []field{
			strField(fieldUserName, c.clientName),
			intField(fieldUserIconID, 0),
		})
	} else {
		// Classic v1.2.3 servers expect SetClientUserInfo (304) without a reply.
		c.setDeadline(ctx, c.timeout)
		id := c.nextID
		c.nextID++
		_ = writeTransaction(c.conn, transaction{
			Type: tranSetClientUserInf,
			ID:   id,
			Fields: []field{
				strField(fieldUserName, c.clientName),
				intField(fieldUserIconID, 0),
			},
		})
	}
	return nil
}

// ListFiles lists files and folders in folderPath (nil/empty for server root).
func (c *Client) ListFiles(ctx context.Context, folderPath []string) ([]FileEntry, error) {
	var fields []field
	if len(folderPath) > 0 {
		fp, err := EncodeFilePath(folderPath)
		if err != nil {
			return nil, err
		}
		fields = append(fields, binField(fieldFilePath, fp))
	}
	resp, err := c.call(ctx, tranGetFileNameList, fields)
	if err != nil {
		return nil, err
	}
	raws := resp.getAllFields(fieldFileNameWithInfo)
	entries := make([]FileEntry, 0, len(raws))
	for _, b := range raws {
		if len(b) < 20 {
			continue
		}
		typ := string(b[0:4])
		creator := string(b[4:8])
		size := binary.BigEndian.Uint32(b[8:12])
		nameSize := int(binary.BigEndian.Uint16(b[18:20]))
		if 20+nameSize > len(b) {
			nameSize = len(b) - 20
		}
		name := string(b[20 : 20+nameSize])
		if name == "" || name == "." || name == ".." {
			continue
		}
		entries = append(entries, FileEntry{
			Name:    name,
			Type:    typ,
			Creator: creator,
			Size:    size,
			IsDir:   typ == "fldr",
		})
	}
	return entries, nil
}

// DownloadFile downloads one file and returns its decoded FILP object
// (including data fork, resource fork, Type, Creator, and Finder flags).
func (c *Client) DownloadFile(ctx context.Context, folderPath []string, fileName string, maxBytes int64) (*FlatFile, error) {
	if strings.TrimSpace(fileName) == "" {
		return nil, errors.New("hotline file name is empty")
	}
	fields := []field{strField(fieldFileName, fileName)}
	if len(folderPath) > 0 {
		fp, err := EncodeFilePath(folderPath)
		if err != nil {
			return nil, err
		}
		fields = append(fields, binField(fieldFilePath, fp))
	}
	resp, err := c.call(ctx, tranDownloadFile, fields)
	if err != nil {
		return nil, err
	}
	refBytes, ok := resp.getField(fieldRefNum)
	if !ok {
		return nil, errors.New("hotline server did not return a transfer reference number")
	}
	refNum := decodeUint(refBytes)
	if szBytes, ok := resp.getField(fieldTransferSize); ok && maxBytes > 0 {
		if int64(decodeUint(szBytes)) > maxBytes+65536 {
			return nil, fmt.Errorf("%w (transfer size %d, limit %d)", ErrTooLarge, decodeUint(szBytes), maxBytes)
		}
	}

	// Open transfer connection to basePort + 1.
	xferAddr := net.JoinHostPort(c.host, strconv.Itoa(c.port+1))
	xconn, err := remote.DialContext(ctx, "tcp", xferAddr, c.timeout, c.allowPrivate)
	if err != nil {
		return nil, fmt.Errorf("connecting to hotline transfer port %s: %w", xferAddr, err)
	}
	defer xconn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = xconn.SetDeadline(dl)
	} else {
		_ = xconn.SetDeadline(time.Now().Add(10 * time.Minute))
	}

	var htxf [16]byte
	copy(htxf[0:4], magicHTXF)
	binary.BigEndian.PutUint32(htxf[4:8], refNum)
	if _, err := xconn.Write(htxf[:]); err != nil {
		return nil, fmt.Errorf("sending HTXF header: %w", err)
	}
	return ParseFILP(xconn, maxBytes)
}

// WriteFlatFile saves a decoded Hotline FlatFile to destPath, preserving its
// data fork, resource fork, Type/Creator, and Finder flags using the given
// ResFork storage backend (xattr, appledouble, or dotunderscore).
func WriteFlatFile(destPath string, ff *FlatFile, backend string, force bool) (int64, error) {
	if _, err := os.Lstat(destPath); err == nil && !force {
		return 0, fmt.Errorf("destination %s already exists", destPath)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return 0, err
	}
	if err := fork.WriteOutput(destPath, ff.DataFork, 0o644, force); err != nil {
		return 0, err
	}
	var m fork.Meta
	if ff.Type != ([4]byte{}) || ff.Creator != ([4]byte{}) || ff.FinderFlags != 0 {
		m.HasFinder = true
		copy(m.FinderInfo.Raw[0:4], ff.Type[:])
		copy(m.FinderInfo.Raw[4:8], ff.Creator[:])
		binary.BigEndian.PutUint16(m.FinderInfo.Raw[8:10], ff.FinderFlags)
	}
	if len(ff.ResourceFork) > 0 {
		m.HasResource = true
		m.ResourceFork = ff.ResourceFork
	}
	if m.HasFinder || m.HasResource {
		want := backend
		if want == "" {
			want = fork.BackendXattr
		}
		be, st, err := fork.ChooseBackend(destPath, want)
		if err != nil {
			// Fallback to appledouble if xattr is unsupported on this filesystem.
			be, st = fork.BackendAppleDouble, fork.StyleAppleDouble
		}
		if be == fork.BackendXattr {
			if err := fork.WriteXattrMeta(destPath, m); err != nil {
				return int64(len(ff.DataFork)), fmt.Errorf("saving xattr forks for %s: %w", destPath, err)
			}
		} else {
			if err := fork.WriteSidecar(destPath, st, m); err != nil {
				return int64(len(ff.DataFork)), fmt.Errorf("saving sidecar forks for %s: %w", destPath, err)
			}
		}
	}
	return int64(len(ff.DataFork)), nil
}

// DownloadFolder recursively downloads a Hotline folder and all subfolders into
// destDir, preserving data forks, resource forks, Type/Creator, and Finder flags.
func (c *Client) DownloadFolder(ctx context.Context, folderPath []string, destDir string, opts FolderDownloadOptions) (FolderDownloadSummary, error) {
	if opts.MaxFiles <= 0 {
		opts.MaxFiles = 500
	}
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 16
	}
	if opts.MaxTotalBytes <= 0 {
		opts.MaxTotalBytes = 512 << 20
	}
	var summary FolderDownloadSummary
	var walk func(remotePath []string, localDir string, depth int) error
	walk = func(remotePath []string, localDir string, depth int) error {
		if depth > opts.MaxDepth {
			return fmt.Errorf("hotline folder exceeds max depth %d", opts.MaxDepth)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.MkdirAll(localDir, 0o755); err != nil {
			return err
		}
		summary.Dirs++
		if opts.Spacing > 0 && depth > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(opts.Spacing):
			}
		}
		entries, err := c.ListFiles(ctx, remotePath)
		if err != nil {
			return err
		}
		for _, e := range entries {
			safe, ok := cleanHotlineName(e.Name)
			if !ok {
				continue
			}
			target := filepath.Join(localDir, safe)
			if e.IsDir {
				sub := append(append([]string(nil), remotePath...), e.Name)
				if err := walk(sub, target, depth+1); err != nil {
					return err
				}
				continue
			}
			if summary.Files >= opts.MaxFiles {
				return fmt.Errorf("hotline folder exceeds max file count (%d)", opts.MaxFiles)
			}
			remaining := opts.MaxTotalBytes - summary.TotalBytes
			if remaining <= 0 {
				return fmt.Errorf("%w (folder limit %d bytes)", ErrTooLarge, opts.MaxTotalBytes)
			}
			if opts.Spacing > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(opts.Spacing):
				}
			}
			ff, err := c.DownloadFile(ctx, remotePath, e.Name, remaining)
			if err != nil {
				return fmt.Errorf("downloading %s: %w", e.Name, err)
			}
			// Fallback to listing Type/Creator if FILP INFO left them blank.
			if ff.Type == ([4]byte{}) && len(e.Type) == 4 && e.Type != "fldr" {
				copy(ff.Type[:], e.Type)
			}
			if ff.Creator == ([4]byte{}) && len(e.Creator) == 4 {
				copy(ff.Creator[:], e.Creator)
			}
			n, err := WriteFlatFile(target, ff, opts.Backend, opts.Force)
			if err != nil {
				return err
			}
			summary.Files++
			summary.TotalBytes += n + int64(len(ff.ResourceFork))
			summary.Paths = append(summary.Paths, target)
		}
		return nil
	}
	if err := walk(folderPath, destDir, 0); err != nil {
		return summary, err
	}
	return summary, nil
}

func cleanHotlineName(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "." || raw == ".." {
		return "", false
	}
	if strings.ContainsAny(raw, "/\\\x00") {
		return "", false
	}
	return raw, true
}
