# ResFork Mobile Companion Apps

Build spec for the native **ResFork-iOS** (SwiftUI) and **ResFork-Android** (Kotlin + Jetpack Compose) companion apps. Both apps are thin clients of the ResFork HTTP API on the NAS. They do not parse forks, archives, or disk images themselves.

This document was originally written against the ResFork **v0.5.0** server. The current release is **v0.7.0**. Upload (`POST /api/upload`) and Bonjour/mDNS advertising of `_resfork._tcp.local.` shipped in **v0.4.0**. **v0.5.0** adds URL fetch with on-the-fly Type/Creator and icon repair, Fix Icons, Finder flags and labels, BlueSCSI/ZuluSCSI image prep, and `snd ` / `TEXT` resource previews.

Sections marked **v0.3.0** describe behavior that has existed since that release. Sections marked **v0.4.0** or **v0.5.0** describe endpoints that shipped in those releases. Apps should still fall back to manual host entry when discovery finds nothing, and should treat a missing route as an older server.

There is no PWA and no web wrapper. Both apps are native.

## Publisher, licensing, and store plan

Locked-in plan for the native companion apps, published by **CraZyP Productions** / **CraZyP Industries LLC**. In prose, headings, and store copy, always write **ResFork** and **CraZyP**. Keep lowercase `resfork` only in CLI commands, binary names, code identifiers, repo slugs, and URLs. Do not use the registered-trademark symbol.

### Publisher and identifiers

- **Publisher:** **CraZyP Productions** / **CraZyP Industries LLC**, on both the Apple App Store and Google Play.
- **Bundle ID / Package Name:** `com.crazypindustries.resfork` on iOS and Android.

### Repos and licensing

- The public MIT repo [`CraZyP-industries/resfork`](https://github.com/CraZyP-industries/resfork) holds the server, CLI, Web UI, Docker image, and RetroNAS module. Those stay 100% free and MIT open source forever.
- The commercial native companions live in private repos `CraZyP-industries/resfork-ios` and `CraZyP-industries/resfork-android`. They talk to the public MIT server API. They do not parse forks, archives, or disk images themselves.
- Separate from the MIT code license, the **ResFork** name, **CraZyP** branding, and official ResFork app icon artwork are reserved to **CraZyP Industries LLC**.

### Pricing

**Straight Paid Upfront — $7.99 one-time.** Family Sharing ON. Zero subscriptions, zero ads, and zero tracking.

The pitch is simple: the Web UI is free and open source, and the native app is a one-time purchase.

### Support and privacy

- Support: `https://crazypproductions.com/resfork` and `support@crazypproductions.com`
- Privacy: `https://crazypproductions.com/privacy`
- App Privacy: **Data Not Collected**
- iOS `Info.plist`: `NSLocalNetworkUsageDescription` and `NSBonjourServices`

### Rollout and testing

- Launch **US-first**. Exclude EU/EEA/UK until **CraZyP Industries LLC** formation completes.
- Bundle an offline **Demo Mode** with a sample HFS+/`.dmg` and the offline Type/Creator catalog (18,984 entries, about 19k), so Apple and Google reviewers can test every screen without a live ResFork NAS on their LAN.
- Before publishing, run the full automated unit tests and XCUITest on Paul's iMac iOS Simulator.

### Store-listing guardrails

- Market the apps strictly as a **self-hosted Classic Mac NAS, HFS/HFS+/`.dmg`, and resource-fork manager**.
- Never market them as a third-party software or game downloader.
- Do not name third-party archive sites in store metadata.
- Keep mentions of voluntary quarterly server-hosting sponsorships on `https://crazypproductions.com/resfork` and GitHub, not in App Store or Google Play listings.

## 1. Shared server contract

### 1.1 Transport

- Default listen address is `:8480` (plain HTTP on the LAN).
- JSON responses use `Content-Type: application/json; charset=utf-8`.
- Errors are JSON: `{"ok": false, "error": "<message>"}`.
- Paths sent by clients are relative to the server `--root`. Absolute paths are accepted only when they resolve inside the root. Anything that escapes the root, including through symlinks, returns **403**.
- A missing path returns **404**. Other bad input usually returns **400**.
- For `POST` requests, parameters come from a JSON body when `Content-Type` starts with `application/json`. Query-string parameters fill in any key the body did not set. `GET` requests take parameters from the query string only.
- Boolean parameters accept `true`, `yes`, `on`, `1`, `false`, `no`, `off`, `0`, or empty (false), case-insensitive.

### 1.2 Authentication (v0.3.0)

Auth is off unless the server was started with `--auth-token` or `RESFORK_AUTH_TOKEN`.

When auth is on, every request whose path starts with `/api/` must send one of:

- `Authorization: Bearer <token>` (preferred for the apps)
- HTTP Basic auth, where the **password** is the token (the username is ignored)

`GET /healthz`, `GET /`, and `GET /static/` are not under `/api/` and stay open, so a client can probe version and reachability without a token.

A missing or wrong token returns **401** with `WWW-Authenticate: Bearer realm="ResFork"` and `{"ok": false, "error": "unauthorized"}`.

There is no query-string token. Do not put the token in a URL.

`GET /api/status` reports `auth_enabled` and `read_only`, but that endpoint itself requires the token when auth is on. Use `/healthz` for an unauthenticated reachability check, then call `/api/status` with the stored token.

### 1.3 Read-only mode (v0.3.0)

When the server runs with `--read-only`, `/api/*` allows `GET`, `HEAD`, and `OPTIONS`. Mutating calls return **403** `{"ok": false, "error": "server is in read-only mode"}`.

Exceptions that still work in read-only mode:

- `POST /api/audit`
- `POST /api/lookup` is listed as allowed, but the lookup handler itself only accepts `GET` and returns **405** otherwise. Clients should use `GET /api/lookup`.
- `POST /api/pack` when `download` is true
- `POST /api/set-tc`, `POST /api/fix-tc`, `POST /api/unpack`, `POST /api/migrate`, and `POST /api/hfs/extract` when `dry_run` is true

Apps should hide or disable write actions when `GET /api/status` returns `"read_only": true`.

### 1.4 Bonjour / mDNS (v0.4.0)

| Item | Value |
|---|---|
| Service type | `_resfork._tcp` |
| Domain | `local.` |
| Full name | `_resfork._tcp.local.` |
| Port | The HTTP listen port, normally `8480` |

TXT record keys (all values are UTF-8 strings):

| Key | Meaning |
|---|---|
| `version` | Server version, for example `0.7.0` |
| `api` | API path prefix advertised by the server. The shipped value is `/api` |
| `auth` | `true` if `/api/*` requires a token, otherwise `false` |
| `readonly` | `true` if the server is in read-only mode, otherwise `false` |

Clients must not trust TXT flags as authorization. After connecting, confirm with `GET /api/status`.

If discovery finds nothing (guest Wi-Fi, multicast blocked, or mDNS turned off with `--no-mdns`), the user enters host and port by hand. Default port `8480`.

### 1.5 Endpoint map

v0.3.0 does **not** have `/api/list` or `/api/typecreator`. Use the routes below.

| Endpoint | Method | Since | Purpose |
|---|---|---|---|
| `/healthz` | GET | v0.3.0 | Liveness. No auth. |
| `/api/status` | GET | v0.3.0 | Daemon status, including `read_only` and `auth_enabled` |
| `/api/activity` | GET | v0.3.0 | Recent events, newest first |
| `/api/browse?path=` | GET | v0.3.0 | List a folder (this is the share listing; not `/api/list`) |
| `/api/inspect?path=` | GET | v0.3.0 | Inspect one file or folder |
| `/api/set-tc` | POST | v0.3.0 | Set Type, Creator, and/or Finder flags |
| `/api/fix-tc` | POST | v0.3.0 | Auto-fix missing Type/Creator from rules |
| `/api/unpack` | POST | v0.3.0 | Unpack a container or archive already on the share |
| `/api/pack` | GET, POST | v0.3.0 | Pack a file as MacBinary, BinHex, or AppleSingle |
| `/api/audit` | GET, POST | v0.3.0 | Audit a folder |
| `/api/migrate` | POST | v0.3.0 | Migrate legacy AppleDouble sidecars |
| `/api/lookup` | GET | v0.3.0 | Search the Type/Creator catalog |
| `/api/rsrc?path=` | GET | v0.3.0 | Resource fork summary and rendered icons |
| `/api/hfs/ls?path=` | GET | v0.3.0 | List an HFS / HFS+ / HFSX image |
| `/api/hfs/extract` | POST | v0.3.0 | Extract an image into a folder |
| `/api/hfs/create` | POST | v0.3.0 | Pack a folder into a Classic HFS image |
| `/api/rules` | GET, PUT | v0.3.0 | Read or replace custom Type/Creator rules |
| `/api/upload` | POST | v0.4.0 | Upload a file from the phone into the drop folder |
| `/api/set-flags` | POST | v0.5.0 | Set Finder label color and Finder flags |
| `/api/fix-icons` | POST | v0.5.0 | Audit and repair icon flags on the share |
| `/api/hfs/fix-icons` | POST | v0.5.0 | Repair icon flags inside a disk image and repack it |
| `/api/hfs/bluescsi` | POST | v0.5.0 | Prepare a BlueSCSI / ZuluSCSI `.hda` or `.iso` |
| `/api/fetch` | POST | v0.5.0 | Download a URL onto the share, with optional unpack and auto-fix |

### 1.6 `GET /healthz`

```json
{"status":"ok","version":"0.3.0","backend":"xattr","watch_dir":"/data/retronas/macintosh/incoming"}
```

`version` is the build version stamped into the binary.

### 1.7 `GET /api/status`

Fields:

| Field | Type | Notes |
|---|---|---|
| `status` | string | `"ok"` |
| `version` | string | |
| `backend` | string | `xattr`, `appledouble`, or similar |
| `watch_dir` | string | Empty when watching is off |
| `watch_enabled` | bool | |
| `root` | string | Share root on the server |
| `listen` | string | |
| `auto_fix_tc` | bool | |
| `rules` | string | Custom rules file path, may be empty |
| `poll_interval` | string | Duration string, for example `"5s"` |
| `started` | string | RFC 3339 time |
| `uptime` | string | Duration string |
| `scans` | number | |
| `last_scan` | string | Omitted if there has been no scan |
| `read_only` | bool | |
| `auth_enabled` | bool | |

### 1.8 `GET /api/activity`

```json
{"events":[{"time":"2026-12-28T16:00:00Z","level":"info","action":"unpack","path":"incoming/Game.sit","detail":"-> incoming/Game [xattr]"}]}
```

Each event has `time`, `level`, `action`, `path`, and optional `detail`. Newest first. Use this for the Upload / Watch Activity screen. There is no streaming endpoint; poll.

### 1.9 `GET /api/browse?path=`

`path` is optional. Empty means the share root.

```json
{
  "path": "incoming",
  "parent": "",
  "at_root": false,
  "entries": [
    {
      "name": "Game.sit",
      "path": "incoming/Game.sit",
      "is_dir": false,
      "size": 12345,
      "data_fork_size": 12000,
      "resource_fork_size": 800,
      "type": "SITD",
      "creator": "SIT!",
      "has_finder_info": true,
      "backend": "xattr",
      "container": "macbinary",
      "sidecar": false,
      "mod_time": "2026-12-28T11:00:00-05:00"
    }
  ]
}
```

Entry fields: `name`, `path`, `is_dir`, `size`, `data_fork_size`, `resource_fork_size`, `type`, `creator`, `has_finder_info`, `mod_time`. Optional: `backend`, `container`, `sidecar`, `error`.

Folders are sorted before files, then by case-insensitive name. `parent` is `""` at the root. A path that is not a directory returns 400.

### 1.10 `GET /api/inspect?path=`

```json
{
  "ok": true,
  "file": {
    "path": "incoming/Read Me",
    "name": "Read Me",
    "backend": "xattr",
    "data_fork_size": 100,
    "resource_fork_size": 2048,
    "type": "TEXT",
    "creator": "ttxt",
    "finder_flags": "0x0000",
    "has_finder_info": true
  },
  "sidecar_style": "",
  "suggested": {"type": "TEXT", "creator": "ttxt", "rule": "text", "by": "extension"}
}
```

`file` fields: `path`, `name`, `backend`, `data_fork_size`, `resource_fork_size`, `type`, `creator`, `finder_flags` (hex string like `"0x2000"`), `has_finder_info`. Optional: `format`, `sidecar`, `is_dir`.

`suggested` is present only when Type or Creator is missing and a rule matches. `by` is `"magic"` or `"extension"`.

### 1.11 `POST /api/set-tc`

Body:

```json
{"path":"incoming/Read Me","type":"TEXT","creator":"ttxt","flags":"0x2000","backend":"xattr","dry_run":false}
```

At least one of `type`, `creator`, or `flags` is required. `type` and `creator` must be exactly 4 characters. `backend` is optional and defaults to the server backend. `dry_run` skips the write.

Success:

```json
{"ok":true,"action":"set-tc","path":"incoming/Read Me","type":"TEXT","creator":"ttxt","finder_flags":"0x2000","backend":"xattr","dry_run":false}
```

`action` is `"would set-tc"` when `dry_run` is true.

### 1.12 `POST /api/fix-tc`

Body: `{"path":"...","dry_run":true,"force":false,"recursive":true,"backend":"xattr"}`.

If `path` is a directory and `recursive` is omitted, the server recurses. `force` rewrites codes that are already set.

Success:

```json
{"ok":true,"dry_run":true,"changed":1,"results":[{"path":"a","action":"would_fix","old_type":"","old_creator":"","new_type":"TEXT","new_creator":"ttxt","rule":"text","by":"extension"}],"errors":[]}
```

`action` values include `fixed`, `would_fix`, `skipped`, and `error`.

### 1.13 `POST /api/unpack`

Unpacks a file that is **already on the share**. It does not accept an uploaded body.

Body: `{"path":"incoming/Game.bin","out":"","backend":"xattr","dry_run":false,"force":false}`.

`out` is optional. Supported inputs include MacBinary, BinHex, AppleSingle, AppleDouble, and, when `unar` is installed, StuffIt (`.sit`, `.sitx`, `.sea`) and Compact Pro (`.cpt`).

Success: `{"ok": true, "result": { ... }}`.

`result` fields: `path`, `action`, `data_fork_size`, `resource_fork_size`, `dry_run`. Optional: `output`, `format`, `type`, `creator`, `backend`, `error`, and for archives `files`, `folders`, `entries`.

Archive `entries` items: `path`, `output`, `action`, `data_fork_size`, `resource_fork_size`, optional `is_dir`, `type`, `creator`, `finder_flags`, `backend`.

### 1.14 `GET` / `POST /api/pack`

Parameters: `path`, `format` (`macbinary` default, `binhex`, or `applesingle`), `download`, `force`, `dry_run`.

- `GET /api/pack?path=...&format=macbinary` downloads the packed file (`application/octet-stream`, `Content-Disposition` attachment).
- `POST` with `"download": true` does the same download.
- `POST` without download writes the packed file next to the source. If that output exists and `force` is false, the server returns **409**.

JSON success when writing beside the file:

```json
{"ok":true,"action":"packed","path":"Read Me","output":"Read Me.bin","format":"macbinary","output_size":228,"data_fork_size":100,"resource_fork_size":0}
```

`action` is `"would_pack"` for a dry run. Output extensions: `.bin`, `.hqx`, `.as`. Packing a directory returns 400.

### 1.15 `GET` / `POST /api/audit`

Parameters: `path` (optional, defaults to root), `recursive` (defaults to true when omitted).

The report is returned directly, not wrapped in `ok`:

```json
{"root":"","files_scanned":10,"dirs_scanned":2,"issue_count":1,"counts":{"missing_type":1},"issues":[{"path":"a","kind":"missing_type","detail":"..."}]}
```

### 1.16 `POST /api/migrate`

Body: `{"path":"...","dry_run":true,"cleanup":false,"recursive":true,"from":"auto","to":"xattr"}`.

`to` defaults to the server backend. `recursive` defaults to true when omitted.

Success: `{"ok": true, "dry_run": true, "results": [ ... ]}`, plus `error` if migration reported a failure.

Each result: `sidecar`, `target`, `action`, `resource_fork_size`, `dry_run`, optional `backend`, `type`, `creator`, `reason`.

### 1.17 `GET /api/lookup`

Query parameters:

| Param | Notes |
|---|---|
| `q` | Free-text search. `query` is an alias |
| `type` | Exact 4-character Type |
| `creator` | Exact 4-character Creator |
| `ext` | Extension |
| `group` | Catalog group |
| `ignore_case` | `1` / `true` and the other boolean spellings |
| `limit` | Default 50, capped at 500. `0` means 500. Negative or non-numeric returns 400 |

Filters are combined with AND.

```json
{"total_matches":2,"returned":2,"entries":[{"type":"TEXT","creator":"ttxt","extensions":[".txt"],"magic":[],"category":"","group":"","app":"SimpleText","publisher":"","description":"","name":"","source":""}]}
```

Catalog entry fields: `type`, `creator`, `extensions`, `magic` (array of `{hex, offset, format?}`), `category`, `group`, `app`, `publisher`, `description`, `name`, `source`, optional `note`, optional `flags`.

Only `GET` is accepted. Other methods return **405**.

### 1.18 `GET /api/rsrc?path=&backend=`

`backend` is optional: `auto` (default), `xattr`, `appledouble`, or `dotunderscore`.

No resource fork:

```json
{"ok":true,"path":"Read Me","backend":"plain","has_resource_fork":false,"size":0,"count":0,"types":[],"resources":[],"icons":[]}
```

With a resource fork, the response also includes `attributes`, `versions`, `strings`, `string_lists`, `bundles`, `file_refs`, `sounds`, and `texts` when those resources exist.

- `types`: `{"type":"ICN#","count":1}`
- `resources`: `type`, `id`, `size`, `attributes`, optional `name`, optional `preview`
- `versions` (`vers`): `id`, `major`, `minor`, `bugfix`, `stage`, `region_code`, `short`, `long`, optional `non_final`
- `strings` (`STR `): `id`, `value`, optional `name`
- `string_lists` (`STR#`): `id`, `values`, optional `name`
- `bundles` (`BNDL`): `id`, `owner`, `owner_id`, `types` (`type` plus `mappings` of `local_id` / `resource_id`), optional `file_types`
- `file_refs` (`FREF`): `id`, `file_type`, `local_id`, optional `file_name`
- `icons`: `type` (`ICN#`, `ics#`, `icl8`), `id`, `width`, `height`, `data_url`, optional `name`
- `sounds` (`snd `, v0.5.0): `id`, `sample_rate`, `channels`, `bits_per_sample`, `duration_ms`, optional `name`, optional `wav_data_url`, optional `note`. `wav_data_url` is a WAV data URL (`data:audio/wav;base64,...`) for uncompressed Sound Manager Format 1 or 2 audio. Compressed or oversized sounds omit it and set `note`.
- `texts` (`TEXT`, v0.5.0): `id`, `text` (MacRoman decoded to UTF-8, line endings normalized to LF), `length`, `truncated`, `has_styl`, optional `name`

`data_url` is a PNG data URL (`data:image/png;base64,...`). Decode it locally and show it. Do not fetch it as a separate URL.

A resource fork that cannot be parsed returns **422**.

### 1.19 `GET /api/hfs/ls?path=`

`path` is required and must be a regular file inside the root.

```json
{
  "ok": true,
  "path": "images/Games.dsk",
  "volume": {
    "image": "images/Games.dsk",
    "container": "raw",
    "filesystem": "HFS",
    "volume_name": "Games",
    "allocation_block_size": 512,
    "allocation_blocks": 100,
    "free_blocks": 10,
    "file_count": 3,
    "folder_count": 1,
    "partition_offset": 0
  },
  "entries": [
    {
      "path": "Read Me",
      "name": "Read Me",
      "is_dir": false,
      "type": "TEXT",
      "creator": "ttxt",
      "finder_flags": "0x0000",
      "data_size": 100,
      "rsrc_size": 0,
      "data_fork_size": 100,
      "resource_fork_size": 0
    }
  ]
}
```

`data_size` / `rsrc_size` and `data_fork_size` / `resource_fork_size` are aliases with the same values. `created` and `modified` are optional on the volume and on entries.

Readable in v0.3.0: Classic HFS, HFS+, and HFSX in raw, Disk Copy 4.2, and APM / `.toast` containers. Compressed NDIF/UDIF images return 400. Missing image: 404. Outside root: 403. Non-GET: 405.

### 1.20 `POST /api/hfs/extract`

Body: `{"path":"images/Games.dsk","out":"images/Games-extracted","backend":"xattr","dry_run":true}`.

`out` defaults to `<image>-extracted` beside the image. The output must be a subfolder of the root, not the root itself. `backend`: `auto`, `xattr`, `appledouble`, or `dotunderscore`. Empty means the server backend.

Success includes `ok`, `path`, `out`, `output` (same as `out`), `backend`, `dry_run`, `volume`, `files`, `dirs`, `file_count`, `dir_count`, and `entries`.

Each entry: `path`, `output`, `is_dir`, `data_size`, `rsrc_size`, `action`, optional `type`, `creator`, `finder_flags`.

A failed extract returns 400 with `ok: false` and the partial `entries`.

### 1.21 `POST /api/hfs/create`

Body:

```json
{"src":"incoming/Game","out":"images/Game.dsk","name":"Game","size":"auto","format":"raw","backend":"auto"}
```

- `src` is the folder to pack. `path` is accepted as an alias for `src`.
- `out` is optional. Default is the source folder path plus `.dsk`, or `.dc42` when `format` is `dc42`. Required when packing the share root.
- `name` is the volume name.
- `size`: `auto`, or a size such as `400K`, `800K`, `1440K`, `20M`.
- `format`: `raw` (default) or `dc42`.
- `backend`: `auto` (default), `xattr`, `appledouble`, `dotunderscore`, or `plain`.

The output cannot be inside the source folder.

Success: `ok`, `src`, `out`, `output`, `volume_name`, `format`, `image_size`, `allocation_block_size`, `allocation_blocks`, `free_blocks`, `files`, `folders`, `data_bytes`, `resource_bytes`.

### 1.22 `GET` / `PUT /api/rules`

`GET /api/rules`:

```json
{"ok":true,"rules_file":"/etc/retronas/resfork/rules.json","writable":true,"read_only":false,"builtin_count":384,"rules":[]}
```

`rules` is the custom rule list, not the built-in rules. `writable` is true only when a rules file is configured and the server is not read-only.

`PUT /api/rules` replaces the custom rules. Body is either `{"rules":[ ... ]}` or a bare JSON array. Limit 2 MiB.

Each rule: `type` and `creator` (exactly 4 characters, required), optional `name`, `magic`, `magic_hex`, `offset`, `extensions`. A rule needs `magic`, `magic_hex`, or at least one extension. Extensions are normalized to start with a dot.

Success: `ok`, `rules_file`, `builtin_count`, `count`, `rules`.

If no rules file is configured, PUT returns 400. PUT is blocked in read-only mode (403).

Mobile v1 does not need a rules editor. If added later, use these two calls.

### 1.23 `POST /api/upload` (v0.4.0)

Shipped in v0.4.0. A v0.3.0 server returns 404 or 405 for this path. Apps must detect that and tell the user the server needs v0.4.0 or later.

Request, matching the share-extension design:

- Method: `POST`
- Body: the raw file bytes (`Content-Type: application/octet-stream`)
- Header `X-Filename`: the original file name, required. The server must reject names that contain `/`, `\`, or `..`, and must not write outside the drop folder.
- Query `unpack=true`: optional. After the file is stored, run the same unpack used by `POST /api/unpack` when the file is a supported container or archive.
- Query `dir=`: optional destination folder relative to the root. When omitted, the file is stored in the share root.
- Auth: same `Authorization: Bearer <token>` as other `/api/*` routes.
- Read-only servers reject the upload with 403.

Success response:

```json
{"ok":true,"uploaded":"incoming/Game.sit","name":"Game.sit","size":12345}
```

The stored path is `uploaded`, not `path`. When `unpack=true` succeeds, the unpack result is included under `unpack`.

If unpack fails after the file was stored, the server returns **422** with `ok: false`, the `uploaded` path, and an `error` string.

Since v0.7.0, an existing destination file is kept and the upload returns **409**, unless `overwrite=true` or `force=true` is sent. `force` also lets unpacking replace existing unpacked output. The server refuses to overwrite a symlink (**403**) and refuses a destination that is a directory (**400**).

The body may be the raw file bytes with `X-Filename`, or `multipart/form-data` with a `file` part. Multipart may also send `dir`, `unpack`, `force`, `backend`, and `filename`.


### 1.24 `POST /api/set-flags` (v0.5.0)

Sets Classic Mac Finder label color and Finder flags on a live file or folder.

Body fields, all optional except that at least one flag field is required:

- `path`: file or folder under `--root`
- `label`: `0`..`7`, or a label name
- `has_bundle`, `has_custom_icon`, `invisible`, `stationery`, `inited`: booleans
- `dry_run`: preview without writing
- `backend`: optional storage backend

Success includes `ok`, `path`, `finder_flags`, `label`, `label_name`, `has_bundle`, `has_custom_icon`, `invisible`, `stationery`, `inited`, `backend`, `sidecar_style`, and `dry_run`.

In read-only mode, this call is allowed only when `dry_run` is true.

### 1.25 `POST /api/fix-icons` (v0.5.0)

Audits and repairs Classic Mac icon flags on the share: `BNDL` / `HasBundle`, `-16455` / `HasCustomIcon`, folder `Icon\r`, and stale `Desktop DB` / `Desktop DF`.

Body: `{"path":"...","recursive":true,"dry_run":true,"strip_desktop_db":false,"backend":"xattr"}`.

Success includes `ok`, `path`, `dry_run`, `strip_desktop_db`, `scanned`, `changed`, `deleted`, and `results`. Each result has `path`, `action`, and optional `is_dir`, `old_flags`, `new_flags`, `changes`, `backend`, and `reason`.

In read-only mode, this call is allowed only when `dry_run` is true.

### 1.26 `POST /api/hfs/fix-icons` (v0.5.0)

Extracts an HFS, HFS+, UDIF, or NDIF disk image, repairs Finder icon flags, strips stale Desktop DB/DF, and repacks a clean Classic HFS image.

Body: `{"path":"images/Games.dsk","out":"images/Games-fixed.dsk","format":"raw","size":"auto"}`.

- `path` is the image under `--root`.
- `out` defaults to `<image>-fixed.dsk`, or `<image>-fixed.dc42` when `format` is `dc42`.
- `format`: `raw` (default) or `dc42`.
- `size`: `auto` by default.

Success includes `ok`, `input`, `output`, `out`, `volume_name`, `format`, `image_size`, `files`, `folders`, `scanned`, `changed`, `deleted`, and `results`.

This writes a new image, so read-only mode rejects it with **403**.

### 1.27 `POST /api/hfs/bluescsi` (v0.5.0)

Prepares a canonically named BlueSCSI / ZuluSCSI image from a folder or an existing disk image: `HD<id>0_512_<Label>.hda` or `CD<id>0_2048_<Label>.iso`.

Body: `{"src":"incoming/Game","out_dir":"images","id":1,"kind":"hd","label":"Game","size":"auto","strip_desktop":false,"backend":"auto"}`.

- `src` is the folder or image. `path` is accepted as an alias.
- `kind`: `hd` (default) or `cd`.
- `id`: SCSI ID `0`..`6`. Default is `1` for `hd` and `3` for `cd`.
- `out_dir` defaults to the parent of the source.
- `label` and `name` are optional. `size` defaults to `auto`.
- `backend`: `auto`, `xattr`, `appledouble`, `dotunderscore`, or `plain`.

Success includes `ok`, `src`, `out`, `output`, `filename`, `kind`, `scsi_id`, `sector_size`, `label`, `source_type`, `source_container`, and `image_size`. Hard-disk images also include `volume_name`, allocation counts, `files`, `folders`, `data_bytes`, `resource_bytes`, and `strip_desktop`.

This writes a new image, so read-only mode rejects it with **403**.

### 1.28 `POST /api/fetch` (v0.5.0)

Downloads a URL onto the share, with SSRF protection, a size cap, and an atomic write. Optional unpack and auto-fix repair missing Type/Creator codes and Finder icon flags as the file arrives.

Body: `{"url":"https://example.com/Game.sit","dir":"incoming","filename":"Game.sit","unpack":true,"auto_fix":true,"force":false,"backend":"xattr"}`.

- `url` is required. Only `http` and `https` are accepted.
- `dir` is optional and must stay inside `--root`. When omitted, the file is stored in the share root.
- `filename` is optional.
- `unpack` unpacks a supported container or archive after download.
- `auto_fix`, or `fix`, repairs missing Type/Creator codes and Finder icon flags after download and unpack.
- `force` overwrites an existing destination file. Without it, an existing name returns **409**.
- `backend`: `xattr`, `appledouble`, or `dotunderscore`.

Private, loopback, and link-local addresses are refused with **403** unless the server was started with `--allow-private-fetch` or `allow_private_fetch: true`. A download larger than the size cap returns **413**. A remote failure returns **502**.

Success includes `ok`, `url`, `final_url`, `fetched`, `name`, `size`, and `content_type`. When unpack runs, the result is under `unpack`. When auto-fix runs, `fix` has `scanned`, `fixed`, and optional `paths`, and `fixed` is also copied to the top level.

If unpack fails after the download, the server returns **422** with `ok: false` and the fetched file details.

This writes to the share, so read-only mode rejects it with **403**.

## 2. Native iOS companion (`ResFork-iOS`)

SwiftUI, iOS 17+. Plain HTTP to the LAN server. No PWA.

### 2.1 Xcode layout

| Target / package | Role |
|---|---|
| `ResForkApp` | SwiftUI app: discovery, browsing, lookup, HFS, activity |
| `ResForkShareExtension` | Share Extension for Safari and Files |
| `ResForkKit` | Local Swift package shared by the app and the extension: API client, models, discovery helpers, token storage |

Shared storage:

- App Group, for example `group.com.crazypindustries.resfork`, holding the selected server host, port, and non-secret preferences in the group's `UserDefaults`.
- Keychain access group shared by the app and the extension, holding the auth token. Do not store the token in `UserDefaults`.

Info.plist requirements:

- `NSLocalNetworkUsageDescription`: explain that ResFork looks for servers on the local network.
- `NSBonjourServices`: `_resfork._tcp`.
- App Transport Security: allow local networking (`NSAllowsLocalNetworking`) so plain HTTP to LAN addresses works. Do not allow arbitrary loads to the public internet.

### 2.2 Discovery

Use `Network.framework`:

```swift
let browser = NWBrowser(for: .bonjour(type: "_resfork._tcp", domain: "local."), using: .tcp)
```

Resolve each result to host and port. Read TXT keys `version`, `api`, `auth`, and `readonly` when the browse result includes them.

Always offer **Add server manually** (host, port default `8480`, optional token). Save manual servers beside discovered ones.

On launch, probe `GET /healthz`. If the saved token is required, `GET /api/status` returns 401 until the user enters it.

### 2.3 Share Extension

Accept files and URLs that resolve to files, including `.sit`, `.sitx`, `.sea`, `.cpt`, `.bin`, `.hqx`, `.as`, `.dsk`, `.img`, and `.dc42`.

Flow:

1. Read the shared file.
2. Load the selected server and token from the App Group and Keychain.
3. `POST /api/upload` with `Content-Type: application/octet-stream`, `X-Filename` set to the original name, and `Authorization: Bearer <token>` when a token is stored.
4. Offer an **Unpack after upload** toggle that adds `unpack=true`.
5. Show success with the returned `uploaded` path, or a clear error (401 token, 403 read-only, or upload not supported on this server).

Use a background `URLSession` only if large uploads need to continue after the extension closes. Otherwise a normal upload task is enough for the first release.

### 2.4 Screens

1. **Servers.** Discovered `_resfork._tcp` services plus manual entries. Show version, auth, and read-only badges from TXT, then refresh from `/api/status`.
2. **Share Browser & Inspector.** `GET /api/browse`. Tap a file for `GET /api/inspect`. Show data fork size, resource fork size, Type, Creator, Finder flags, backend, and `suggested` when present. Actions: set Type/Creator (`POST /api/set-tc`), preview and apply fix (`POST /api/fix-tc`), unpack (`POST /api/unpack`), download packed file (`GET /api/pack?path=&format=`). Resource section calls `GET /api/rsrc` and renders `icons[].data_url` PNG previews for `ICN#`, `ics#`, and `icl8`, plus `vers`, `STR `, `STR#`, `BNDL`, and `FREF` summaries. v0.5.0 also returns `sounds` (`snd `) with a playable `wav_data_url`, and `texts` (`TEXT`) decoded from MacRoman. The inspector can also call `POST /api/set-flags` and `POST /api/fix-icons`.
3. **HFS Disk Images.** Pick an image from the browser. `GET /api/hfs/ls?path=` shows volume info and entries. Extract with `POST /api/hfs/extract` (dry run first). Pack a folder with `POST /api/hfs/create`. v0.5.0 can also repair icons inside an image with `POST /api/hfs/fix-icons` and prepare a BlueSCSI / ZuluSCSI image with `POST /api/hfs/bluescsi`.
4. **Type/Creator Lookup.** `GET /api/lookup` with `q`, `type`, `creator`, `ext`, `group`, `ignore_case`, and `limit`. Show catalog fields and allow copying `TYPE/CREA`.
5. **Upload / Watch Activity.** `GET /api/activity`, newest first, plus the result of uploads started from the app or the Share Extension.

Respect `read_only`: keep dry-run and download actions, disable writes.

## 3. Native Android companion (`ResFork-Android`)

Kotlin and Jetpack Compose, min SDK 26.

### 3.1 Gradle modules

| Module | Role |
|---|---|
| `app` | Application, navigation, share-intent activity |
| `core:network` | OkHttp/Retrofit or Ktor client, DTOs matching the JSON fields above, auth interceptor, NSD discovery |
| `feature:servers` | Server list, discovery, manual host |
| `feature:browse` | Share browser, inspector, resource icons |
| `feature:hfs` | HFS list, extract, create |
| `feature:lookup` | Type/Creator catalog |
| `feature:activity` | Upload and watch activity |

`core:network` owns the token. Store it with Android Keystore-backed encrypted storage (EncryptedSharedPreferences or the current AndroidX equivalent). Store host and port in ordinary preferences.

Permissions: `INTERNET` and `ACCESS_NETWORK_STATE`. Add `ACCESS_WIFI_STATE` and `CHANGE_WIFI_MULTICAST_STATE` only if NSD discovery needs a multicast lock on the target devices.

Cleartext HTTP to the LAN must be allowed for the configured local hosts (network security config). Do not allow cleartext globally for arbitrary internet hosts.

### 3.2 Discovery

`NsdManager.discoverServices("_resfork._tcp.", NsdManager.PROTOCOL_DNS_SD, listener)`.

Resolve host, port, and TXT attributes `version`, `api`, `auth`, `readonly`. Stop discovery when the screen leaves the foreground.

Manual host and port fallback is required, same as iOS. Default port `8480`.

### 3.3 Share intents

Register an activity for:

- `android.intent.action.SEND`
- `android.intent.action.SEND_MULTIPLE`

Accept `content://` and `file://` streams. Read the display name from `OpenableColumns.DISPLAY_NAME`, falling back to the URI's last path segment.

For each file, `POST /api/upload` with the raw bytes, `X-Filename`, and the bearer token when set. Offer **Unpack after upload** (`unpack=true`). For `SEND_MULTIPLE`, upload one file per request and show a per-file result.

Typical types: `.sit`, `.bin`, `.hqx`, `.dsk`, plus the other containers ResFork unpacks.

### 3.4 Screens

Match the iOS screens:

1. Servers
2. Share Browser & Inspector, including PNG icons decoded from `/api/rsrc` `data_url`
3. HFS Disk Images
4. Type/Creator Lookup
5. Upload / Watch Activity

Same read-only and 401 handling as iOS.

## 4. Phased build plan

### Phase A — MVP

- Server: `POST /api/upload` and `_resfork._tcp` shipped in v0.4.0. v0.5.0 adds the fetch, icon, flags, BlueSCSI, and sound/text preview endpoints above.
- iOS and Android: manual server entry, discovery, `/healthz`, `/api/status`, token prompt, share browser (`/api/browse`), inspector (`/api/inspect`), lookup (`/api/lookup`).
- No share extension yet. In-app upload can use `POST /api/upload`, which shipped in v0.4.0.

### Phase B — Share extensions

- iOS Share Extension and Android `SEND` / `SEND_MULTIPLE`.
- `POST /api/upload` with `X-Filename` and optional `unpack=true`.
- Activity screen from `/api/activity`.

### Phase C — HFS and resource inspector

- `/api/rsrc` icon and resource details.
- `/api/hfs/ls`, `/api/hfs/extract`, `/api/hfs/create`.
- Write actions: `set-tc`, `fix-tc`, `unpack`, `pack`, honoring read-only mode.

### Phase D — Release

- Confirm the upload response shape against the shipped v0.4.0+ server (`uploaded`, not `path`).
- Test auth on, auth off, read-only, discovery blocked, and a v0.3.0 server that has no upload route.
- Include the offline Demo Mode so store reviewers can test every screen without a live NAS.
- Run full automated unit tests and XCUITest on Paul's iMac iOS Simulator before publishing.
- TestFlight / Play internal testing, US-first. No PWA.

## 5. Client rules

- Prefer `Authorization: Bearer <token>`.
- Treat unknown JSON fields as ignorable so later server versions do not break the apps.
- Show the server `error` string to the user.
- Never send paths outside the share. The server enforces this with 403, and the apps should only navigate paths returned by `/api/browse`.
- Do not log tokens.
