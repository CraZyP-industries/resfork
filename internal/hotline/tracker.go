package hotline

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/CraZyP-industries/resfork/internal/remote"
)

// TrackerServer describes one Hotline server returned by a tracker.
type TrackerServer struct {
	IP          string
	Port        uint16
	Users       uint16
	Name        string
	Description string
}

// Address returns host:port for dialing this server.
func (s TrackerServer) Address() string {
	return net.JoinHostPort(s.IP, fmt.Sprintf("%d", s.Port))
}

// QueryTracker connects to a Hotline tracker (default TCP port 5498) and
// returns its current server list.
func QueryTracker(ctx context.Context, addr string, timeout time.Duration, allowPrivate bool) ([]TrackerServer, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, "5498")
	}
	conn, err := remote.DialContext(ctx, "tcp", addr, timeout, allowPrivate)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	// Send HTRK v1 request (6 bytes).
	req := []byte{'H', 'T', 'R', 'K', 0x00, 0x01}
	if _, err := conn.Write(req); err != nil {
		return nil, fmt.Errorf("sending tracker handshake: %w", err)
	}

	// Read 6-byte reply header: HTRK + version.
	var hdr [6]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return nil, fmt.Errorf("reading tracker header: %w", err)
	}
	if string(hdr[0:4]) != magicHTRK {
		return nil, fmt.Errorf("unexpected tracker magic %q", string(hdr[0:4]))
	}

	// Read 8-byte server list header: msgType(2), msgSize(2), count(2), count2(2).
	var lhdr [8]byte
	if _, err := io.ReadFull(conn, lhdr[:]); err != nil {
		return nil, fmt.Errorf("reading tracker list header: %w", err)
	}
	msgType := binary.BigEndian.Uint16(lhdr[0:2])
	if msgType != 1 {
		return nil, fmt.Errorf("unexpected tracker message type %d", msgType)
	}
	count := int(binary.BigEndian.Uint16(lhdr[4:6]))
	if count > 10000 {
		return nil, fmt.Errorf("tracker returned unreasonable server count %d", count)
	}

	servers := make([]TrackerServer, 0, count)
	for i := 0; i < count; i++ {
		var rec [11]byte
		if _, err := io.ReadFull(conn, rec[:]); err != nil {
			if len(servers) > 0 {
				break
			}
			return nil, fmt.Errorf("reading tracker server %d: %w", i, err)
		}
		ip := net.IPv4(rec[0], rec[1], rec[2], rec[3]).String()
		port := binary.BigEndian.Uint16(rec[4:6])
		users := binary.BigEndian.Uint16(rec[6:8])
		nameLen := int(rec[10])
		nameBuf := make([]byte, nameLen)
		if nameLen > 0 {
			if _, err := io.ReadFull(conn, nameBuf); err != nil {
				break
			}
		}
		var descLenBuf [1]byte
		if _, err := io.ReadFull(conn, descLenBuf[:]); err != nil {
			break
		}
		descLen := int(descLenBuf[0])
		descBuf := make([]byte, descLen)
		if descLen > 0 {
			if _, err := io.ReadFull(conn, descBuf); err != nil {
				break
			}
		}
		servers = append(servers, TrackerServer{
			IP:          ip,
			Port:        port,
			Users:       users,
			Name:        string(nameBuf),
			Description: string(descBuf),
		})
	}
	return servers, nil
}
