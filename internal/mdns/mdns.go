package mdns

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	DefaultService = "_resfork._tcp"
	DefaultDomain  = "local."
	DefaultTTL     = 120
	MetaService    = "_services._dns-sd._udp.local."
)

var multicastAddr = &net.UDPAddr{
	IP:   net.IPv4(224, 0, 0, 251),
	Port: 5353,
}

// Config configures the mDNS/Bonjour service responder.
type Config struct {
	Instance string       // service instance name, e.g. "ResFork"
	Service  string       // service type without domain, default "_resfork._tcp"
	Domain   string       // default "local."
	HostName string       // target hostname, e.g. "nas.local." (auto-detected if empty)
	Port     int          // TCP port to advertise
	IPs      []net.IP     // IPv4 addresses to advertise (auto-detected if empty)
	TXT      []string     // TXT key=value records
	TTL      uint32       // record TTL in seconds (default 120)
	Logger   *slog.Logger // optional logger
}

// Responder advertises a single DNS-SD service over mDNS (224.0.0.251:5353).
type Responder struct {
	serviceFQDN  string // _resfork._tcp.local.
	instanceFQDN string // ResFork._resfork._tcp.local.
	hostFQDN     string // myhost.local.
	port         uint16
	ips          []net.IP
	txt          []string
	ttl          uint32
	logger       *slog.Logger

	mu      sync.Mutex
	conn    *net.UDPConn
	stopCh  chan struct{}
	doneCh  chan struct{}
	started bool
	closed  bool
}

// New validates cfg and prepares a Responder without binding any sockets yet.
func New(cfg Config) (*Responder, error) {
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return nil, fmt.Errorf("mdns: invalid port %d", cfg.Port)
	}
	instance := sanitizeLabel(cfg.Instance)
	if instance == "" {
		instance = "ResFork"
	}
	service := strings.Trim(cfg.Service, ".")
	if service == "" {
		service = DefaultService
	}
	domain := strings.Trim(cfg.Domain, ".")
	if domain == "" {
		domain = "local"
	}
	serviceFQDN := service + "." + domain + "."
	instanceFQDN := instance + "." + serviceFQDN

	host := strings.Trim(cfg.HostName, ".")
	if host == "" {
		h, err := os.Hostname()
		if err != nil || strings.TrimSpace(h) == "" {
			h = "resfork"
		}
		// Strip any existing domain suffix to keep a single local label.
		if idx := strings.IndexByte(h, '.'); idx > 0 {
			h = h[:idx]
		}
		host = sanitizeLabel(h)
		if host == "" {
			host = "resfork"
		}
		host = host + "." + domain + "."
	} else {
		if !strings.HasSuffix(strings.ToLower(host), "."+strings.ToLower(domain)) {
			host = host + "." + domain
		}
		host += "."
	}

	var ips []net.IP
	if len(cfg.IPs) > 0 {
		for _, ip := range cfg.IPs {
			if v4 := ip.To4(); v4 != nil {
				ips = append(ips, v4)
			}
		}
	} else {
		ips = detectLocalIPv4()
	}

	ttl := cfg.TTL
	if ttl == 0 {
		ttl = DefaultTTL
	}

	// Validate TXT records up front.
	if _, err := EncodeTXT(cfg.TXT); err != nil {
		return nil, err
	}

	txtCopy := make([]string, len(cfg.TXT))
	copy(txtCopy, cfg.TXT)

	return &Responder{
		serviceFQDN:  serviceFQDN,
		instanceFQDN: instanceFQDN,
		hostFQDN:     host,
		port:         uint16(cfg.Port),
		ips:          ips,
		txt:          txtCopy,
		ttl:          ttl,
		logger:       cfg.Logger,
	}, nil
}

func sanitizeLabel(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ".", "-")
	if len(s) > 63 {
		s = s[:63]
	}
	return s
}

func detectLocalIPv4() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var primary, linkLocal []net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if iface.Flags&net.FlagMulticast == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			v4 := ip.To4()
			if v4 == nil || v4.IsLoopback() {
				continue
			}
			if v4.IsLinkLocalUnicast() {
				linkLocal = append(linkLocal, v4)
			} else {
				primary = append(primary, v4)
			}
		}
	}
	if len(primary) > 0 {
		return primary
	}
	return linkLocal
}

// ServiceFQDN returns the full service type name, e.g. "_resfork._tcp.local.".
func (r *Responder) ServiceFQDN() string { return r.serviceFQDN }

// InstanceFQDN returns the full service instance name, e.g. "ResFork._resfork._tcp.local.".
func (r *Responder) InstanceFQDN() string { return r.instanceFQDN }

// HostFQDN returns the target hostname, e.g. "myhost.local.".
func (r *Responder) HostFQDN() string { return r.hostFQDN }

func (r *Responder) metaPTRRecord(ttl uint32) Record {
	rd, _ := EncodePTR(r.serviceFQDN)
	return Record{Name: MetaService, Type: TypePTR, Class: ClassIN, TTL: ttl, RData: rd}
}

func (r *Responder) ptrRecord(ttl uint32) Record {
	instRD, _ := EncodePTR(r.instanceFQDN)
	return Record{Name: r.serviceFQDN, Type: TypePTR, Class: ClassIN, TTL: ttl, RData: instRD}
}

func (r *Responder) srvRecord(ttl uint32) Record {
	rd, _ := EncodeSRV(0, 0, r.port, r.hostFQDN)
	return Record{Name: r.instanceFQDN, Type: TypeSRV, Class: ClassIN, CacheFlush: true, TTL: ttl, RData: rd}
}

func (r *Responder) txtRecord(ttl uint32) Record {
	rd, _ := EncodeTXT(r.txt)
	return Record{Name: r.instanceFQDN, Type: TypeTXT, Class: ClassIN, CacheFlush: true, TTL: ttl, RData: rd}
}

func (r *Responder) aRecords(ttl uint32) []Record {
	out := make([]Record, 0, len(r.ips))
	for _, ip := range r.ips {
		rd, err := EncodeA(ip)
		if err != nil {
			continue
		}
		out = append(out, Record{Name: r.hostFQDN, Type: TypeA, Class: ClassIN, CacheFlush: true, TTL: ttl, RData: rd})
	}
	return out
}

// BuildAnnouncement builds an unsolicited mDNS announcement packet (or goodbye
// packet when ttl == 0) containing PTR, SRV, TXT, and A records.
func (r *Responder) BuildAnnouncement(ttl uint32) ([]byte, error) {
	answers := []Record{
		r.ptrRecord(ttl),
		r.srvRecord(ttl),
		r.txtRecord(ttl),
	}
	answers = append(answers, r.aRecords(ttl)...)
	msg := &Message{
		Header:  Header{ID: 0, Flags: flagResponse},
		Answers: answers,
	}
	return MarshalMessage(msg)
}

// HandleQuery inspects an incoming DNS packet and builds an mDNS response if
// any question matches our service, instance, or host records.
// It returns (responseBytes, unicastRequested, matched).
func (r *Responder) HandleQuery(pkt []byte) ([]byte, bool, bool) {
	msg, err := ParseMessage(pkt)
	if err != nil || msg.Header.IsResponse() || len(msg.Questions) == 0 {
		return nil, false, false
	}

	var answers []Record
	var additionals []Record
	seenAns := map[string]bool{}
	seenAdd := map[string]bool{}
	addAns := func(rr Record) {
		k := fmt.Sprintf("%s|%d|%x", strings.ToLower(rr.Name), rr.Type, rr.RData)
		if !seenAns[k] {
			seenAns[k] = true
			answers = append(answers, rr)
		}
	}
	addExtra := func(rr Record) {
		k := fmt.Sprintf("%s|%d|%x", strings.ToLower(rr.Name), rr.Type, rr.RData)
		if !seenAns[k] && !seenAdd[k] {
			seenAdd[k] = true
			additionals = append(additionals, rr)
		}
	}

	unicast := false
	for _, q := range msg.Questions {
		if q.Class != ClassIN && q.Class != TypeANY {
			continue
		}
		qname := strings.ToLower(q.Name)
		switch {
		case qname == strings.ToLower(MetaService) && (q.Type == TypePTR || q.Type == TypeANY):
			addAns(r.metaPTRRecord(r.ttl))
			if q.Unicast {
				unicast = true
			}
		case qname == strings.ToLower(r.serviceFQDN) && (q.Type == TypePTR || q.Type == TypeANY):
			addAns(r.ptrRecord(r.ttl))
			addExtra(r.srvRecord(r.ttl))
			addExtra(r.txtRecord(r.ttl))
			for _, a := range r.aRecords(r.ttl) {
				addExtra(a)
			}
			if q.Unicast {
				unicast = true
			}
		case qname == strings.ToLower(r.instanceFQDN):
			matched := false
			if q.Type == TypeSRV || q.Type == TypeANY {
				addAns(r.srvRecord(r.ttl))
				for _, a := range r.aRecords(r.ttl) {
					addExtra(a)
				}
				matched = true
			}
			if q.Type == TypeTXT || q.Type == TypeANY {
				addAns(r.txtRecord(r.ttl))
				matched = true
			}
			if matched && q.Unicast {
				unicast = true
			}
		case qname == strings.ToLower(r.hostFQDN) && (q.Type == TypeA || q.Type == TypeANY):
			for _, a := range r.aRecords(r.ttl) {
				addAns(a)
			}
			if len(r.ips) > 0 && q.Unicast {
				unicast = true
			}
		}
	}

	if len(answers) == 0 {
		return nil, false, false
	}
	resp := &Message{
		Header:      Header{ID: 0, Flags: flagResponse},
		Answers:     answers,
		Additionals: additionals,
	}
	raw, err := MarshalMessage(resp)
	if err != nil {
		return nil, false, false
	}
	return raw, unicast, true
}

// Start binds UDP 224.0.0.251:5353, sends startup announcements, and begins
// responding to mDNS queries in a background goroutine.
func (r *Responder) Start() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		return nil
	}
	if r.closed {
		return errors.New("mdns: responder already closed")
	}
	conn, err := net.ListenMulticastUDP("udp4", nil, multicastAddr)
	if err != nil {
		return err
	}
	r.conn = conn
	r.stopCh = make(chan struct{})
	r.doneCh = make(chan struct{})
	r.started = true

	// Send initial announcement immediately.
	if pkt, err := r.BuildAnnouncement(r.ttl); err == nil {
		_, _ = conn.WriteToUDP(pkt, multicastAddr)
	}

	go r.serveLoop(conn, r.stopCh, r.doneCh)
	return nil
}

func (r *Responder) serveLoop(conn *net.UDPConn, stopCh, doneCh chan struct{}) {
	defer close(doneCh)

	// Send a second startup announcement shortly after launch per RFC 6762 §8.3.
	go func() {
		select {
		case <-time.After(250 * time.Millisecond):
			if pkt, err := r.BuildAnnouncement(r.ttl); err == nil {
				_, _ = conn.WriteToUDP(pkt, multicastAddr)
			}
		case <-stopCh:
		}
	}()

	buf := make([]byte, 4096)
	for {
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-stopCh:
				return
			default:
				if errors.Is(err, net.ErrClosed) {
					return
				}
				continue
			}
		}
		if n < 12 {
			continue
		}
		resp, unicast, ok := r.HandleQuery(buf[:n])
		if !ok {
			continue
		}
		dst := multicastAddr
		if unicast && src != nil {
			dst = src
		}
		_, _ = conn.WriteToUDP(resp, dst)
	}
}

// Close sends a goodbye packet (TTL=0), closes the multicast socket, and waits
// for the background goroutine to finish.
func (r *Responder) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	started := r.started
	conn := r.conn
	stopCh := r.stopCh
	doneCh := r.doneCh
	r.mu.Unlock()

	if !started || conn == nil {
		return nil
	}
	// Send graceful goodbye (TTL=0) per RFC 6762 §10.1.
	if pkt, err := r.BuildAnnouncement(0); err == nil {
		_, _ = conn.WriteToUDP(pkt, multicastAddr)
	}
	close(stopCh)
	err := conn.Close()
	<-doneCh
	return err
}
