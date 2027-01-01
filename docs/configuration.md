# Configuration

`resfork serve` (alias `resfork watch`) runs the watch daemon and the embedded web UI.

```sh
resfork serve --config /etc/retronas/resfork/config.yaml
```

## Precedence

ResFork applies settings in this order. Later settings win:

1. Built-in defaults.
2. The config file given by `--config`, or `/etc/retronas/resfork/config.yaml` if that file exists.
3. `RESFORK_AUTH_TOKEN`, for the authentication token only. Internet Archive credentials have their own [precedence](#internet-archive-credentials).
4. Command-line flags that you pass explicitly.

## Server flags and config keys

| `serve` flag | `config.yaml` key (aliases) | Default | Meaning |
|---|---|---|---|
| `--config PATH` | — | `/etc/retronas/resfork/config.yaml` if present | Config file. An explicitly named file must exist. |
| `--listen ADDR` | `listen` (`listen_addr`, `address`, `port`) | `:8480` | Web UI and API address. The `port` key takes only a number, such as `8480`. |
| `--watch DIR` | `watch` (`watch_dir`) | None (watcher off) | Drop folder to scan for new files. It must exist. |
| `--root DIR` | `root` (`share_root`) | `--watch`, else current directory | Share root for browsing and API actions. It must exist. |
| `--backend BACKEND` | `backend` | `xattr` | Storage for the watcher and default for API writes: `xattr`, `appledouble`, or `dotunderscore`. |
| `--auto-fix-tc` | `auto_fix_tc` (`autofix_tc`) | `false` | Fill missing Type/Creator codes on new and unpacked files in the watch folder. |
| `--rules PATH` | `rules` (`rules_file`) | None | Custom Type/Creator rules file. The server starts if it doesn't exist yet, so you can create it through the API. |
| `--poll-interval DUR` | `poll_interval` (`poll`) | `5s` | Time between scans. Must be positive. The config file also accepts a plain number of seconds. |
| `--read-only` | `read_only` (`readonly`) | `false` | Disable changing API operations and the watcher. Read-only previews still work. See [HTTP API](api.md#read-only-mode). |
| `--auth-token TOKEN` | `auth_token` (`token`) | None | Require this token for `/api/` requests. Prefer `RESFORK_AUTH_TOKEN` over putting a token on the command line. |
| `--unar PATH` | `unar` (`unar_path`) | `RESFORK_UNAR`, else `unar` in `PATH` | Path or command name of `unar`. |
| `--max-upload-mb N` | `max_upload_mb` | `512` | Maximum size in MiB for one upload or direct URL download through the server. Must be positive. |
| `--mdns` | `mdns` | `true` | Advertise `_resfork._tcp.local.` on the LAN with Bonjour/mDNS. Use `--mdns=false` to turn it off. |
| `--no-mdns` | — | `false` | Turn off mDNS. Takes precedence over `--mdns`. |
| `--mdns-name NAME` | `mdns_name` | `ResFork` | mDNS service instance name. |
| `--allow-private-fetch` | `allow_private_fetch` | `false` | Let `/api/fetch` download from loopback, private, link-local, and other blocked addresses. |
| `--archive-credentials-file PATH` | `archive_credentials_file` | None | JSON file containing your Internet Archive keys. See [Internet Archive credentials](#internet-archive-credentials). |
| `--archive-credentials-store PATH` | `archive_credentials_store` | None | Writable JSON file outside the share. Enables saving Internet Archive keys through the API. |
| — | `archive_access_key`, `archive_secret_key` | None | Your Internet Archive access key and secret key, stored directly in the config file. |
| — | `archive_logged_in_user`, `archive_logged_in_sig` | None | Optional Internet Archive login cookies, used together with the keys. |
| `--archive-internet-archive-enabled` | `archive_internet_archive_enabled` | `false` | Turn on Internet Archive search, item file listing, and connector downloads, including **Search archive.org** on the web UI **Add files** page. |
| `--archive-cache-dir DIR` | `archive_cache_dir` | user cache directory, `resfork/archive` | Directory outside the share for cached archive searches, listings, and pause state. |

To turn off a boolean that the config file enables, pass the flag as `--auto-fix-tc=false`, `--read-only=false`, or `--allow-private-fetch=false`.

## Config file

```yaml
# config.yaml
listen: 0.0.0.0:8480
root: /srv/mac
watch: /srv/mac/incoming
backend: xattr
auto_fix_tc: true
rules: /srv/mac-config/rules.json
poll_interval: 5s
read_only: false
max_upload_mb: 512
mdns: true
mdns_name: ResFork
allow_private_fetch: false
```

The file is a simple list of `key: value` lines, not full YAML. `key = value` also works. Keys ignore case and may use `_` or `-`. You can wrap values in quotes, add `#` comments, and use an optional `---` line or a `resfork:` or `server:` header. Booleans accept `true`, `yes`, `on`, `1`, `false`, `no`, `off`, and `0`. Unknown keys stop the server with an error.

## Environment variables

| Variable | Meaning |
|---|---|
| `RESFORK_AUTH_TOKEN` | Server authentication token. Overrides the config file; `--auth-token` overrides it. |
| `RESFORK_UNAR` | Path or command name of `unar`, used when no explicit path is given. |
| `RESFORK_ARCHIVE_ACCESS_KEY`, `RESFORK_ARCHIVE_SECRET_KEY` | Your Internet Archive access key and secret key. Set both. |
| `RESFORK_ARCHIVE_CREDENTIALS_FILE` | Path to a JSON file containing your Internet Archive keys, such as a Docker secret. |
| `RESFORK_ARCHIVE_LOGGED_IN_USER`, `RESFORK_ARCHIVE_LOGGED_IN_SIG` | Optional Internet Archive login cookies. Set both along with the two key environment variables. |

Standalone CLI commands don't read `config.yaml` by default. `resfork fetch --config PATH` reads only the Internet Archive credential settings from that file.

## Internet Archive credentials

Get your access key and secret key from [archive.org S3 keys](https://archive.org/account/s3.php). ResFork uses them for direct downloads from archive.org. See [Archive integration](archive-integration.md#downloading-with-your-internet-archive-account).

Use environment variables:

```sh
export RESFORK_ARCHIVE_ACCESS_KEY='YOUR_ACCESS_KEY'
export RESFORK_ARCHIVE_SECRET_KEY='YOUR_SECRET_KEY'
resfork serve --root /srv/mac
```

Or create a separate JSON file, readable only by its owner:

```json
{"access_key": "YOUR_ACCESS_KEY", "secret_key": "YOUR_SECRET_KEY"}
```

```sh
chmod 600 /etc/resfork/archive.json
resfork serve --root /srv/mac --archive-credentials-file /etc/resfork/archive.json
```

For Docker, mount this file as a secret and set `RESFORK_ARCHIVE_CREDENTIALS_FILE=/run/secrets/archive_credentials` in the container. The container's user must be able to read the mounted file.

The config file can name that file or contain the keys itself:

```yaml
archive_credentials_file: /run/secrets/archive_credentials
```

```yaml
archive_access_key: YOUR_ACCESS_KEY
archive_secret_key: YOUR_SECRET_KEY
```

Internet Archive says that downloading access-restricted content requires logged-in cookies. If your S3 keys aren't enough for an item, you can add your own `logged-in-user` and `logged-in-sig` cookies. In the JSON file, add `logged_in_user` and `logged_in_sig`. In the config file, use `archive_logged_in_user` and `archive_logged_in_sig`. The official command `ia configure --print-cookies` prints these cookies after you run `ia configure`. Don't share that command's output. Cookies expire, and ResFork treats them as secrets too.

ResFork uses the first source that is set. It doesn't mix sources:

1. The `--archive-credentials-file` flag.
2. Environment variables containing the keys, or `RESFORK_ARCHIVE_CREDENTIALS_FILE`. Don't set both forms.
3. The config file, with either inline keys or `archive_credentials_file`. Don't use both.
4. Credentials saved through the API in `archive_credentials_store`.

An incomplete or unreadable source is an error. ResFork doesn't fall back to another source. If no source is set, ResFork downloads without an account.

Keep credential files, and any config file containing keys, outside the server's root and watch directories. The server refuses to load credentials from inside those directories. Use `chmod 600` on files that contain keys. ResFork reads credential files again for each download, so replacing a file takes effect without a restart.

Everyone who can fetch through one ResFork server uses that server's configured Internet Archive account. Set `RESFORK_AUTH_TOKEN` on a server that stores these keys. Downloaded files are saved in the share, where people with access to the share can read them.

## How watching works

The watcher scans the whole watch folder once at startup and then every `--poll-interval`.

- A file is processed only after its size and modification time stay the same between two scans.
- It ignores `.resfork-*`, `.DS_Store`, `*.part`, `*.partial`, and `*.tmp` files.
- It unpacks `.bin`, `.hqx`, and `.as` containers, and other files whose content is recognized as a container, next to the original. The original file stays.
- It extracts StuffIt and Compact Pro archives next to the archive. If any top-level output already exists, it skips the archive.
- It turns a lone `._name` or `.AppleDouble/name` sidecar into a file called `name`.
- It merges a sidecar into its matching file. With the `xattr` backend, it keeps existing xattr metadata instead of replacing it. If the resource fork doesn't fit in an xattr, the sidecar remains.
- With `--auto-fix-tc`, it fills missing Type/Creator codes. It skips names that start with a dot.
- Each file version is handled once while the daemon runs. The daemon keeps the original sidecars.

## Discovery, logs, and shutdown

The mDNS advertisement includes the version, whether authentication is on, whether the server is read-only, and the instance name. If mDNS can't start, the server logs a warning and keeps running.

The daemon writes structured logs to stdout. It keeps the last 200 activity events in memory. `SIGTERM` or `SIGINT` starts a graceful shutdown, with up to 10 seconds for HTTP requests. The daemon doesn't need root privileges.

## Security

Without a token, the API has no authentication. Set `RESFORK_AUTH_TOKEN` or bind to `127.0.0.1` on networks you don't fully trust. The server itself speaks HTTP; use a reverse proxy if you need HTTPS. Use `--read-only` to let people browse without changing files.

## Additional archive connectors

All connectors are off by default:

```yaml
archive_info_mac_enabled: false
archive_info_mac_mirror: https://ftp.nluug.nl/pub/pub/infomac/

archive_asimov_enabled: false
archive_asimov_mirror: https://mirrors.apple2.org.za/ftp.apple.asimov.net/

archive_apple2_docs_enabled: false
archive_apple2_docs_mirror: https://mirrors.apple2.org.za/Apple%20II%20Documentation%20Project/

archive_hotline_enabled: false
archive_hotline_servers: "Retro=hotline.example.com:5500"
archive_hotline_trackers: ""
archive_macintosh_garden_enabled: false
archive_macintosh_garden_host: ftp.macintosh.garden:21

archive_site_credentials_file: /etc/resfork/site-credentials.json
```

`archive_site_credentials_file` must live outside the share root and watch directories and uses JSON format:

```json
{
  "hotline": {
    "servers": {
      "hotline.example.com:5500": {"login": "user", "password": "secret"}
    }
  }
}
```

### Macintosh Garden FTP mirror

`archive_macintosh_garden_enabled` is `false` by default. On the server, use `--archive-macintosh-garden-enabled` to turn it on. For one command, use `resfork archive ... --connector macintosh-garden --enable`.

| Setting | Default | Meaning |
|---|---|---|
| `archive_macintosh_garden_enabled` | `false` | Turns on the Macintosh Garden FTP mirror connector. |
| `archive_macintosh_garden_host` | `ftp.macintosh.garden:21` | FTP mirror `host` or `host:port`; also `--archive-macintosh-garden-host` on the server. |
| `archive_macintosh_garden_user` | `mirror` | FTP mirror login. |
| `archive_macintosh_garden_password` | `mirror` | FTP mirror password. |

Alternatively, override the login and password in `archive_site_credentials_file`, which takes precedence over the config file:

```json
{
  "sites": {
    "macintosh-garden": {"login": "mirror", "password": "mirror"}
  }
}
```

Connections are made one at a time with at least 5 seconds between FTP sessions. Listings and the search index are cached for 6 hours. See [Macintosh Garden FTP mirror](archive-integration.md#macintosh-garden-ftp-mirror).

### Apple II Documentation Project

| Setting | Default | Meaning |
|---|---|---|
| `archive_apple2_docs_enabled` | `false` | Turns on the Apple II Documentation Project connector and matching manuals. |
| `archive_apple2_docs_mirror` | `https://mirrors.apple2.org.za/Apple%20II%20Documentation%20Project/` | HTTPS mirror URL; also `--archive-apple2-docs-mirror` on the server. |

On the server, use `--archive-apple2-docs-enabled` to turn it on. For one command, use `resfork archive ... --connector apple2-docs --enable`. Requests are spaced at least 2 seconds apart, and listings and the recursive index are cached for 24 hours. See [Apple II Documentation Project](archive-integration.md#apple-ii-documentation-project).

When this connector is enabled, each matching manual is returned with a BookletVault version 1 record in the `record` field, with `source: apple2_docs`. Its `record.source_url` uses `archive_apple2_docs_mirror` when that setting is changed.

## Apple II Diskware connector

The Apple II Diskware connector is off by default:

```yaml
archive_apple2_diskware_enabled: false
archive_apple2_diskware_mirror: https://mirrors.apple2.org.za/Apple%20II%20Diskware/
```

| Setting | Default | Meaning |
|---|---|---|
| `archive_apple2_diskware_enabled` | `false` | Turns on the Apple II Diskware connector. Also `--archive-apple2-diskware-enabled` on the server. |
| `archive_apple2_diskware_mirror` | `https://mirrors.apple2.org.za/Apple%20II%20Diskware/` | HTTPS mirror URL, without a username or password. Also `--archive-apple2-diskware-mirror` on the server. |

For one command, use `resfork archive ... --connector apple2-diskware --enable`. Enable `archive_apple2_docs_enabled` as well to find matching manuals for downloaded disks. See [Apple II Diskware](archive-integration.md#apple-ii-diskware).
