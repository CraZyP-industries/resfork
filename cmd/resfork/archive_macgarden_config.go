package main

import (
	"flag"
	"strconv"
)

const (
	keyGardenEnabled  = "archive_macintosh_garden_enabled"
	keyGardenHost     = "archive_macintosh_garden_host"
	keyGardenUser     = "archive_macintosh_garden_user"
	keyGardenPassword = "archive_macintosh_garden_password"
)

func init() {
	registerConfigKey(keyGardenEnabled, func(cfg *serverConfig, val string) error {
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		cfg.setExtra(keyGardenEnabled, strconv.FormatBool(b))
		return nil
	})
	registerConfigKey(keyGardenHost, func(cfg *serverConfig, val string) error {
		cfg.setExtra(keyGardenHost, val)
		return nil
	})
	registerConfigKey(keyGardenUser, func(cfg *serverConfig, val string) error {
		cfg.setExtra(keyGardenUser, val)
		return nil
	})
	registerConfigKey(keyGardenPassword, func(cfg *serverConfig, val string) error {
		cfg.setExtra(keyGardenPassword, val)
		return nil
	})

	registerServeFlags(func(fs *flag.FlagSet, cfg *serverConfig) func(map[string]bool) {
		en := fs.Bool("archive-macintosh-garden-enabled", false, "turn on Macintosh Garden FTP mirror connector (off by default)")
		host := fs.String("archive-macintosh-garden-host", "", "FTP mirror host[:port] for Macintosh Garden (default ftp.macintosh.garden:21)")
		return func(set map[string]bool) {
			if set["archive-macintosh-garden-enabled"] {
				cfg.setExtra(keyGardenEnabled, strconv.FormatBool(*en))
			}
			if set["archive-macintosh-garden-host"] {
				cfg.setExtra(keyGardenHost, *host)
			}
		}
	})
}
