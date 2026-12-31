# ResFork

**[Read the full ResFork documentation](https://crazyp-industries.github.io/resfork/).**

**Coming next: Apple II, Amiga, RISC OS and more. See the [ResFork Roadmap](ROADMAP.md) ([web version](https://crazyp-industries.github.io/resfork/roadmap/)).**

> **Status:** [v0.8.0](https://github.com/CraZyP-industries/resfork/releases/tag/v0.8.0) is the latest release. The Docker image is `ghcr.io/crazyp-industries/resfork`, with tags `0.8.0`, `0.8`, and `latest`. ResFork is written in Go with no external Go dependencies; unpacking StuffIt, Compact Pro, DiskDoubler, and PackIt archives uses the external `unar` tool; Mac ZIP archives are unpacked in pure Go. See the [changelog](CHANGELOG.md) for changes in each release.

Classic Mac OS file, resource fork, and Type/Creator manager for Linux NAS, Netatalk 4, and Samba vfs_fruit shares (CraZyP Productions).

Classic Mac files have two forks (data and resource) plus Finder metadata such as the Type and Creator codes. Linux file systems can only hold one stream per file, so servers store the extra pieces elsewhere:

- **Netatalk 4** (`ea = sys`) and **Samba vfs_fruit** (`fruit:metadata = netatalk`, `fruit:resource = xattr`) keep Finder info in the `user.org.netatalk.Metadata` extended attribute and the resource fork in `user.org.netatalk.ResourceFork`.
- **Netatalk 2** keeps them in `.AppleDouble/<name>` files (with `.AppleDouble/.Parent` for folders).
- **macOS** writes `._<name>` AppleDouble sidecar files when it copies to file systems without native forks.

ResFork reads and writes all of these, unpacks and packs the old transfer formats, moves legacy sidecars into xattrs, audits a share, and repairs missing Type/Creator codes.

## Build

```sh
git clone https://github.com/CraZyP-industries/resfork.git
cd resfork
go build -ldflags "-X main.version=0.8.0" -o resfork ./cmd/resfork
./resfork version
```

Docker (static binary plus the `unar` tool, debian-slim image). You can use the published image:

```sh
docker pull ghcr.io/crazyp-industries/resfork:0.8.0
docker run -d --name resfork -p 8480:8480 -e RESFORK_AUTH_TOKEN -v /srv/retronas/shares:/data ghcr.io/crazyp-industries/resfork:0.8.0
```

Or build it yourself:

```sh
docker build --build-arg VERSION=0.8.0 -t resfork .
# CLI command
docker run --rm -v /srv/retronas/shares:/data resfork audit -r /data/mac
# Daemon + web UI (the image default command is `serve` on port 8480)
docker run -d --name resfork -p 8480:8480 -e RESFORK_AUTH_TOKEN -v /srv/retronas/shares:/data resfork
```

Set RESFORK_AUTH_TOKEN in your shell before these commands. By default the image is read-only, does not watch or automatically unpack the mounted folder, runs as user 568, and refuses to start without an access token. See [Install](docs/install.md#docker) for writable and watch setups and for keeping the earlier image defaults.

## Commands

| Command | What it does |
|---|---|
| `resfork inspect [--json] [-r] <path...>` | Show data fork size, resource fork size, Type, Creator, Finder flags, and backend (`xattr`, `appledouble`, `macbinary`, `binhex`, `applesingle`, `plain`) |
| `resfork set-tc --type XXXX --creator YYYY [--flags 0xNNNN] [--backend ...] [--dry-run] <path...>` | Set Type, Creator, and Finder flags on live files |
| `resfork fix-tc [--dry-run] [--force] [--only-missing] [--rules file.json] [-r] <path...>` | Detect and repair missing Type/Creator codes |
| `resfork set-flags [--label 0..7\|name] [--has-bundle true\|false] [--has-custom-icon true\|false] [--invisible true\|false] [--stationery true\|false] [--inited true\|false] [--backend ...] <path...>` | Set Classic Mac Finder flags and label color on live files or folders |
| `resfork fix-icons [--dry-run] [-r] [--strip-desktop-db] [--backend ...] [--json] <path...>` | Audit and repair Classic Mac icon flags (`BNDL`/`HasBundle`, `-16455`/`HasCustomIcon`, `Icon\r`, stale `Desktop DB`/`Desktop DF`) |
| `resfork unpack [--out dir] [--backend xattr\|appledouble\|dotunderscore] [--dry-run] [--force] [--unar path] <path...>` | Unpack `.bin`, `.hqx`, `.as`, `._*`, or `.AppleDouble/<name>` into live forked files, or extract StuffIt `.sit`/`.sitx`/`.sea`, Compact Pro `.cpt`, DiskDoubler `.dd`, PackIt `.pit`, and Mac `.zip` archives |
| `resfork bundle [--format zip\|hfs] [--out file] <folder>` | Save a folder as one Mac ZIP (with `__MACOSX` AppleDouble forks) or Classic HFS disk image |
| `resfork repack [--format hfs\|zip] [--out file] <archive>` | Convert an archive into an HFS disk image or Mac ZIP that older Macs can open |
| `resfork pack [--out dir] [--format macbinary\|binhex\|applesingle] [--force] [-r] <path...>` | Pack live forked files into MacBinary III `.bin` (default) for FAT, HTTP, or Windows transfer |
| `resfork migrate [--from auto\|appledouble\|dotunderscore] [--to xattr\|appledouble\|dotunderscore] [--cleanup] [--dry-run] [-r] <dir>` | Move legacy sidecar metadata into Netatalk 4 / vfs_fruit xattrs (or the other sidecar style) |
| `resfork audit [--json] [-r] <dir>` | Report orphaned sidecars, missing Type/Creator, zero-byte resource forks, corrupt AppleDouble headers, duplicate metadata, and file name encoding issues |
| `resfork rsrc ls [--backend auto\|xattr\|appledouble\|dotunderscore] [--json] <file>` | Show the resources in one file's resource fork (read-only; `list` is an alias for `ls`) |
| `resfork hfs ls [--json] <image>` | List an HFS, HFS+, or HFSX disk image: volume name, dates, and every folder and file with path, Type, Creator, Finder flags, and data/resource fork sizes |
| `resfork hfs extract [--out dir] [--backend xattr\|appledouble\|dotunderscore] [--dry-run] [--json] <image>` | Extract an HFS, HFS+, or HFSX disk image, keeping data forks, resource forks, Type/Creator, Finder flags, and dates |
| `resfork hfs create [--name vol] [--size auto\|20M\|...] [--format raw\|dc42] [--json] <src-dir> <out-image>` | Pack a folder into a Classic HFS disk image (`.dsk`/`.img`/`.dc42`) with forks and metadata intact |
| `resfork hfs bluescsi [--out-dir dir] [--id 0..6] [--kind hd\|cd] [--label name] [--size auto\|40M\|...] [--strip-desktop] [--json] <src>` | Prepare a canonically named BlueSCSI / ZuluSCSI SD-card image (`HD<id>0_512_<Label>.hda` or `CD<id>0_2048_<Label>.iso`) from a folder or existing disk image |
| `resfork fetch [--dir dir] [--filename name] [--unpack] [--fix] [--force] [--backend ...] [--allow-private-fetch] [--json] <url>` | Download an ad-hoc Classic Mac archive/image URL with SSRF protection, size cap, atomic write, optional auto-unpack, and `--fix` Type/Creator + Finder icon repair |
| `resfork hfs fix-icons [--size auto\|...] [--format raw\|dc42] [--json] <in-image> <out-image>` | Extract an HFS/HFS+/UDIF/NDIF disk image, repair Finder icon flags, strip stale Desktop DB/DF, and repack into a clean Classic HFS image |
| `resfork lookup [--type XXXX] [--creator YYYY] [--ext .xxx] [--group text] [--query text] [--ignore-case] [--limit N] [--json] [text]` | Search the built-in Classic Mac OS Type/Creator catalog |
| `resfork version [--json]` | Print the version |
| `resfork serve [options]` (alias `watch`) | Run the watch daemon and embedded web UI (default port 8480) |

Every command except `serve` and `watch` accepts `--json` for machine-readable output (RetroNAS shell/dialog wrappers). Exit codes: `0` on success, `1` on an error, `2` for an unknown command.

Flags may go before or after the paths.

### Resource forks (`rsrc`)

```sh
resfork rsrc ls "StuffIt Expander"
resfork rsrc ls --backend dotunderscore "Read Me"
resfork rsrc ls --json "Read Me.hqx"
```

`resfork rsrc ls` takes exactly one file and never changes it. The default, `--backend auto`, detects where the resource fork is stored and can also read it directly from MacBinary, BinHex, AppleSingle, and AppleDouble files. `xattr` reads only the Netatalk xattr, `appledouble` reads an AppleDouble sidecar, and `dotunderscore` reads only `._<name>`.

The text output lists each resource's type, ID, size, and name, with short previews where available. It shows version (`vers`) and bundle (`BNDL`) details and counts icons, sounds, and text. A file with no resource fork prints `no resource fork` and exits successfully.

With `--json`, the output has `path`, `backend`, `has_resource_fork`, `size`, and, when there is a resource fork, `inspect`. The `inspect` object holds the decoded versions, strings (`STR `, `STR#`), bundles, and file references (`FREF`), plus icons (`ICN#`, `ics#`, `icl8`) as PNG data URLs, uncompressed `snd ` sounds as WAV data URLs (up to 8 MiB each), and `TEXT` decoded to UTF-8 (the first 8 KiB of each).

## StuffIt and Compact Pro archives

`resfork unpack` also extracts Classic Mac archives: StuffIt (`.sit`, including StuffIt 5), StuffIt X (`.sitx`), StuffIt self-extracting archives (`.sea`), and Compact Pro (`.cpt`). Archives are recognized by magic bytes (`SIT!`, `StuffIt (c)1997-`, `StuffIt!`, or the Compact Pro header) or by extension.

This uses the external `unar` tool from The Unarchiver. Install it with `apt install unar` or `brew install unar`, or point ResFork at it with `unpack --unar /path/to/unar`, the `RESFORK_UNAR` environment variable, or `unar: /path/to/unar` in the serve config file. Without `unar`, archive unpacking fails with a clear error; everything else keeps working. The Docker image includes `unar`.

Extracted files are written into `--out` (default: the archive's folder). Resource forks and Finder info (Type, Creator, Finder flags) come from the AppleDouble `._*` files that `unar -forks hidden` writes, and are stored in the chosen backend. Modification dates are kept. Resource-fork-only files (such as some images) become empty data files with their resource fork attached. Paths that would escape the output folder, symlinks, and writes through existing symlinks are refused. If `--backend xattr` is used but a resource fork is too large for an extended attribute on that file system (ext4 limits one attribute to 4 KiB), that file's metadata is kept in a `._*` AppleDouble sidecar instead.

`--dry-run` lists what would be extracted, and `--json` adds `files`, `folders`, and an `entries` list to the result. The web UI unpack action handles these archives too.

## Watch daemon and web UI (`serve` / `watch`)

`resfork serve` (or `resfork watch`) runs a polling watch daemon plus an embedded web UI. Everything is in the single binary; the UI has no external CDN links.

```sh
resfork serve --config /etc/retronas/resfork/config.yaml \
  --listen 0.0.0.0:8480 \
  --watch /data/retronas/macintosh/incoming \
  --root /data/retronas/macintosh \
  --backend xattr --auto-fix-tc --poll-interval 5s
```

| Flag | Default | Meaning |
|---|---|---|
| `--config PATH` | `/etc/retronas/resfork/config.yaml` if it exists | Config file |
| `--listen ADDR` | `:8480` | Web UI / API listen address |
| `--watch DIR` | (none: watcher off) | Drop folder to watch |
| `--root DIR` | `--watch`, else current directory | Share root for browsing and actions |
| `--backend xattr\|appledouble\|dotunderscore` | `xattr` | Where unpacked forks and metadata are stored |
| `--auto-fix-tc` | off | Run `fix-tc` on new and unpacked files in the watch folder |
| `--rules PATH` | (none) | Custom Type/Creator `rules.json` |
| `--poll-interval DUR` | `5s` | How often the watch folder is scanned |

Command-line flags override the config file. See [Configuration](docs/configuration.md) for every server flag. The config file is a simple `key: value` list (no external YAML library):

```yaml
# /etc/retronas/resfork/config.yaml
listen: 0.0.0.0:8480
watch: /data/retronas/macintosh/incoming
root: /data/retronas/macintosh
backend: xattr
auto_fix_tc: true
rules: /etc/retronas/resfork/rules.json
poll_interval: 5s
```

Keys may use `_` or `-`. An optional `resfork:` section header, quotes, and `#` comments are allowed.

The daemon logs structured key=value lines to stdout (journald-friendly), handles `SIGTERM`/`SIGINT` with a graceful HTTP shutdown, and needs no root privileges, so it can run as `retronas:retronas`.

### How watching works

- The watch folder is scanned every `--poll-interval`.
- A file is only handled once its size and modification time are unchanged between two scans, so a file that is still being copied is not unpacked mid-transfer. Temporary names (`.resfork-*`, `*.part`, `*.partial`, `*.tmp`) are ignored.
- `.bin`, `.hqx`, `.as` containers, `._*` sidecars without a data file, and files inside `.AppleDouble/` are unpacked into the configured backend next to the container. If the output file already exists it is left alone.
- StuffIt `.sit`/`.sitx`/`.sea` and Compact Pro `.cpt` archives (detected by magic bytes or extension) are extracted next to the archive with `unar`. If any top-level output already exists, the archive is skipped, so it is not unpacked again on later scans.
- An AppleDouble pair (`._name` + `name`, or `.AppleDouble/name` + `name`) has its Finder info and resource fork merged into `name` using the configured backend.
- With `--auto-fix-tc`, missing Type/Creator codes are filled on new and unpacked files.
- Each file version (path + size + mtime) is handled once, and files the daemon writes itself are marked as done, so it never loops.
- The last 200 events are kept in memory for the dashboard.

### Web UI

Select the small **i** icon next to a tab, section, field, option, or action to read a short description. Tap or click outside the description, or press Escape, to close it.

Open `http://<host>:8480/`.

The web UI has four places, named for the jobs people do. On a phone they are in a bar at the bottom; on a wider screen they are in the top bar.

- **Files** (the first screen): browse folders under `--root`. Each item shows an icon, its name, a plain kind such as "StuffIt archive" or "SimpleText document", and its size. A small label appears only when something needs attention, for example **Missing Mac codes**. Choose a file to see a short summary and its most likely actions first, such as **Unpack**, **Fix so a Mac recognizes it**, **Open disk image**, and **Download a copy**. Actions that change files show a preview first. **Advanced details** holds the data fork and resource fork sizes, Type, Creator, Finder flags, label, backend, sidecar, the resource fork contents (icons, sounds, and text), and every other action: set Type/Creator/flags, preview (`dry_run`) and apply `fix-tc`, preview and run `unpack`, download a file as MacBinary `.bin`, pack a `.bin` next to the file, fix icons, and **Inspect HFS Image**. Hidden metadata files (`._*` and `.AppleDouble`) are hidden until you tick **Show hidden metadata files**.
- **Fix problems**: checks the share and groups problems in plain words, such as files a Mac may not recognize, damaged metadata files, and metadata files with no matching file. **Show file** opens a file in Files. **Preview fixes** shows which missing Type and Creator codes would be filled in for a folder, and **Apply fixes** saves them after a confirmation. **Detailed check (Audit share)** is the full audit of any folder under the root.
- **Add files**: **Upload File** adds a file from your device, and **Fetch URL** downloads one from a URL, both into the folder shown under **Save new files in** (**Choose folder** picks another). If a file with the same name already exists, the upload or download is refused and the existing file is kept. For an upload, the page then offers **Replace existing file**, which asks you to confirm before replacing it. **Search archive.org** opens Internet Archive search, which is off by default; see [Archive integration](docs/archive-integration.md#searching-in-the-web-ui).
- **More**: **Disk images** (the former HFS Images tab), **Look up Type/Creator codes** (Lookup), **File recognition rules** (Rules), **Move old metadata files** (Migrate), and **Activity and server status** (the former Dashboard).
  - **Disk images**: enter an HFS disk image path under `--root`, or press **Find images in share** to list `.dsk`, `.img`, `.dc42`, `.toast`, and `.hfs` files. **Inspect** shows the volume name, container format, dates, block size, and file/folder counts, plus a table of every folder and file (path, Type, Creator, Finder flags, data fork size, resource fork size). Choose an output subfolder and backend (`xattr`, `appledouble`, or `dotunderscore`), run **Preview Extract (Dry Run)** to see what would be written, then **Extract Image**. **Fix Icons in Image** makes a repaired copy. **Make a disk image from a folder** and **Prepare an image for BlueSCSI or ZuluSCSI** are below.
  - **Look up Type/Creator codes**: search the built-in 18,984-entry Type/Creator catalog by text, Type, Creator, extension, or group, with a case-insensitive option. Each result can be copied as `TYPE/CREA`, or **Use for open file** fills the Set Type/Creator form for the file currently open in Files.
  - **File recognition rules**: view and edit custom Type/Creator rules. Editing needs a custom rules file set with `--rules`.
  - **Move old metadata files**: preview a migration of legacy `.AppleDouble/` or `._*` metadata (dry run) before applying it.
  - **Activity and server status**: recent activity, a quick audit summary, and server settings such as version, backend, watched folder, share root, and uptime.

When the server requires a token, the web UI shows a sign-in screen that asks for the access code. When the server is read-only, a **View only** banner explains that nothing can be changed, and actions that change files are disabled with a short reason.

### HTTP API

Paths are relative to `--root`. Anything that escapes the root, including through symlinks, is rejected with HTTP 403.

| Endpoint | Method | Purpose |
|---|---|---|
| `/healthz` | GET | `{"status":"ok","version":...,"backend":...,"watch_dir":...}` with HTTP 200 |
| `/api/status` | GET | Daemon status and settings |
| `/api/activity` | GET | Recent events, newest first |
| `/api/browse?path=` | GET | List a folder with fork sizes, Type/Creator, backend |
| `/api/inspect?path=` | GET | Inspect one file |
| `/api/set-tc` | POST | `{"path":...,"type":"TEXT","creator":"ttxt","flags":"0x2000"}` |
| `/api/fix-tc` | POST | `{"path":...,"dry_run":true,"force":false,"recursive":true}` |
| `/api/set-flags` | POST | `{"path":...,"label":6,"has_bundle":true,"has_custom_icon":false,"invisible":false,"stationery":false,"inited":false}` |
| `/api/fix-icons` | POST | `{"path":...,"recursive":true,"dry_run":true,"strip_desktop_db":false}` |
| `/api/unpack` | POST | `{"path":...,"dry_run":false,"force":false,"out":...}` |
| `/api/pack` | GET/POST | GET or `{"download":true}` downloads MacBinary `.bin`; POST writes it next to the file |
| `/api/audit?path=&recursive=true` | GET/POST | Audit report |
| `/api/migrate` | POST | `{"path":...,"dry_run":true,"cleanup":false,"from":"auto","to":"xattr"}` |
| `/api/lookup?q=&type=&creator=&ext=&group=&ignore_case=&limit=` | GET | Search the Type/Creator catalog; returns `{"total_matches":...,"returned":...,"entries":[...]}`. `query` is an alias for `q`. `limit` defaults to 50 and is capped at 500 (`0` means 500). A bad `limit` returns 400, and any method other than GET returns 405. |
| `/api/hfs/ls?path=` | GET | List an HFS, HFS+, or HFSX disk image under `--root`; returns `{"ok":true,"path":...,"volume":{...},"entries":[...]}` with the volume name, container format, dates, block size, file/folder counts, and every entry (`path`, `is_dir`, `type`, `creator`, `finder_flags`, `data_size`, `rsrc_size`). Supports Classic HFS, HFS+, and HFSX images (raw, Disk Copy 4.2, APM/`.toast`, and wrapped HFS+). Compressed UDIF `.dmg` and Disk Copy 6 NDIF images are also supported. A missing file returns 404, a path outside `--root` (including through symlinks) returns 403, a non-HFS file or an unsupported NDIF/UDIF image returns 400, and any method other than GET returns 405. |
| `/api/hfs/extract` | POST | `{"path":"...","out":"...","backend":"xattr\|appledouble\|dotunderscore","dry_run":true}`. `out` defaults to `<image>-extracted` beside the image; `backend` defaults to the server backend. Both `path` and `out` must stay inside `--root` (403 otherwise). Returns `{"ok":true,"path":...,"out":...,"backend":...,"dry_run":...,"files":N,"dirs":N,"entries":[...]}`. |
| `/api/hfs/create` | POST | `{"src":"...","out":"...","name":"...","size":"auto\|400K\|800K\|1440K\|20M","format":"raw\|dc42","backend":"auto\|xattr\|appledouble\|dotunderscore\|plain"}`. Packs a folder under `--root` into a Classic HFS disk image. Both `src` and `out` must stay inside `--root` (403 otherwise). |
| `/api/hfs/fix-icons` | POST | `{"path":"...","out":"...","format":"raw\|dc42","size":"auto"}`. Repairs icon flags and strips stale Desktop DB/DF in a disk image under `--root`, repacking to `out` (default `<image>-fixed.dsk`). |
| `/api/upload?dir=&unpack=&force=&backend=&filename=` | POST | Upload one file. Send `multipart/form-data` with a single `file` part, or send the raw file (`application/octet-stream`) with an `X-Filename` header or `filename` query parameter. Multipart uploads can also give `dir`, `unpack`, `force`, `backend`, and `filename` as form fields. `dir` must be an existing folder under `--root`; it defaults to the root itself. Use `dir=incoming` to save into an `incoming/` folder. An existing file of the same name is kept and the upload returns 409, unless `overwrite=true` or `force=true` is sent. `unpack=true` unpacks it in place using `backend` (default: the server backend); `force=true` lets unpacking overwrite existing output. Returns `{"ok":true,"uploaded":...,"name":...,"size":...}`, plus `unpack` when unpacking is requested. Files over `max_upload_mb` (default 512 MiB) return 413. If unpacking fails, the uploaded file stays and the response is 422 with `ok:false` and `error`. |
| `/api/rules` | GET/PUT | GET returns the custom Type/Creator rules: `{"ok":true,"rules_file":...,"writable":...,"read_only":...,"builtin_count":...,"rules":[...]}`. PUT replaces all custom rules with `{"rules":[...]}` or a bare JSON array, in the same format as the [custom rules file](#typecreator-detection). Each rule needs `magic`, `magic_hex`, or `extensions`. The server saves the file atomically and reloads the rules right away. PUT returns `{"ok":true,"rules_file":...,"builtin_count":...,"count":...,"rules":[...]}`. It returns 400 if the rules are invalid or no rules file is set (`--rules`). It reads at most 2 MiB of the request. |
| `/api/rsrc?path=&backend=` | GET | Inspect a file's resource fork. `backend` is `auto` (default), `xattr`, `appledouble`, or `dotunderscore`. Returns `{"ok":true,"path":...,"backend":...,"has_resource_fork":...,"size":...,"count":...,"types":[...],"resources":[...],"icons":[...],"sounds":[...],"texts":[...],...}`. A parsed resource fork also includes `attributes`, `versions`, `strings`, `string_lists`, `bundles`, and `file_refs` (see [Resource forks](#resource-forks-rsrc)). A missing file returns 404, and an invalid resource fork returns 422. |
| `/api/fetch` | POST | `{"url":"https://example.com/file.sit","dir":"incoming","filename":"file.sit","unpack":false,"auto_fix":false,"force":false,"backend":"xattr"}`. `url` is required and must use HTTP or HTTPS. `dir` defaults to the root and must exist. `filename` is optional; otherwise the name comes from the server's `Content-Disposition` header or the URL. `unpack`, `force`, and `auto_fix` default to false; `fix` is an alias for `auto_fix`, which repairs missing Type/Creator codes and Finder icon flags. `backend` defaults to the server backend. Returns `{"ok":true,"url":...,"final_url":...,"fetched":...,"name":...,"size":...,"content_type":...}`, plus `unpack` if unpacked and `fix` (`scanned`, `fixed`, `paths`) and `fixed` if fixing was requested. An existing destination returns 409 unless `force` is true. Private and local addresses, including through redirects, return 403 unless the server sets `--allow-private-fetch` or `allow_private_fetch`. The `max_upload_mb` limit also applies here (413). Other download failures usually return 502, and an unpack failure returns 422 but keeps the downloaded file. |
| `/api/hfs/bluescsi` | POST | `{"src":"...","kind":"hd\|cd","id":1,"out_dir":"...","label":"...","name":"...","size":"auto","strip_desktop":false,"backend":"auto"}`. Makes a BlueSCSI / ZuluSCSI image from a folder or disk image. `src` is required; `path` is used if `src` is empty. `kind` defaults to `hd`, which writes `HD<id>0_512_<Label>.hda`. `cd` needs an existing disc image and writes `CD<id>0_2048_<Label>.iso`. `id` is 0 to 6, defaulting to 1 for HD and 3 for CD. `out_dir` defaults to the source's parent folder, is created if missing, and cannot be inside a source folder. `label` sets the label in the filename. Hard disks also use `name` (volume name), `size`, and `strip_desktop` (default false). `backend` reads metadata from a source folder and defaults to `auto`. Returns `{"ok":true,"src":...,"out":...,"output":...,"filename":...,"kind":...,"scsi_id":...,"sector_size":...,"label":...,"source_type":...,"source_container":...,"image_size":...}`. Hard disks also return `volume_name`, `allocation_block_size`, `allocation_blocks`, `free_blocks`, `files`, `folders`, `data_bytes`, `resource_bytes`, and `strip_desktop`. |

If the server runs with `--auth-token` or `RESFORK_AUTH_TOKEN`, send the token as a Bearer token or as the password in Basic auth. `/healthz` stays open. With `--read-only`, requests that change files return 403.

### RetroNAS

The RetroNAS installer module lives in Paul Doyle's own RetroNAS fork. It is still being fine-tuned and isn't in upstream RetroNAS yet.

The RetroNAS installer puts the binary at `/opt/retronas/bin/resfork`, config in `/etc/retronas/resfork/`, and runs the daemon as `retronas:retronas`. The web UI uses TCP port **8480** by default, which does not clash with other RetroNAS services. Point `--root` at `{{ retronas_path }}/macintosh` and `--watch` at a drop folder such as `{{ retronas_path }}/macintosh/incoming`. Use `--backend xattr` for Netatalk 4 (`ea = sys`) and Samba `vfs_fruit` (`fruit:metadata = netatalk`, `fruit:resource = xattr`).

## Storage backends

When ResFork writes metadata to a live file it picks a backend like this (override with `--backend`):

1. If the file already has Netatalk/Samba xattrs, update the xattrs.
2. Else if the file has a `._name` or `.AppleDouble/name` sidecar, update that sidecar.
3. Else use xattrs if the file system supports them, otherwise write a `._name` sidecar.

Updating an existing `user.org.netatalk.Metadata` blob only replaces the 32-byte Finder info. Comments, dates, and Netatalk's private fields stay as they were. A new blob is written in the 402-byte layout Netatalk and Samba use (AppleDouble magic `0x00051607`, version `0x00020000`, 8 entries, Finder info at offset 122).

## Examples for RetroNAS shares

Look at a share before changing anything:

```sh
resfork audit -r /srv/retronas/mac
resfork inspect -r --json /srv/retronas/mac > /tmp/mac-inspect.json
```

Move old Netatalk 2 `.AppleDouble/` folders or macOS `._*` files into xattrs that Netatalk 4 and Samba both read:

```sh
resfork migrate --from auto --to xattr --dry-run -r /srv/retronas/mac
resfork migrate --from auto --to xattr --cleanup -r /srv/retronas/mac
```

`--cleanup` removes a sidecar only after its metadata was written to the target. Orphan sidecars (no matching file) are left alone and show up in `audit`.

Unpack downloads into live files:

```sh
resfork unpack --out /srv/retronas/mac/games --backend xattr StuffItExpander.sit.bin "Read Me.hqx"
resfork unpack ./._OldFile          # turn a ._* sidecar into ./OldFile with its forks
```

Pack files for safe transfer over FAT, HTTP, or Windows:

```sh
resfork pack --out /tmp/export -r /srv/retronas/mac/games
```

Fix Type/Creator codes:

```sh
resfork fix-tc --dry-run -r /srv/retronas/mac
resfork fix-tc -r /srv/retronas/mac            # only fills missing, blank, or ???? codes
resfork fix-tc --force game.sit                # also overwrite existing codes
resfork set-tc --type SIT! --creator 'SIT!' --flags 0x2000 archive.sit
```

A matching Samba share looks like this:

```ini
[mac]
   path = /srv/retronas/mac
   vfs objects = catia fruit streams_xattr
   fruit:metadata = netatalk
   fruit:resource = xattr
   ea support = yes
```

And the matching Netatalk 4 volume:

```ini
[mac]
   path = /srv/retronas/mac
   ea = sys
```

## Type/Creator detection

`fix-tc` uses 384 built-in default rules (21 magic rules and 363 extension rules, covering 376 extensions), stored in `internal/typecreator/data/rules.json` and embedded in the binary. The original Phase 1 built-in rules, including the structural matchers for StuffIt, MacBinary, BinHex, Disk Copy 4.2, UDIF, and HFS volumes, are still checked after them as a fallback.

`fix-tc` checks rules in this order:

1. Custom magic rules from `--rules`
2. Default magic rules (the embedded 384-rule set)
3. Built-in magic rules
4. Custom extension rules from `--rules`
5. Default extension rules (the embedded 384-rule set, case-insensitive)
6. Built-in extension rules (case-insensitive)

Rules from `--rules` are still checked first, so a custom rules file overrides the defaults.

Custom rules file:

```json
{
  "rules": [
    {"name": "My archive", "magic": "MYAR", "offset": 0, "type": "MYAR", "creator": "MINE"},
    {"name": "Hex magic", "magic_hex": "00 05 16 00", "type": "TEXT", "creator": "pdos"},
    {"extensions": [".xyz"], "type": "XYZ ", "creator": "XYZ "}
  ]
}
```

Built-in coverage includes:

| Format | Detected by | Type / Creator |
|---|---|---|
| StuffIt 5 (`StuffIt (c)1997-`) | magic | `SITD` / `SIT!` |
| StuffIt (`SIT!`, `STn`... plus `rLau` at offset 10) | magic, `.sit` | `SIT!` / `SIT!` |
| Self-extracting archive | `.sea` | `APPL` / `aust` |
| Compact Pro | `.cpt` | `PACT` / `CPCT` |
| BinHex 4.0 | magic, `.hqx` | `TEXT` / `BNHQ` |
| MacBinary | header + CRC, `.bin` | `BINA` / `mBIN` (magic), `BINA` / `hDmp` (`.bin`) |
| Disk Copy 4.2 | header magic at 0x52, `.image`, `.dc42` | `dImg` / `dCpy` |
| UDIF (`koly` trailer) | magic, `.smi`, `.dmg` | `rohd` / `ddsk` |
| Raw HFS / HFS+ (`BD`, `H+`, `HX` at offset 1024) | magic, `.dsk`, `.hfv`, `.img` | `dImg` / `ddsk` |
| Toast / ISO | `.toast`, `.iso` | `CDr3` / `CDr3`, `ROHD` / `CDr3` |
| Plain text | `.txt`, `.text`, `.doc` | `TEXT` / `ttxt` |
| RTF | magic, `.rtf` | `RTF ` / `MSWD` |
| PICT | `.pct`, `.pict` | `PICT` / `ttxt` |
| GIF, JPEG, PNG, TIFF | magic, extension | `GIFf`, `JPEG`, `PNGf`, `TIFF` / `ogle` |
| AIFF | magic, `.aif`, `.aiff` | `AIFF` / `TVOD` |
| QuickTime | atom magic, `.mov` | `MooV` / `TVOD` |
| PDF | magic, `.pdf` | `PDF ` / `CARO` |
| HyperCard stack | `STAK` magic, `.stack` | `STAK` / `WILD` |
| PostScript | `%!` magic, `.ps`, `.eps` | `TEXT` / `vgrd` |
| PostScript font | `.pfb`, `.pfa`, `.lwfn` | `LWFN` / `TYP1` |
| TrueType font, font suitcase | `.ttf`, `.suit`, `.dfont` | `tfil` / `DMOV`, `FFIL` / `DMOV` |
| ResEdit resource file | `.rsrc` | `rsrc` / `RSED` |

New default coverage includes StuffIt X and DiskDoubler (by magic), ZIP, gzip, Photoshop PSD, and MIDI, plus extensions such as `.cwk` (ClarisWorks, `CWWP` / `BOBO`), `.fp3` (FileMaker Pro), `.wps` (Microsoft Works, `AWWP` / `MSWK`), `.dir` (Macromedia Director, `MV93` / `MD93`), `.p65` (PageMaker 6.5, `AB65` / `AD65`), `.scpt` (compiled AppleScript, `osas` / `ToyS`), and `.sgi` (SGI image, `SGI ` / `GKON`).

## Type/Creator catalog lookup

The binary also embeds a searchable catalog of 18,984 Classic Mac OS Type/Creator entries (gzip-compressed as `internal/typecreator/data/catalog.json.gz`). It is decompressed the first time `lookup` runs.

```sh
resfork lookup Marathon                 # text search (same as --query Marathon)
resfork lookup --creator BOBO           # everything made by ClarisWorks
resfork lookup --type SIT!              # StuffIt archives
resfork lookup --ext cwk                # by extension (leading dot optional)
resfork lookup --group games --limit 10
resfork lookup --type pdf --ignore-case # Type/Creator are case-sensitive by default
resfork lookup --creator CARO --json    # JSON: total_matches, returned, entries
```

- `--type` and `--creator` match the exact 4-character code. Spaces are significant (for example `PDF `). Add `--ignore-case` to ignore case.
- `--ext` ignores case and accepts the extension with or without a leading dot.
- `--group` (alias `--category`) is a case-insensitive substring of the entry's group or category.
- `--query`, or a plain word after `lookup`, is a case-insensitive substring of the type, creator, app, publisher, description, or extensions.
- Filters combine: every filter you give must match.
- `--limit` defaults to 25. Use `--limit 0` to show every match.
- `--json` prints `total_matches`, `returned`, and `entries`.
- Exit code is 0 on success and 1 on error.

The same catalog search is available in the web UI under **More**, **Look up Type/Creator codes** and through `GET /api/lookup` (see [HTTP API](#http-api)).

### Sources

The default rules and the catalog were compiled from:

- The Type/Creator Database by Ilan Szekely, including the revived Type/Creator Database spreadsheet linked from Macintosh Garden, and TCDB 2003.8.
- PC Exchange Mappings v1.1 (Ilan Szekely, 1998).
- Netatalk `config/extmap.conf`.
- `file(1)` magic sources (`Magdir/macintosh`, `Magdir/apple`) and The Unarchiver format specs.
- ResFork's own Phase 1 built-in rules.

One extension maps to one typical Type/Creator pair, so the creator in a rule is the most common one, not the only possible one.

## HFS disk images (`hfs`)

`resfork hfs` reads Classic Mac OS Standard (HFS), HFS+, and HFSX disk images in pure Go. It understands:

- Raw HFS images (Master Directory Block at offset 1024, signature `BD`).
- Disk Copy 4.2 images (`.dc42`, and `.img` files with the 84-byte Disk Copy header).
- Apple Partition Map disks (driver descriptor `ER`, then the `Apple_HFS` partition).
- Compressed UDIF `.dmg` and Disk Copy 6 NDIF images (see below).

Classic HFS (`BD`), HFS+ (`H+`), and HFSX (`HX`) volumes are supported for reading and extraction—including raw, Disk Copy 4.2, APM / 2048-byte-block `.toast` CD images, HFS+-wrapped-in-HFS embedded volumes, compressed UDIF `.dmg` images (zero-fill, raw, ADC, zlib, and bzip2 in pure Go), and Disk Copy 6 NDIF images (raw, zero-fill, ADC, KenCode, Apple RLE, Apple LZH, and ShrinkWrap StuffIt via their `bcem` resource fork, including segmented images whose parts are in the same folder). UDIF images may also use LZFSE or LZMA. Bare NDIF files missing their `bcem` resource fork, and encrypted ShrinkWrap images, return a clear error. Classic HFS images can also be created from a host directory with `resfork hfs create`.

```sh
resfork hfs ls disk.img
resfork hfs ls --json disk.dc42

resfork hfs extract --out /data/retronas/macintosh/from-image --backend xattr disk.img
resfork hfs extract --dry-run --json disk.img
```

If `--out` is omitted, files go to `<image>-extracted` next to the image. Names are decoded from Mac OS Roman. A `/` inside an HFS name becomes `_`, and the names `.` and `..` become `_` and `__`, so extraction cannot write outside the output directory. If two names become the same after that, the later one gets a `~2` suffix. Fragmented forks are followed through the extents overflow file.

The same listing and extraction are available in the web UI under **More**, **Disk images** and through `GET /api/hfs/ls` and `POST /api/hfs/extract` (see [HTTP API](#http-api)). In the web API, the image and the output folder must both be inside `--root`.

## Formats

- **AppleDouble v2 / AppleSingle**: header and entry table parsing with bounds checks; Finder info (9), resource fork (2), data fork (1), real name (3), comment (4), and file dates (8).
- **MacBinary I / II / III**: 128-byte header, CRC-16/XMODEM check for II/III, secondary header skip, 128-byte padding. Packing writes MacBinary III.
- **BinHex 4.0**: banner, 6-bit alphabet, RLE (`0x90`), header, data fork, and resource fork CRCs. Encoding is supported too.

## Limits

- Files are processed in memory (data forks up to 2 GiB).
- Resource forks in xattrs are limited by the file system's xattr size (4 KiB on ext4). When a fork doesn't fit, StuffIt and Compact Pro unpacking saves it in a `._*` AppleDouble sidecar. Other writes can fail with an error, so use a sidecar backend for large forks.
- Only Linux stores the Netatalk xattrs. On other systems the sidecar backends still work.
- `hfs ls` and `hfs extract` are read-only and support Classic HFS, HFS+, and HFSX; `hfs create` writes new Classic HFS (Mac OS Standard) images in raw or Disk Copy 4.2 format.

## Test

```sh
go test -race -count=1 ./...
```

Xattr tests run on `/tmp` or the working directory when the file system supports user xattrs, and skip otherwise.

## Mobile companion apps

The native iOS (SwiftUI) and Android (Kotlin/Compose) companion app spec is in [docs/MOBILE_APPS.md](docs/MOBILE_APPS.md).

## Open-Core & Brand Notice

The **ResFork** server, CLI, Web UI, Docker image, and RetroNAS module (see [RetroNAS](#retronas)) are 100% free and MIT open source forever.

Commercial native iOS and Android companion apps are developed separately to help fund ongoing development.

Separate from the MIT code license, the **ResFork** name, **CraZyP** / **CraZyP Productions** / **CraZyP Industries LLC** branding, and official ResFork app icon artwork are reserved to **CraZyP Industries LLC**. Forks under MIT are welcome; please use a distinct name and icon if distributing a modified build or app-store binary.

## License

MIT. Copyright (c) 2026 Paul Doyle / CraZyP Industries LLC.
