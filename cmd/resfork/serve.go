package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/CraZyP-industries/resfork/internal/mdns"
	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

const defaultConfigPath = "/etc/retronas/resfork/config.yaml"

func cmdServe(name string, args []string, stdout, stderr io.Writer) error {
	fs := newFlags(name, stderr)
	configPath := fs.String("config", "", "config file (default: "+defaultConfigPath+" if it exists)")
	listen := fs.String("listen", "", "listen address (default :8480)")
	watchDir := fs.String("watch", "", "directory to watch for .bin, .hqx, .as, and AppleDouble drops")
	root := fs.String("root", "", "share root for browsing and actions (default: --watch or current directory)")
	backend := fs.String("backend", "", "storage backend: xattr or appledouble (default xattr)")
	autoFix := fs.Bool("auto-fix-tc", false, "run fix-tc on new and unpacked files in the watch directory")
	rules := fs.String("rules", "", "custom Type/Creator rules JSON file")
	poll := fs.Duration("poll-interval", 0, "watch polling interval (default 5s)")
	readOnly := fs.Bool("read-only", false, "disable all mutating HTTP API operations and watch writes")
	authToken := fs.String("auth-token", "", "require Bearer or Basic auth token on /api/* (or RESFORK_AUTH_TOKEN env)")
	unarPath := fs.String("unar", "", "path to the unar tool used for .sit/.sitx/.sea/.cpt archives (default: unar in PATH)")
	maxUploadMB := fs.Int("max-upload-mb", 0, "maximum upload size in MiB (default 512)")
	mdnsFlag := fs.Bool("mdns", true, "advertise service on LAN via Bonjour/mDNS (_resfork._tcp.local.)")
	noMDNS := fs.Bool("no-mdns", false, "disable Bonjour/mDNS LAN advertisement")
	mdnsName := fs.String("mdns-name", "", "Bonjour/mDNS service instance name (default ResFork)")
	archiveFile := fs.String("archive-credentials-file", "", "JSON file with your Internet Archive access and secret keys")
	archiveStore := fs.String("archive-credentials-store", "", "writable file outside the share where the API may save Internet Archive credentials")
	allowPrivateFetch := fs.Bool("allow-private-fetch", false, "allow /api/fetch to download from loopback/private/link-local IP addresses")
	iaSearch := fs.Bool("archive-internet-archive-enabled", false, "turn on Internet Archive search, file listing and downloads (off by default)")
	infoMacEnabled := fs.Bool("archive-info-mac-enabled", false, "turn on Info-Mac Archive connector (off by default)")
	infoMacMirror := fs.String("archive-info-mac-mirror", "", "HTTPS mirror URL for Info-Mac Archive")
	asimovEnabled := fs.Bool("archive-asimov-enabled", false, "turn on Asimov Apple II Archive connector (off by default)")
	asimovMirror := fs.String("archive-asimov-mirror", "", "HTTPS mirror URL for Asimov Apple II Archive")
	a2docsEnabled := fs.Bool("archive-apple2-docs-enabled", false, "turn on Apple II Documentation Project connector (off by default)")
	a2docsMirror := fs.String("archive-apple2-docs-mirror", "", "HTTPS mirror URL for the Apple II Documentation Project")
	a2diskwareEnabled := fs.Bool("archive-apple2-diskware-enabled", false, "turn on Apple II Diskware connector (off by default)")
	a2diskwareMirror := fs.String("archive-apple2-diskware-mirror", "", "HTTPS mirror URL for Apple II Diskware")
	hotlineEnabled := fs.Bool("archive-hotline-enabled", false, "turn on Hotline connector (off by default)")
	hotlineServers := fs.String("archive-hotline-servers", "", "comma-separated Hotline servers ([name=]host[:port])")
	hotlineTrackers := fs.String("archive-hotline-trackers", "", "comma-separated Hotline trackers (host[:port])")
	siteCredsFile := fs.String("archive-site-credentials-file", "", "JSON file outside the share with per-site/per-server login credentials")
	archiveCache := fs.String("archive-cache-dir", "", "directory outside the share for the archive connector cache (default: user cache directory)")
	cfg := defaultServerConfig()
	var applyExtraFlags []func(map[string]bool)
	for _, hook := range extraServeFlagHooks {
		applyExtraFlags = append(applyExtraFlags, hook(fs, &cfg))
	}
	if _, err := parseFlags(fs, args); err != nil {
		return err
	}
	path := *configPath
	if path == "" {
		if _, err := os.Stat(defaultConfigPath); err == nil {
			path = defaultConfigPath
		}
	}
	if path != "" {
		if err := loadConfigFile(path, &cfg); err != nil {
			return err
		}
	}
	if envTok := os.Getenv("RESFORK_AUTH_TOKEN"); envTok != "" {
		cfg.AuthToken = envTok
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["listen"] {
		cfg.Listen = *listen
	}
	if set["watch"] {
		cfg.Watch = *watchDir
	}
	if set["root"] {
		cfg.Root = *root
	}
	if set["backend"] {
		cfg.Backend = *backend
	}
	if set["auto-fix-tc"] {
		cfg.AutoFixTC = *autoFix
	}
	if set["rules"] {
		cfg.Rules = *rules
	}
	if set["poll-interval"] {
		cfg.PollInterval = *poll
	}
	if set["read-only"] {
		cfg.ReadOnly = *readOnly
	}
	if set["auth-token"] {
		cfg.AuthToken = *authToken
	}
	if set["unar"] {
		cfg.Unar = *unarPath
	}
	if set["max-upload-mb"] {
		cfg.MaxUploadMB = *maxUploadMB
	}
	if set["no-mdns"] && *noMDNS {
		cfg.MDNS = false
	} else if set["mdns"] {
		cfg.MDNS = *mdnsFlag
	}
	if set["mdns-name"] {
		cfg.MDNSName = *mdnsName
	}
	if set["archive-credentials-file"] {
		if *archiveFile == "" {
			return errors.New("--archive-credentials-file needs a path")
		}
		cfg.ArchiveAuth.FlagFile = *archiveFile
	}
	if set["archive-credentials-store"] {
		cfg.ArchiveAuth.Store = *archiveStore
	}
	if set["allow-private-fetch"] {
		cfg.AllowPrivateFetch = *allowPrivateFetch
	}
	if set["archive-internet-archive-enabled"] {
		cfg.ArchiveInternetArchiveEnabled = *iaSearch
	}
	if set["archive-info-mac-enabled"] {
		cfg.ArchiveInfoMacEnabled = *infoMacEnabled
	}
	if set["archive-info-mac-mirror"] {
		cfg.ArchiveInfoMacMirror = *infoMacMirror
	}
	if set["archive-asimov-enabled"] {
		cfg.ArchiveAsimovEnabled = *asimovEnabled
	}
	if set["archive-asimov-mirror"] {
		cfg.ArchiveAsimovMirror = *asimovMirror
	}
	if set["archive-apple2-docs-enabled"] {
		cfg.ArchiveApple2DocsEnabled = *a2docsEnabled
	}
	if set["archive-apple2-docs-mirror"] {
		cfg.ArchiveApple2DocsMirror = *a2docsMirror
	}
	if set["archive-apple2-diskware-enabled"] {
		cfg.ArchiveApple2DiskwareEnabled = *a2diskwareEnabled
	}
	if set["archive-apple2-diskware-mirror"] {
		cfg.ArchiveApple2DiskwareMirror = *a2diskwareMirror
	}
	if set["archive-hotline-enabled"] {
		cfg.ArchiveHotlineEnabled = *hotlineEnabled
	}
	if set["archive-hotline-servers"] {
		cfg.ArchiveHotlineServers = *hotlineServers
	}
	if set["archive-hotline-trackers"] {
		cfg.ArchiveHotlineTrackers = *hotlineTrackers
	}
	if set["archive-site-credentials-file"] {
		cfg.ArchiveSiteCredentialsFile = *siteCredsFile
	}
	if set["archive-cache-dir"] {
		cfg.ArchiveCacheDir = *archiveCache
	}
	for _, apply := range applyExtraFlags {
		apply(set)
	}
	archiveUnarDefault = cfg.Unar
	if err := validateServerConfig(&cfg); err != nil {
		return err
	}
	if cfg.Root == "" {
		if cfg.Watch != "" {
			cfg.Root = cfg.Watch
		} else {
			wd, err := os.Getwd()
			if err != nil {
				return err
			}
			cfg.Root = wd
		}
	}
	for _, d := range []struct{ name, path string }{{"root", cfg.Root}, {"watch", cfg.Watch}} {
		if d.path == "" {
			continue
		}
		st, err := os.Stat(d.path)
		if err != nil {
			return fmt.Errorf("%s directory: %w", d.name, err)
		}
		if !st.IsDir() {
			return fmt.Errorf("%s %s is not a directory", d.name, d.path)
		}
	}
	abs := func(p string) string {
		if p == "" {
			return ""
		}
		if a, err := filepath.Abs(p); err == nil {
			return a
		}
		return p
	}
	cfg.Root, cfg.Watch = abs(cfg.Root), abs(cfg.Watch)

	logger := slog.New(slog.NewTextHandler(stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	srv, err := newDaemon(cfg, logger)
	if err != nil {
		return err
	}
	if cfg.ArchiveAuth.inline() != (archiveSecretData{}) {
		srv.archiveConfigPath = path
	}
	if _, _, err := srv.loadArchiveCredentials(); err != nil {
		return err
	}
	return srv.run(ctx)
}

type daemon struct {
	cfg     serverConfig
	archiveMu         sync.Mutex
	archiveConfigPath string
	connectorMu       sync.Mutex
	connectors        map[string]*archiveRuntime
	logger  *slog.Logger
	events  *eventLog
	watcher *watcher
	opMu    sync.Mutex
	started time.Time
	root    string // resolved share root
	detMu   sync.RWMutex
	det     *typecreator.Detector
}

func newDaemon(cfg serverConfig, logger *slog.Logger) (*daemon, error) {
	rootReal, err := filepath.EvalSymlinks(cfg.Root)
	if err != nil {
		return nil, err
	}
	det := typecreator.New()
	if cfg.Rules != "" {
		cr, err := typecreator.LoadRules(cfg.Rules)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if len(cr) > 0 {
			det.AddCustom(cr)
		}
	}
	d := &daemon{cfg: cfg, logger: logger, events: newEventLog(200, logger), started: time.Now(), root: rootReal, det: det}
	w, err := newWatcher(cfg, d.events, &d.opMu)
	if err != nil {
		return nil, err
	}
	w.setDetector(det)
	d.watcher = w
	return d, nil
}

func (d *daemon) run(ctx context.Context) error {
	ln, err := net.Listen("tcp", d.cfg.Listen)
	if err != nil {
		return err
	}
	return d.serve(ctx, ln)
}

func (d *daemon) serve(ctx context.Context, ln net.Listener) error {
	hs := &http.Server{
		Handler:           d.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.watcher.run(wctx)
	}()
	d.logger.Info("resfork serve started", "version", version, "listen", ln.Addr().String(),
		"root", d.cfg.Root, "watch", d.cfg.Watch, "backend", d.cfg.Backend,
		"auto_fix_tc", d.cfg.AutoFixTC, "poll_interval", d.cfg.PollInterval.String(), "read_only", d.cfg.ReadOnly, "auth_enabled", d.cfg.AuthToken != "")
	d.events.add("info", "start", d.cfg.Watch, "listening on "+ln.Addr().String())

	var mdnsResp *mdns.Responder
	if d.cfg.MDNS {
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr.Port > 0 {
			instName := d.mdnsInstanceName()
			txt := []string{
				"version=" + version,
				"api=/api",
				"auth=" + strconv.FormatBool(d.cfg.AuthToken != ""),
				"readonly=" + strconv.FormatBool(d.cfg.ReadOnly),
				"name=" + instName,
			}
			if r, err := mdns.New(mdns.Config{
				Instance: instName,
				Port:     tcpAddr.Port,
				TXT:      txt,
				Logger:   d.logger,
			}); err != nil {
				d.logger.Warn("mDNS setup failed; continuing without LAN discovery", "err", err)
			} else if err := r.Start(); err != nil {
				d.logger.Warn("mDNS bind failed; continuing without LAN discovery", "err", err)
			} else {
				mdnsResp = r
				d.logger.Info("mDNS advertisement started", "service", r.ServiceFQDN(), "instance", r.InstanceFQDN(), "port", tcpAddr.Port)
			}
		}
	}

	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	var err error
	select {
	case <-ctx.Done():
	case err = <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	}
	if mdnsResp != nil {
		_ = mdnsResp.Close()
	}
	cancel()
	sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer scancel()
	if serr := hs.Shutdown(sctx); serr != nil && err == nil {
		err = serr
	}
	<-done
	d.logger.Info("resfork serve stopped")
	return err
}

func (d *daemon) mdnsInstanceName() string {
	if s := strings.TrimSpace(d.cfg.MDNSName); s != "" {
		return s
	}
	return "ResFork"
}
