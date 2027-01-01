package remote

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

// ErrTooLarge is returned when a retrieved file exceeds MaxBytes.
var ErrTooLarge = errors.New("file exceeds maximum allowed size")

// FTPOptions configures an FTP client connection.
type FTPOptions struct {
	Timeout      time.Duration
	AllowPrivate bool
}

// FTPEntry describes one file or directory returned by FTP LIST.
type FTPEntry struct {
	Name    string
	Size    int64
	IsDir   bool
	ModTime string
}

// FTPClient is a minimal, passive-mode FTP client using only the Go standard library.
type FTPClient struct {
	conn         net.Conn
	tp           *textproto.Conn
	host         string
	timeout      time.Duration
	allowPrivate bool
}

// DialFTP connects to an FTP server at addr (host:port) and reads the greeting.
func DialFTP(ctx context.Context, addr string, opts FTPOptions) (*FTPClient, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
		port = "21"
		addr = net.JoinHostPort(host, port)
	}
	conn, err := DialContext(ctx, "tcp", addr, timeout, opts.AllowPrivate)
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}
	tp := textproto.NewConn(conn)
	c := &FTPClient{
		conn:         conn,
		tp:           tp,
		host:         host,
		timeout:      timeout,
		allowPrivate: opts.AllowPrivate,
	}
	code, msg, err := tp.ReadResponse(220)
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("ftp greeting failed (%d %s): %w", code, msg, err)
	}
	return c, nil
}

// Login authenticates with USER/PASS and switches to binary mode (TYPE I).
func (c *FTPClient) Login(ctx context.Context, user, pass string) error {
	if user == "" {
		user = "anonymous"
	}
	c.setDeadline(ctx, c.timeout)
	code, msg, err := c.cmd("USER %s", user)
	if err != nil {
		return err
	}
	if code == 331 {
		code, msg, err = c.cmd("PASS %s", pass)
		if err != nil {
			return err
		}
	}
	if code != 230 && code != 202 {
		return fmt.Errorf("ftp login refused (%d %s)", code, strings.TrimSpace(msg))
	}
	if code, msg, err := c.cmd("TYPE I"); err != nil {
		return err
	} else if code < 200 || code >= 300 {
		return fmt.Errorf("ftp TYPE I failed (%d %s)", code, strings.TrimSpace(msg))
	}
	return nil
}

// List returns the directory entries at path (empty string for current directory).
func (c *FTPClient) List(ctx context.Context, dirPath string) ([]FTPEntry, error) {
	dataConn, err := c.openPassive(ctx)
	if err != nil {
		return nil, err
	}
	defer dataConn.Close()

	c.setDeadline(ctx, c.timeout)
	var listCmd string
	if strings.TrimSpace(dirPath) == "" || dirPath == "/" || dirPath == "." {
		listCmd = "LIST"
	} else {
		if strings.ContainsAny(dirPath, "\r\n") {
			return nil, errors.New("ftp path contains invalid characters")
		}
		listCmd = "LIST " + dirPath
	}
	code, msg, err := c.cmd("%s", listCmd)
	if err != nil {
		return nil, err
	}
	if code != 150 && code != 125 {
		return nil, fmt.Errorf("ftp LIST failed (%d %s)", code, strings.TrimSpace(msg))
	}

	if dl, ok := ctx.Deadline(); ok {
		_ = dataConn.SetReadDeadline(dl)
	} else {
		_ = dataConn.SetReadDeadline(time.Now().Add(2 * time.Minute))
	}
	var entries []FTPEntry
	sc := bufio.NewScanner(io.LimitReader(dataConn, 32<<20))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(strings.ToLower(line), "total ") {
			continue
		}
		if e, ok := ParseFTPListLine(line); ok {
			if e.Name == "." || e.Name == ".." {
				continue
			}
			entries = append(entries, e)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading ftp LIST: %w", err)
	}
	_ = dataConn.Close()

	c.setDeadline(ctx, c.timeout)
	code, msg, err = c.tp.ReadResponse(2)
	if err != nil {
		return nil, fmt.Errorf("ftp LIST completion (%d %s): %w", code, strings.TrimSpace(msg), err)
	}
	return entries, nil
}

// Retrieve downloads filePath into w, returning the number of bytes written.
// If maxBytes > 0 and the transfer exceeds maxBytes, ErrTooLarge is returned.
func (c *FTPClient) Retrieve(ctx context.Context, filePath string, w io.Writer, maxBytes int64) (int64, error) {
	if strings.TrimSpace(filePath) == "" || strings.ContainsAny(filePath, "\r\n") {
		return 0, errors.New("invalid ftp file path")
	}
	dataConn, err := c.openPassive(ctx)
	if err != nil {
		return 0, err
	}
	defer dataConn.Close()

	c.setDeadline(ctx, c.timeout)
	code, msg, err := c.cmd("RETR %s", filePath)
	if err != nil {
		return 0, err
	}
	if code != 150 && code != 125 {
		return 0, fmt.Errorf("ftp RETR failed (%d %s)", code, strings.TrimSpace(msg))
	}

	if dl, ok := ctx.Deadline(); ok {
		_ = dataConn.SetReadDeadline(dl)
	} else {
		_ = dataConn.SetReadDeadline(time.Now().Add(10 * time.Minute))
	}

	var src io.Reader = dataConn
	if maxBytes > 0 {
		src = io.LimitReader(dataConn, maxBytes+1)
	}
	n, copyErr := io.Copy(w, src)
	if maxBytes > 0 && n > maxBytes {
		_ = dataConn.Close()
		return n, fmt.Errorf("%w (limit %d bytes)", ErrTooLarge, maxBytes)
	}
	if copyErr != nil {
		return n, fmt.Errorf("reading ftp file: %w", copyErr)
	}
	_ = dataConn.Close()

	c.setDeadline(ctx, c.timeout)
	code, msg, err = c.tp.ReadResponse(2)
	if err != nil {
		return n, fmt.Errorf("ftp RETR completion (%d %s): %w", code, strings.TrimSpace(msg), err)
	}
	return n, nil
}

// Close sends QUIT (best-effort) and closes the control connection.
func (c *FTPClient) Close() error {
	if c.tp != nil {
		_ = c.conn.SetDeadline(time.Now().Add(2 * time.Second))
		_, _, _ = c.cmd("QUIT")
		err := c.tp.Close()
		c.tp = nil
		return err
	}
	return nil
}

func (c *FTPClient) setDeadline(ctx context.Context, d time.Duration) {
	if dl, ok := ctx.Deadline(); ok {
		_ = c.conn.SetDeadline(dl)
		return
	}
	_ = c.conn.SetDeadline(time.Now().Add(d))
}

func (c *FTPClient) cmd(format string, args ...any) (int, string, error) {
	id, err := c.tp.Cmd(format, args...)
	if err != nil {
		return 0, "", err
	}
	c.tp.StartResponse(id)
	defer c.tp.EndResponse(id)
	return c.tp.ReadResponse(0)
}

func (c *FTPClient) openPassive(ctx context.Context) (net.Conn, error) {
	c.setDeadline(ctx, c.timeout)
	// Try EPSV first (RFC 2428).
	if code, msg, err := c.cmd("EPSV"); err == nil && code == 229 {
		if port, ok := parseEPSVPort(msg); ok {
			addr := net.JoinHostPort(c.host, strconv.Itoa(port))
			return DialContext(ctx, "tcp", addr, c.timeout, c.allowPrivate)
		}
	}
	// Fallback to PASV.
	code, msg, err := c.cmd("PASV")
	if err != nil {
		return nil, err
	}
	if code != 227 {
		return nil, fmt.Errorf("ftp PASV failed (%d %s)", code, strings.TrimSpace(msg))
	}
	host, port, ok := parsePASVAddr(msg)
	if !ok {
		return nil, fmt.Errorf("ftp PASV returned unparseable address: %q", msg)
	}
	// If the server returned a private IP for PASV while we connected to a public
	// host, refuse unless allowPrivate is set (DialContext also enforces this).
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	return DialContext(ctx, "tcp", addr, c.timeout, c.allowPrivate)
}

func parseEPSVPort(msg string) (int, bool) {
	start := strings.IndexByte(msg, '(')
	end := strings.IndexByte(msg, ')')
	if start < 0 || end <= start+1 {
		return 0, false
	}
	inside := msg[start+1 : end]
	if len(inside) < 4 {
		return 0, false
	}
	delim := inside[0]
	parts := strings.Split(inside, string(delim))
	if len(parts) < 5 {
		return 0, false
	}
	p, err := strconv.Atoi(parts[3])
	if err != nil || p <= 0 || p > 65535 {
		return 0, false
	}
	return p, true
}

func parsePASVAddr(msg string) (string, int, bool) {
	start := strings.IndexByte(msg, '(')
	end := strings.IndexByte(msg, ')')
	if start < 0 || end <= start+1 {
		return "", 0, false
	}
	parts := strings.Split(msg[start+1:end], ",")
	if len(parts) != 6 {
		return "", 0, false
	}
	var nums [6]int
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 || n > 255 {
			return "", 0, false
		}
		nums[i] = n
	}
	host := fmt.Sprintf("%d.%d.%d.%d", nums[0], nums[1], nums[2], nums[3])
	port := nums[4]*256 + nums[5]
	if port <= 0 || port > 65535 {
		return "", 0, false
	}
	return host, port, true
}

// ParseFTPListLine parses a Unix-style or DOS-style FTP LIST line.
func ParseFTPListLine(line string) (FTPEntry, bool) {
	if len(line) == 0 {
		return FTPEntry{}, false
	}
	// Unix style: drwxr-xr-x 2 user group 4096 Jan 02 2020 filename with spaces
	if (line[0] == '-' || line[0] == 'd' || line[0] == 'l') && len(line) >= 10 {
		isDir := line[0] == 'd'
		fields := splitFieldsN(line, 9)
		if len(fields) == 9 {
			size, _ := strconv.ParseInt(fields[4], 10, 64)
			name := fields[8]
			if line[0] == 'l' {
				if idx := strings.Index(name, " -> "); idx > 0 {
					name = name[:idx]
				}
			}
			mod := fields[5] + " " + fields[6] + " " + fields[7]
			return FTPEntry{Name: name, Size: size, IsDir: isDir, ModTime: mod}, name != ""
		}
	}
	// DOS/IIS style: 01-02-20  12:34PM       <DIR>          Folder Name
	// or             01-02-20  12:34PM               12345 File Name.sit
	fields := splitFieldsN(line, 4)
	if len(fields) == 4 && (strings.Contains(fields[0], "-") || strings.Contains(fields[0], "/")) {
		isDir := strings.EqualFold(fields[2], "<DIR>")
		var size int64
		if !isDir {
			var err error
			size, err = strconv.ParseInt(fields[2], 10, 64)
			if err != nil {
				return FTPEntry{}, false
			}
		}
		return FTPEntry{Name: fields[3], Size: size, IsDir: isDir, ModTime: fields[0] + " " + fields[1]}, fields[3] != ""
	}
	return FTPEntry{}, false
}

// splitFieldsN splits s by ASCII whitespace into at most n fields, preserving
// spaces in the final field.
func splitFieldsN(s string, n int) []string {
	var out []string
	i := 0
	for len(out) < n-1 {
		for i < len(s) && (s[i] == ' ' || s[i] == '	') {
			i++
		}
		if i >= len(s) {
			return out
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '	' {
			i++
		}
		out = append(out, s[start:i])
	}
	for i < len(s) && (s[i] == ' ' || s[i] == '	') {
		i++
	}
	if i < len(s) {
		out = append(out, s[i:])
	}
	return out
}
