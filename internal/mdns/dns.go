// Package mdns implements a minimal, zero-dependency RFC 6762 / RFC 6763
// multicast DNS (Bonjour / DNS-SD) responder for advertising ResFork on a LAN.
package mdns

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
)

const (
	TypeA   uint16 = 1
	TypePTR uint16 = 12
	TypeTXT uint16 = 16
	TypeSRV uint16 = 33
	TypeANY uint16 = 255

	ClassIN uint16 = 1

	flagResponse   uint16 = 0x8400 // QR=1, AA=1
	classCacheMask uint16 = 0x8000 // cache-flush on responses, QU on queries
	classMask      uint16 = 0x7FFF
)

var (
	errShortPacket = errors.New("mdns: packet too short")
	errBadName     = errors.New("mdns: invalid DNS name")
)

// Header is a 12-byte DNS message header.
type Header struct {
	ID      uint16
	Flags   uint16
	QDCount uint16
	ANCount uint16
	NSCount uint16
	ARCount uint16
}

// Question is a parsed DNS question entry.
type Question struct {
	Name    string
	Type    uint16
	Class   uint16
	Unicast bool // RFC 6762 QU bit
}

// Record is a DNS resource record.
type Record struct {
	Name       string
	Type       uint16
	Class      uint16
	CacheFlush bool
	TTL        uint32
	RData      []byte
}

// Message is a parsed DNS packet.
type Message struct {
	Header      Header
	Questions   []Question
	Answers     []Record
	Authorities []Record
	Additionals []Record
}

func (h Header) IsResponse() bool {
	return h.Flags&0x8000 != 0
}

// EncodeName encodes a DNS name (e.g. "_resfork._tcp.local.") into wire format.
func EncodeName(name string) ([]byte, error) {
	trimmed := strings.TrimSuffix(name, ".")
	if trimmed == "" {
		return []byte{0}, nil
	}
	labels := strings.Split(trimmed, ".")
	out := make([]byte, 0, len(trimmed)+2)
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return nil, fmt.Errorf("%w: label %q length %d", errBadName, label, len(label))
		}
		out = append(out, byte(len(label)))
		out = append(out, label...)
	}
	out = append(out, 0)
	if len(out) > 255 {
		return nil, fmt.Errorf("%w: total length %d exceeds 255", errBadName, len(out))
	}
	return out, nil
}

// DecodeName decodes a DNS wire name starting at off, supporting RFC 1035
// compression pointers. It returns the dotted name (with trailing ".") and the
// offset immediately after the name in the packet.
func DecodeName(pkt []byte, off int) (string, int, error) {
	if off < 0 || off >= len(pkt) {
		return "", 0, errShortPacket
	}
	var labels []string
	cur := off
	endOff := -1
	jumps := 0

	for {
		if cur >= len(pkt) {
			return "", 0, errShortPacket
		}
		b := pkt[cur]
		if b == 0 {
			if endOff < 0 {
				endOff = cur + 1
			}
			break
		}
		if b&0xC0 == 0xC0 {
			if cur+1 >= len(pkt) {
				return "", 0, errShortPacket
			}
			ptr := int(binary.BigEndian.Uint16(pkt[cur:cur+2]) & 0x3FFF)
			if ptr >= len(pkt) {
				return "", 0, errBadName
			}
			if endOff < 0 {
				endOff = cur + 2
			}
			cur = ptr
			jumps++
			if jumps > 16 {
				return "", 0, fmt.Errorf("%w: pointer loop", errBadName)
			}
			continue
		}
		if b&0xC0 != 0 {
			return "", 0, errBadName
		}
		length := int(b)
		cur++
		if cur+length > len(pkt) {
			return "", 0, errShortPacket
		}
		labels = append(labels, string(pkt[cur:cur+length]))
		cur += length
		if len(labels) > 128 {
			return "", 0, fmt.Errorf("%w: too many labels", errBadName)
		}
	}
	if len(labels) == 0 {
		return ".", endOff, nil
	}
	return strings.Join(labels, ".") + ".", endOff, nil
}

// ParseMessage decodes a DNS packet (header, questions, and resource records).
func ParseMessage(pkt []byte) (*Message, error) {
	if len(pkt) < 12 {
		return nil, errShortPacket
	}
	m := &Message{
		Header: Header{
			ID:      binary.BigEndian.Uint16(pkt[0:2]),
			Flags:   binary.BigEndian.Uint16(pkt[2:4]),
			QDCount: binary.BigEndian.Uint16(pkt[4:6]),
			ANCount: binary.BigEndian.Uint16(pkt[6:8]),
			NSCount: binary.BigEndian.Uint16(pkt[8:10]),
			ARCount: binary.BigEndian.Uint16(pkt[10:12]),
		},
	}
	off := 12
	for i := 0; i < int(m.Header.QDCount); i++ {
		name, next, err := DecodeName(pkt, off)
		if err != nil {
			return nil, err
		}
		if next+4 > len(pkt) {
			return nil, errShortPacket
		}
		qtype := binary.BigEndian.Uint16(pkt[next : next+2])
		qclassRaw := binary.BigEndian.Uint16(pkt[next+2 : next+4])
		m.Questions = append(m.Questions, Question{
			Name:    name,
			Type:    qtype,
			Class:   qclassRaw & classMask,
			Unicast: qclassRaw&classCacheMask != 0,
		})
		off = next + 4
	}
	parseRRs := func(count uint16) ([]Record, error) {
		if count == 0 {
			return nil, nil
		}
		out := make([]Record, 0, count)
		for i := 0; i < int(count); i++ {
			name, next, err := DecodeName(pkt, off)
			if err != nil {
				return nil, err
			}
			if next+10 > len(pkt) {
				return nil, errShortPacket
			}
			rtype := binary.BigEndian.Uint16(pkt[next : next+2])
			rclassRaw := binary.BigEndian.Uint16(pkt[next+2 : next+4])
			ttl := binary.BigEndian.Uint32(pkt[next+4 : next+8])
			rdlen := int(binary.BigEndian.Uint16(pkt[next+8 : next+10]))
			off = next + 10
			if off+rdlen > len(pkt) {
				return nil, errShortPacket
			}
			rdata := make([]byte, rdlen)
			copy(rdata, pkt[off:off+rdlen])
			off += rdlen
			out = append(out, Record{
				Name:       name,
				Type:       rtype,
				Class:      rclassRaw & classMask,
				CacheFlush: rclassRaw&classCacheMask != 0,
				TTL:        ttl,
				RData:      rdata,
			})
		}
		return out, nil
	}
	var err error
	if m.Answers, err = parseRRs(m.Header.ANCount); err != nil {
		return nil, err
	}
	if m.Authorities, err = parseRRs(m.Header.NSCount); err != nil {
		return nil, err
	}
	if m.Additionals, err = parseRRs(m.Header.ARCount); err != nil {
		return nil, err
	}
	return m, nil
}

// MarshalMessage encodes a DNS message into wire format.
func MarshalMessage(m *Message) ([]byte, error) {
	buf := make([]byte, 12, 256)
	binary.BigEndian.PutUint16(buf[0:2], m.Header.ID)
	binary.BigEndian.PutUint16(buf[2:4], m.Header.Flags)
	binary.BigEndian.PutUint16(buf[4:6], uint16(len(m.Questions)))
	binary.BigEndian.PutUint16(buf[6:8], uint16(len(m.Answers)))
	binary.BigEndian.PutUint16(buf[8:10], uint16(len(m.Authorities)))
	binary.BigEndian.PutUint16(buf[10:12], uint16(len(m.Additionals)))

	for _, q := range m.Questions {
		enc, err := EncodeName(q.Name)
		if err != nil {
			return nil, err
		}
		buf = append(buf, enc...)
		qc := q.Class & classMask
		if q.Unicast {
			qc |= classCacheMask
		}
		buf = binary.BigEndian.AppendUint16(buf, q.Type)
		buf = binary.BigEndian.AppendUint16(buf, qc)
	}

	appendRRs := func(rrs []Record) error {
		for _, rr := range rrs {
			enc, err := EncodeName(rr.Name)
			if err != nil {
				return err
			}
			buf = append(buf, enc...)
			rc := rr.Class & classMask
			if rr.CacheFlush {
				rc |= classCacheMask
			}
			buf = binary.BigEndian.AppendUint16(buf, rr.Type)
			buf = binary.BigEndian.AppendUint16(buf, rc)
			buf = binary.BigEndian.AppendUint32(buf, rr.TTL)
			buf = binary.BigEndian.AppendUint16(buf, uint16(len(rr.RData)))
			buf = append(buf, rr.RData...)
		}
		return nil
	}
	if err := appendRRs(m.Answers); err != nil {
		return nil, err
	}
	if err := appendRRs(m.Authorities); err != nil {
		return nil, err
	}
	if err := appendRRs(m.Additionals); err != nil {
		return nil, err
	}
	return buf, nil
}

// EncodePTR builds PTR RDATA for target.
func EncodePTR(target string) ([]byte, error) {
	return EncodeName(target)
}

// EncodeSRV builds SRV RDATA (priority, weight, port, target).
func EncodeSRV(priority, weight, port uint16, target string) ([]byte, error) {
	nameBytes, err := EncodeName(target)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 6, 6+len(nameBytes))
	binary.BigEndian.PutUint16(out[0:2], priority)
	binary.BigEndian.PutUint16(out[2:4], weight)
	binary.BigEndian.PutUint16(out[4:6], port)
	out = append(out, nameBytes...)
	return out, nil
}

// EncodeTXT builds TXT RDATA from key=value strings (RFC 6763 §6).
func EncodeTXT(entries []string) ([]byte, error) {
	if len(entries) == 0 {
		return []byte{0}, nil
	}
	var out []byte
	for _, e := range entries {
		if len(e) > 255 {
			return nil, fmt.Errorf("mdns: TXT entry too long (%d bytes)", len(e))
		}
		out = append(out, byte(len(e)))
		out = append(out, e...)
	}
	return out, nil
}

// DecodeTXT decodes TXT RDATA into individual strings.
func DecodeTXT(rdata []byte) ([]string, error) {
	var out []string
	for off := 0; off < len(rdata); {
		n := int(rdata[off])
		off++
		if off+n > len(rdata) {
			return nil, errShortPacket
		}
		if n > 0 {
			out = append(out, string(rdata[off:off+n]))
		}
		off += n
	}
	return out, nil
}

// EncodeA builds 4-byte IPv4 RDATA.
func EncodeA(ip net.IP) ([]byte, error) {
	v4 := ip.To4()
	if v4 == nil {
		return nil, fmt.Errorf("mdns: not an IPv4 address: %v", ip)
	}
	out := make([]byte, 4)
	copy(out, v4)
	return out, nil
}
