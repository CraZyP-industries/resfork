package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

const archiveUsage = `Usage:
  resfork archive status [options]
  resfork archive search [options] <text...>
  resfork archive files [options] <identifier>
  resfork archive download [options] <identifier> <file>

Internet Archive search is off by default. Turn it on with
archive_internet_archive_enabled: true in a config file passed with --config,
or with --enable-internet-archive for one command.

Options:
  --json                        output JSON
  --config PATH                 config file with the archive settings
  --enable-internet-archive     turn on Internet Archive search for this command
  --archive-cache-dir DIR       cache directory (default: user cache directory)
  --archive-credentials-file P  JSON file with your Internet Archive keys
  --anonymous                   don't use configured Internet Archive credentials
  --page N, --rows N            search page (default 1) and results per page (default 25, max 100)
  --all-media                   search every media type, not only software
  --show-derived                also list derived and metadata files
  --dir DIR                     download destination directory (default .)
  --filename NAME               download output file name
  --unpack, --fix, --force      unpack, repair Type/Creator codes, overwrite
  --backend NAME                storage backend for --unpack/--fix
  --max-size-mb N               maximum download size in MiB (default 512)
  --allow-private-fetch         allow loopback/private/link-local addresses
`

type archiveCLIOptions struct {
	fs           *flag.FlagSet
	asJSON       *bool
	configPath   *string
	connector    *string
	enable       *bool
	enableAny    *bool
	siteCreds    *string
	cacheDir     *string
	archiveFile  *string
	anonymous    *bool
	page         *int
	rows         *int
	allMedia     *bool
	showDerived  *bool
	dir          *string
	filename     *string
	doUnpack     *bool
	doFix        *bool
	force        *bool
	backend      *string
	maxMB        *int
	allowPrivate *bool
}

func cmdArchive(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, archiveUsage)
		if len(args) == 0 {
			return errors.New("archive needs a subcommand: status, search, files, or download")
		}
		return nil
	}
	sub := args[0]
	switch sub {
	case "status", "search", "files", "download":
	default:
		fmt.Fprint(stderr, archiveUsage)
		return fmt.Errorf("unknown archive subcommand %q (want status, search, files, or download)", sub)
	}
	fs := newFlags("archive "+sub, stderr)
	o := archiveCLIOptions{fs: fs}
	o.asJSON = fs.Bool("json", false, "output JSON")
	o.configPath = fs.String("config", "", "config file with the archive settings")
	o.connector = fs.String("connector", connectorInternetArchive, "archive connector id (default: internet-archive)")
	o.enable = fs.Bool("enable-internet-archive", false, "turn on Internet Archive search for this command")
	o.enableAny = fs.Bool("enable", false, "turn on the selected archive connector for this command")
	o.siteCreds = fs.String("archive-site-credentials-file", "", "JSON file outside the share with per-site credentials")
	o.cacheDir = fs.String("archive-cache-dir", "", "cache directory (default: user cache directory)")
	o.archiveFile = fs.String("archive-credentials-file", "", "JSON file with your Internet Archive access and secret keys")
	o.anonymous = fs.Bool("anonymous", false, "don't use configured Internet Archive credentials")
	o.page = fs.Int("page", 1, "search results page")
	o.rows = fs.Int("rows", archiveDefaultRows, "search results per page (max 100)")
	o.allMedia = fs.Bool("all-media", false, "search every media type, not only software")
	o.showDerived = fs.Bool("show-derived", false, "also list derived and metadata files")
	o.dir = fs.String("dir", ".", "download destination directory")
	o.filename = fs.String("filename", "", "download output file name")
	o.doUnpack = fs.Bool("unpack", false, "unpack the downloaded archive or container")
	o.doFix = fs.Bool("fix", false, "repair Type/Creator codes and Finder icon flags after download")
	fs.BoolVar(o.doFix, "auto-fix", false, "alias for --fix")
	o.force = fs.Bool("force", false, "overwrite an existing destination file")
	o.backend = fs.String("backend", "xattr", "storage backend for --unpack/--fix: xattr, appledouble, dotunderscore")
	o.maxMB = fs.Int("max-size-mb", 512, "maximum download size in MiB")
	o.allowPrivate = fs.Bool("allow-private-fetch", false, "allow loopback/private/link-local IP addresses")
	pos, err := parseFlags(fs, args[1:])
	if err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["config"] && *o.configPath == "" {
		return errors.New("--config needs a path")
	}
	if set["archive-credentials-file"] && *o.archiveFile == "" {
		return errors.New("--archive-credentials-file needs a path")
	}
	if *o.maxMB <= 0 {
		return errors.New("--max-size-mb must be positive")
	}
	switch *o.backend {
	case "xattr", "appledouble", "dotunderscore":
	default:
		return fmt.Errorf("unknown backend %q (want xattr, appledouble, or dotunderscore)", *o.backend)
	}

	cfg := defaultServerConfig()
	if *o.configPath != "" {
		if err := loadConfigFile(*o.configPath, &cfg); err != nil {
			return err
		}
	}
	if *o.siteCreds != "" {
		cfg.ArchiveSiteCredentialsFile = *o.siteCreds
	}
	if *o.enable {
		cfg.ArchiveInternetArchiveEnabled = true
	}
	if sub == "status" {
		if len(pos) != 0 {
			return errors.New("archive status takes no arguments")
		}
		return printArchiveStatusConfig(stdout, cfg, *o.asJSON)
	}
	conn, ok := findConnector(strings.TrimSpace(*o.connector))
	if !ok {
		return fmt.Errorf("unknown archive connector %q", *o.connector)
	}
	enabled := conn.enabledIn(cfg) || *o.enableAny || (*o.enable && conn.connectorID() == connectorInternetArchive)
	if !enabled {
		if conn.connectorID() == connectorInternetArchive {
			return fmt.Errorf("%w, or pass --enable-internet-archive", errConnectorDisabled)
		}
		return fmt.Errorf("%w, or pass --enable", connectorDisabledError(conn))
	}

	var creds *archiveCredentials
	if !*o.anonymous {
		cfg.ArchiveAuth.FlagFile = *o.archiveFile
		creds, _, err = cfg.ArchiveAuth.resolve()
		if err != nil {
			return err
		}
	}
	cacheDir := cfg.ArchiveCacheDir
	if *o.cacheDir != "" {
		cacheDir = *o.cacheDir
	}
	if cacheDir == "" {
		cacheDir = defaultArchiveCacheDir()
	}
	rt := newArchiveRuntime(archiveSettings{
		ConnectorID:  conn.connectorID(),
		Enabled:      true,
		MinSpacing:   conn.minSpacing(),
		CacheDir:     cacheDir,
		AllowPrivate: *o.allowPrivate,
		MaxBytes:     int64(*o.maxMB) << 20,
		Creds:        creds,
		Roots:        []string{cfg.Root, cfg.Watch},
	})
	ctx := context.Background()

	switch sub {
	case "search":
		if len(pos) == 0 && !conn.caps().Browse {
			return errors.New("archive search needs search text")
		}
		res, err := conn.search(ctx, rt, cfg, archiveSearchOptions{Query: strings.Join(pos, " "), Page: *o.page, Rows: *o.rows, AllMedia: *o.allMedia})
		if err != nil {
			return err
		}
		if *o.asJSON {
			return writeJSON(stdout, res)
		}
		fmt.Fprintf(stdout, "%s: %d result(s) for %q, page %d (%s)\n", res.Site, res.Total, res.Query, res.Page, res.SearchURL)
		for _, h := range res.Results {
			title := h.Title
			if title == "" {
				title = h.Identifier
			}
			fmt.Fprintf(stdout, "  %s  %s\n      %s\n", h.Identifier, title, h.ItemURL)
		}
		return nil
	case "files":
		if len(pos) > 1 || (len(pos) == 0 && !conn.caps().Browse) {
			return errors.New("archive files needs one identifier")
		}
		id := ""
		if len(pos) == 1 {
			id = pos[0]
		}
		res, err := conn.item(ctx, rt, cfg, id, *o.showDerived)
		if err != nil {
			return err
		}
		if *o.asJSON {
			return writeJSON(stdout, res)
		}
		fmt.Fprintf(stdout, "%s  %s\n  %s\n  access: %s\n", res.Identifier, res.Title, res.ItemURL, res.Access)
		if res.Note != "" {
			fmt.Fprintf(stdout, "  %s\n", res.Note)
		}
		for _, f := range res.Files {
			fmt.Fprintf(stdout, "  %s  (%d bytes, %s)\n", f.Name, f.Size, f.Status)
		}
		if res.HiddenFiles > 0 {
			fmt.Fprintf(stdout, "  %d derived or metadata file(s) hidden; use --show-derived to list them\n", res.HiddenFiles)
		}
		return nil
	case "download":
		if len(pos) < 1 || len(pos) > 2 || (len(pos) == 1 && !conn.caps().SupportsFolderDownload) {
			return errors.New("archive download needs an identifier and a file name")
		}
		dlID, dlFile := pos[0], ""
		if len(pos) == 2 {
			dlFile = pos[1]
		}
		res, err := conn.download(ctx, rt, cfg, archiveDownloadOptions{
			Identifier: dlID, File: dlFile, Dir: *o.dir, Filename: *o.filename, Backend: *o.backend,
			MaxBytes: int64(*o.maxMB) << 20, Force: *o.force, Anonymous: *o.anonymous,
		})
		if err != nil {
			return err
		}
		return finishArchiveDownload(stdout, res, *o.doUnpack, *o.doFix, *o.force, *o.backend, *o.asJSON)
	}
	return nil
}

func printArchiveStatusConfig(stdout io.Writer, cfg serverConfig, asJSON bool) error {
	type info struct {
		ID      string        `json:"id"`
		Name    string        `json:"name"`
		SiteURL string        `json:"site_url"`
		Enabled bool          `json:"enabled"`
		Caps    connectorCaps `json:"caps"`
	}
	list := make([]info, 0, len(listConnectors()))
	for _, c := range listConnectors() {
		list = append(list, info{c.connectorID(), c.connectorName(), c.siteURL(), c.enabledIn(cfg), c.caps()})
	}
	if asJSON {
		return writeJSON(stdout, map[string]any{"ok": true, "connectors": list})
	}
	for _, c := range list {
		state := "off"
		if c.Enabled {
			state = "on"
		}
		fmt.Fprintf(stdout, "%s (%s): %s — %s\n", c.Name, c.ID, state, c.SiteURL)
	}
	return nil
}

func printArchiveStatus(stdout io.Writer, enabled, asJSON bool) error {
	type info struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		SiteURL string `json:"site_url"`
		Enabled bool   `json:"enabled"`
	}
	var list []info
	for _, c := range archiveConnectors {
		on := enabled && c.connectorID() == connectorInternetArchive
		list = append(list, info{c.connectorID(), c.connectorName(), c.siteURL(), on})
	}
	if asJSON {
		return writeJSON(stdout, map[string]any{"ok": true, "connectors": list})
	}
	for _, c := range list {
		state := "off"
		if c.Enabled {
			state = "on"
		}
		fmt.Fprintf(stdout, "%s (%s): %s\n", c.Name, c.SiteURL, state)
	}
	return nil
}

func finishArchiveDownload(stdout io.Writer, res archiveDownloadResult, doUnpack, doFix, force bool, backend string, asJSON bool) error {
	var ures *unpackResult
	if doUnpack && !res.IsFolder && !isKeepAsIsArchiveExt(res.Path) && !isApple2MirrorConnector(res.Connector) {
		u, uerr := unpackOne(res.Path, "", backend, sidecarStyleFor(backend), false, force, io.Discard, true)
		if uerr != nil {
			if asJSON {
				_ = writeJSON(stdout, map[string]any{"ok": false, "fetched": res.Path, "item_url": res.ItemURL, "error": "unpack failed: " + uerr.Error()})
			}
			return fmt.Errorf("downloaded %s but unpack failed: %w", res.Path, uerr)
		}
		ures = &u
	}
	var fixSummary *fetchFixSummary
	if doFix && !res.IsFolder {
		s := runAutoFixAfterFetch(res.Path, ures, backend, typecreator.New(), nil)
		fixSummary = &s
	}
	if asJSON {
		out := archiveDownloadJSON(res)
		if ures != nil {
			out["unpack"] = ures
		}
		if fixSummary != nil {
			out["fix"] = fixSummary
			out["fixed"] = fixSummary.Fixed
		}
		return writeJSON(stdout, out)
	}
	fmt.Fprintf(stdout, "downloaded %s -> %s (%s bytes)\n", res.File, res.Path, strconv.FormatInt(res.Size, 10))
	fmt.Fprintf(stdout, "source: %s\n", res.ItemURL)
	if res.Verified {
		fmt.Fprintln(stdout, "checksum: verified")
	} else {
		if res.Connector == "" || res.Connector == connectorInternetArchive {
		fmt.Fprintln(stdout, "checksum: none listed by Internet Archive")
	}
	}
	if ures != nil {
		fmt.Fprintf(stdout, "unpacked %s -> %s [%s]\n", ures.Path, ures.Output, ures.Backend)
	}
	if fixSummary != nil {
		fmt.Fprintf(stdout, "fixed %d/%d file(s)\n", fixSummary.Fixed, fixSummary.Scanned)
	}
	return nil
}

func archiveDownloadJSON(res archiveDownloadResult) map[string]any {
	m := map[string]any{
		"ok":                true,
		"site":              res.Site,
		"identifier":        res.Identifier,
		"file":              res.File,
		"item_url":          res.ItemURL,
		"url":               res.URL,
		"final_url":         res.FinalURL,
		"fetched":           res.Path,
		"name":              res.Name,
		"size":              res.Size,
		"content_type":      res.ContentType,
		"md5":               res.MD5,
		"sha1":              res.SHA1,
		"checksum_verified": res.Verified,
		"access":            res.Access,
	}
	if res.Connector != "" {
		m["connector"] = res.Connector
	}
	if res.IsFolder {
		m["is_folder"] = true
		m["folder_files"] = res.FolderFiles
		m["folder_dirs"] = res.FolderDirs
	}
	return m
}
