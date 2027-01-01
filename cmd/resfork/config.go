package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// serverConfig holds the settings for "resfork serve" / "resfork watch".
type serverConfig struct {
	Listen       string
	Watch        string
	Root         string
	Backend      string
	AutoFixTC    bool
	Rules        string
	PollInterval time.Duration
	ReadOnly     bool
	AuthToken    string
	Unar           string // path or command name of unar for .sit/.sea/.cpt archives
	MaxUploadMB    int    // max upload size in MiB (default 512)
	maxUploadBytes int64  // internal test override when > 0
	MDNS           bool   // advertise _resfork._tcp.local. via mDNS/Bonjour
	MDNSName          string // mDNS instance name (default "ResFork")
	AllowPrivateFetch bool   // allow POST /api/fetch to reach loopback/private/link-local IPs
	ArchiveAuth       archiveAuthConfig
	ArchiveInternetArchiveEnabled bool   // allow Internet Archive search, listing and connector downloads (off by default)
	ArchiveInfoMacEnabled         bool   // allow Info-Mac Archive connector (off by default)
	ArchiveInfoMacMirror          string // HTTPS mirror URL for Info-Mac Archive
	ArchiveAsimovEnabled          bool   // allow Asimov Apple II Archive connector (off by default)
	ArchiveAsimovMirror           string // HTTPS mirror URL for Asimov Apple II Archive
	ArchiveApple2DocsEnabled      bool   // allow Apple II Documentation Project connector (off by default)
	ArchiveApple2DocsMirror       string // HTTPS mirror URL for the Apple II Documentation Project
	ArchiveApple2DiskwareEnabled  bool   // allow Apple II Diskware connector (off by default)
	ArchiveApple2DiskwareMirror   string // HTTPS mirror URL for Apple II Diskware
	ArchiveHotlineEnabled         bool   // allow Hotline connector (off by default)
	ArchiveHotlineServers         string // comma-separated Hotline servers ([name=]host[:port])
	ArchiveHotlineTrackers        string // comma-separated Hotline trackers (host[:port])
	ArchiveSiteCredentialsFile    string // JSON file outside the share holding per-site/per-server login credentials
	ArchiveCacheDir               string // directory for archive connector cache and pause state, outside the share
	ExtraConfig                   map[string]string
}

var extraConfigKeys = map[string]func(*serverConfig, string) error{}
var extraServeFlagHooks []func(*flag.FlagSet, *serverConfig) func(map[string]bool)

// registerConfigKey registers an additional config key parser (used by optional/private connectors).
func registerConfigKey(key string, fn func(*serverConfig, string) error) {
	extraConfigKeys[key] = fn
}

// registerServeFlags registers additional CLI flags for "resfork serve".
func registerServeFlags(fn func(*flag.FlagSet, *serverConfig) func(map[string]bool)) {
	extraServeFlagHooks = append(extraServeFlagHooks, fn)
}

func (c *serverConfig) extraBool(key string) bool {
	if c.ExtraConfig == nil {
		return false
	}
	b, _ := parseBool(c.ExtraConfig[key])
	return b
}

func (c *serverConfig) extraStr(key string) string {
	if c.ExtraConfig == nil {
		return ""
	}
	return c.ExtraConfig[key]
}

func (c *serverConfig) setExtra(key, val string) {
	if c.ExtraConfig == nil {
		c.ExtraConfig = map[string]string{}
	}
	c.ExtraConfig[key] = val
}

func defaultServerConfig() serverConfig {
	return serverConfig{
		Listen:       ":8480",
		Backend:      "xattr",
		PollInterval: 5 * time.Second,
		MaxUploadMB:  512,
		MDNS:         true,
	}
}

// loadConfigFile reads a simple YAML-style key/value config file.
// Supported syntax: "key: value", "#" comments, optional quotes, and an
// optional single top-level "resfork:" section header. Keys may use
// dashes or underscores (auto-fix-tc == auto_fix_tc).
func loadConfigFile(path string, cfg *serverConfig) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		raw := sc.Text()
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || trimmed == "---" {
			continue
		}
		if trimmed == "resfork:" || trimmed == "server:" {
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			// also accept "key = value"
			k, v, ok = strings.Cut(trimmed, "=")
		}
		if !ok {
			return fmt.Errorf("%s:%d: expected \"key: value\"", path, line)
		}
		key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(k)), "-", "_")
		val := strings.TrimSpace(v)
		if len(val) > 0 && (val[0] == '"' || val[0] == '\'') {
			if end := strings.IndexByte(val[1:], val[0]); end >= 0 {
				val = val[1 : end+1]
			}
		} else if i := strings.Index(val, " #"); i >= 0 {
			val = strings.TrimSpace(val[:i])
		} else if strings.HasPrefix(val, "#") {
			val = ""
		}
		if err := setConfigValue(cfg, key, val); err != nil {
			return fmt.Errorf("%s:%d: %w", path, line, err)
		}
	}
	return sc.Err()
}

func parseBool(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "on", "1":
		return true, nil
	case "false", "no", "off", "0", "":
		return false, nil
	}
	return false, fmt.Errorf("bad boolean %q", v)
}

func setConfigValue(cfg *serverConfig, key, val string) error {
	switch key {
	case "listen", "listen_addr", "address":
		cfg.Listen = val
	case "port":
		if _, err := strconv.Atoi(val); err != nil {
			return fmt.Errorf("bad port %q", val)
		}
		cfg.Listen = ":" + val
	case "watch", "watch_dir":
		cfg.Watch = val
	case "root", "share_root":
		cfg.Root = val
	case "backend":
		cfg.Backend = val
	case "auto_fix_tc", "autofix_tc":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.AutoFixTC = b
	case "rules", "rules_file":
		cfg.Rules = val
	case "poll_interval", "poll":
		d, err := time.ParseDuration(val)
		if err != nil {
			// plain number means seconds
			if n, nerr := strconv.ParseFloat(val, 64); nerr == nil {
				d = time.Duration(n * float64(time.Second))
			} else {
				return fmt.Errorf("bad poll_interval %q", val)
			}
		}
		if d <= 0 {
			return fmt.Errorf("poll_interval must be positive")
		}
		cfg.PollInterval = d
	case "read_only", "readonly":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.ReadOnly = b
	case "auth_token", "token":
		cfg.AuthToken = val
	case "unar", "unar_path":
		cfg.Unar = val
	case "max_upload_mb":
		n, err := strconv.Atoi(val)
		if err != nil || n <= 0 {
			return fmt.Errorf("bad max_upload_mb %q (must be a positive integer)", val)
		}
		cfg.MaxUploadMB = n
	case "mdns":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.MDNS = b
	case "mdns_name":
		cfg.MDNSName = val
	case "archive_access_key":
		cfg.ArchiveAuth.AccessKey = val
	case "archive_secret_key":
		cfg.ArchiveAuth.SecretKey = val
	case "archive_logged_in_user":
		cfg.ArchiveAuth.CookieUser = val
	case "archive_logged_in_sig":
		cfg.ArchiveAuth.CookieSig = val
	case "archive_credentials_file":
		cfg.ArchiveAuth.File = val
	case "archive_credentials_store":
		cfg.ArchiveAuth.Store = val
	case "archive_internet_archive_enabled":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.ArchiveInternetArchiveEnabled = b
	case "archive_info_mac_enabled":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.ArchiveInfoMacEnabled = b
	case "archive_info_mac_mirror":
		cfg.ArchiveInfoMacMirror = val
	case "archive_asimov_enabled":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.ArchiveAsimovEnabled = b
	case "archive_asimov_mirror":
		cfg.ArchiveAsimovMirror = val
	case "archive_apple2_docs_enabled":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.ArchiveApple2DocsEnabled = b
	case "archive_apple2_diskware_enabled":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.ArchiveApple2DiskwareEnabled = b
	case "archive_apple2_diskware_mirror":
		cfg.ArchiveApple2DiskwareMirror = val
	case "archive_apple2_docs_mirror":
		cfg.ArchiveApple2DocsMirror = val
	case "archive_hotline_enabled":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.ArchiveHotlineEnabled = b
	case "archive_hotline_servers":
		cfg.ArchiveHotlineServers = val
	case "archive_hotline_trackers":
		cfg.ArchiveHotlineTrackers = val
	case "archive_site_credentials_file":
		cfg.ArchiveSiteCredentialsFile = val
	case "archive_cache_dir":
		cfg.ArchiveCacheDir = val
	case "allow_private_fetch":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.AllowPrivateFetch = b
	default:
		if fn, ok := extraConfigKeys[key]; ok {
			return fn(cfg, val)
		}
		return fmt.Errorf("unknown config key %q", key)
	}
	return nil
}

func validateServerConfig(cfg *serverConfig) error {
	switch cfg.Backend {
	case "xattr", "appledouble", "dotunderscore":
	default:
		return fmt.Errorf("unknown backend %q (want xattr, appledouble, or dotunderscore)", cfg.Backend)
	}
	if cfg.Listen == "" {
		return fmt.Errorf("listen address is empty")
	}
	if cfg.PollInterval <= 0 {
		return fmt.Errorf("poll-interval must be positive")
	}
	if cfg.MaxUploadMB <= 0 {
		return fmt.Errorf("max_upload_mb must be positive")
	}
	return nil
}
