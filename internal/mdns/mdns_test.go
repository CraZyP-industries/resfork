package mdns

import (
	"encoding/binary"
	"net"
	"reflect"
	"testing"
)

func buildQuery(t *testing.T, name string, qtype uint16, unicast bool) []byte {
	t.Helper()
	m := &Message{
		Header: Header{ID: 0, Flags: 0},
		Questions: []Question{
			{Name: name, Type: qtype, Class: ClassIN, Unicast: unicast},
		},
	}
	raw, err := MarshalMessage(m)
	if err != nil {
		t.Fatalf("MarshalMessage: %v", err)
	}
	return raw
}

func newTestResponder(t *testing.T) *Responder {
	t.Helper()
	r, err := New(Config{
		Instance: "ResFork",
		HostName: "retronas.local.",
		Port:     8480,
		IPs:      []net.IP{net.IPv4(192, 168, 1, 50)},
		TXT: []string{
			"version=0.4.0",
			"api=/api",
			"auth=true",
			"readonly=false",
			"name=ResFork",
		},
		TTL: 120,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return r
}

func TestEncodeDecodeName(t *testing.T) {
	enc, err := EncodeName("_resfork._tcp.local.")
	if err != nil {
		t.Fatalf("EncodeName: %v", err)
	}
	name, next, err := DecodeName(enc, 0)
	if err != nil {
		t.Fatalf("DecodeName: %v", err)
	}
	if name != "_resfork._tcp.local." || next != len(enc) {
		t.Fatalf("got name=%q next=%d, want _resfork._tcp.local. next=%d", name, next, len(enc))
	}

	// Test DNS compression pointer decoding.
	pkt := append([]byte{}, enc...)
	// Append a label "ResFork" followed by pointer to offset 0.
	ptrOff := len(pkt)
	pkt = append(pkt, 7)
	pkt = append(pkt, "ResFork"...)
	pkt = append(pkt, 0xC0, 0x00)
	got, next2, err := DecodeName(pkt, ptrOff)
	if err != nil {
		t.Fatalf("DecodeName pointer: %v", err)
	}
	if got != "ResFork._resfork._tcp.local." || next2 != len(pkt) {
		t.Fatalf("got %q next=%d", got, next2)
	}

	// Pointer loop must fail cleanly.
	loopPkt := []byte{0xC0, 0x00}
	if _, _, err := DecodeName(loopPkt, 0); err == nil {
		t.Fatalf("expected error on compression pointer loop")
	}
}

func TestBuildAnnouncementAndGoodbye(t *testing.T) {
	r := newTestResponder(t)

	for _, tc := range []struct {
		name string
		ttl  uint32
	}{
		{"announce", 120},
		{"goodbye", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := r.BuildAnnouncement(tc.ttl)
			if err != nil {
				t.Fatalf("BuildAnnouncement: %v", err)
			}
			msg, err := ParseMessage(raw)
			if err != nil {
				t.Fatalf("ParseMessage: %v", err)
			}
			if !msg.Header.IsResponse() || msg.Header.ID != 0 {
				t.Fatalf("bad header: %+v", msg.Header)
			}
			if len(msg.Answers) != 4 {
				t.Fatalf("got %d answers, want 4 (PTR, SRV, TXT, A)", len(msg.Answers))
			}

			var sawPTR, sawSRV, sawTXT, sawA bool
			for _, rr := range msg.Answers {
				if rr.TTL != tc.ttl {
					t.Errorf("rr %d TTL=%d, want %d", rr.Type, rr.TTL, tc.ttl)
				}
				switch rr.Type {
				case TypePTR:
					sawPTR = true
					if rr.CacheFlush {
						t.Errorf("PTR record must not set cache-flush")
					}
					target, _, err := DecodeName(rr.RData, 0)
					if err != nil || target != "ResFork._resfork._tcp.local." {
						t.Errorf("PTR target=%q err=%v", target, err)
					}
				case TypeSRV:
					sawSRV = true
					if !rr.CacheFlush {
						t.Errorf("SRV record should set cache-flush")
					}
					port := binary.BigEndian.Uint16(rr.RData[4:6])
					target, _, err := DecodeName(rr.RData, 6)
					if err != nil || port != 8480 || target != "retronas.local." {
						t.Errorf("SRV port=%d target=%q err=%v", port, target, err)
					}
				case TypeTXT:
					sawTXT = true
					if !rr.CacheFlush {
						t.Errorf("TXT record should set cache-flush")
					}
					got, err := DecodeTXT(rr.RData)
					if err != nil {
						t.Fatalf("DecodeTXT: %v", err)
					}
					want := []string{"version=0.4.0", "api=/api", "auth=true", "readonly=false", "name=ResFork"}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("TXT=%v, want %v", got, want)
					}
				case TypeA:
					sawA = true
					if !rr.CacheFlush {
						t.Errorf("A record should set cache-flush")
					}
					if !net.IP(rr.RData).Equal(net.IPv4(192, 168, 1, 50)) {
						t.Errorf("A=%v", net.IP(rr.RData))
					}
				}
			}
			if !sawPTR || !sawSRV || !sawTXT || !sawA {
				t.Fatalf("missing record types: PTR=%v SRV=%v TXT=%v A=%v", sawPTR, sawSRV, sawTXT, sawA)
			}
		})
	}
}

func TestHandleQueryMatching(t *testing.T) {
	r := newTestResponder(t)

	// 1. PTR query for _resfork._tcp.local. (case-insensitive, QU=true)
	q := buildQuery(t, "_RESFORK._TCP.LOCAL.", TypePTR, true)
	raw, unicast, ok := r.HandleQuery(q)
	if !ok || !unicast {
		t.Fatalf("expected match with unicast=true, got ok=%v unicast=%v", ok, unicast)
	}
	msg, err := ParseMessage(raw)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if len(msg.Answers) != 1 || msg.Answers[0].Type != TypePTR {
		t.Fatalf("expected 1 PTR answer, got %+v", msg.Answers)
	}
	if len(msg.Additionals) != 3 {
		t.Fatalf("expected 3 additionals (SRV, TXT, A), got %d", len(msg.Additionals))
	}

	// 2. Meta service enumeration PTR query (_services._dns-sd._udp.local.)
	raw, unicast, ok = r.HandleQuery(buildQuery(t, MetaService, TypePTR, false))
	if !ok || unicast {
		t.Fatalf("expected meta PTR match with unicast=false")
	}
	msg, _ = ParseMessage(raw)
	if len(msg.Answers) != 1 || msg.Answers[0].Type != TypePTR {
		t.Fatalf("expected 1 meta PTR answer, got %+v", msg.Answers)
	}
	target, _, _ := DecodeName(msg.Answers[0].RData, 0)
	if target != "_resfork._tcp.local." {
		t.Fatalf("meta PTR target=%q", target)
	}

	// 3. SRV query for instance
	raw, _, ok = r.HandleQuery(buildQuery(t, "ResFork._resfork._tcp.local.", TypeSRV, false))
	if !ok {
		t.Fatalf("expected SRV match")
	}
	msg, _ = ParseMessage(raw)
	if len(msg.Answers) != 1 || msg.Answers[0].Type != TypeSRV || len(msg.Additionals) != 1 || msg.Additionals[0].Type != TypeA {
		t.Fatalf("unexpected SRV response: ans=%d add=%d", len(msg.Answers), len(msg.Additionals))
	}

	// 4. TXT query for instance
	raw, _, ok = r.HandleQuery(buildQuery(t, "ResFork._resfork._tcp.local.", TypeTXT, false))
	if !ok {
		t.Fatalf("expected TXT match")
	}
	msg, _ = ParseMessage(raw)
	if len(msg.Answers) != 1 || msg.Answers[0].Type != TypeTXT {
		t.Fatalf("unexpected TXT response: %+v", msg.Answers)
	}

	// 5. A query for host
	raw, _, ok = r.HandleQuery(buildQuery(t, "retronas.local.", TypeA, false))
	if !ok {
		t.Fatalf("expected A match")
	}
	msg, _ = ParseMessage(raw)
	if len(msg.Answers) != 1 || msg.Answers[0].Type != TypeA {
		t.Fatalf("unexpected A response: %+v", msg.Answers)
	}

	// 6. Unrelated service should NOT match
	if _, _, ok := r.HandleQuery(buildQuery(t, "_http._tcp.local.", TypePTR, false)); ok {
		t.Fatalf("unexpected match for unrelated service")
	}

	// 7. Response packets must be ignored
	ann, _ := r.BuildAnnouncement(120)
	if _, _, ok := r.HandleQuery(ann); ok {
		t.Fatalf("responder must ignore response packets")
	}
}
