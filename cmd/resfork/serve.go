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
	"sync"
	"syscall"
	"time"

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
	if _, err := parseFlags(fs, args); err != nil {
		return err
	}
	cfg := defaultServerConfig()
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
	return srv.run(ctx)
}

type daemon struct {
	cfg     serverConfig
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
