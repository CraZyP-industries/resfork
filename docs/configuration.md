# Configuration

`resfork serve` (alias `resfork watch`) runs the watch daemon and the embedded web UI.

```sh
resfork serve --config /etc/retronas/resfork/config.yaml
```

## Precedence

ResFork applies settings in this order. Later settings win:

1. Built-in defaults.
2. The config file given by `--config`, or `/etc/retronas/resfork/config.yaml` if that file exists.
3. `RESFORK_AUTH_TOKEN`, for the authentication token only.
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

Standalone CLI commands don't read `config.yaml`. They use their own flags.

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
