# HTTP API

`resfork serve` registers the routes below. Other methods return HTTP 405.

## Conventions

- Paths are relative to `--root`. You can also use an absolute path inside the root. An empty path, `.`, or `/` means the root itself.
- ResFork refuses absolute paths and symlinks that lead outside the root with HTTP 403. A relative path is cleaned against the root, so a leading `../` can't reach above it. Upload, fetch, and BlueSCSI also reject any `..` segment.
- Send POST parameters as a JSON body with `Content-Type: application/json`. Most handlers also accept query parameters; a JSON body value wins if both are present. `/api/upload`, `/api/rules`, and the GET-only lookup and HFS listing routes have their own formats.
- JSON POST bodies read by the common parser are limited to 1 MiB.
- Where a handler takes an optional `backend`, it normally defaults to the server's `--backend`. HFS creation and BlueSCSI are exceptions: their `backend` says where to read metadata and defaults to `auto`.
- Errors are usually JSON: `{"ok":false,"error":"..."}`. Common statuses are 400 (bad request), 401 (not authenticated), 403 (outside the root or read-only), 404 (not found), 409 (output exists), 413 (too large), and 422 (can't decode or unpack).

## Authentication

If the server has `--auth-token` or `RESFORK_AUTH_TOKEN`, every `/api/` request needs the token, either as a Bearer token or as the password in HTTP Basic auth (any username). A missing or wrong token returns 401.

```sh
curl -H "Authorization: Bearer $RESFORK_AUTH_TOKEN" http://localhost:8480/api/status
```

The web UI (`/`), static files (`/static/`), and `/healthz` don't require the token.

## Read-only mode

With `--read-only`, GET, HEAD, and OPTIONS requests work. POST requests are allowed only for:

- `/api/audit` and `/api/lookup`.
- `/api/pack` with `download: true`.
- `/api/set-tc`, `/api/set-flags`, `/api/fix-tc`, `/api/fix-icons`, `/api/unpack`, `/api/migrate`, and `/api/hfs/extract` with `dry_run: true`.

All other POST, PUT, and DELETE requests to `/api/` return 403.

## All routes

| Method | Path | Purpose |
|---|---|---|
| GET | `/` | Embedded web UI |
| GET | `/static/` | Embedded web UI files |
| GET | [`/healthz`](#get-healthz) | Health check |
| GET | [`/api/status`](#get-apistatus) | Server status |
| GET | [`/api/activity`](#get-apiactivity) | Recent activity |
| GET | [`/api/browse`](#get-apibrowse) | List a folder |
| GET | [`/api/inspect`](#get-apiinspect) | Inspect a file |
| POST | [`/api/set-tc`](#post-apiset-tc) | Set Type/Creator |
| POST | [`/api/set-flags`](#post-apiset-flags) | Set Finder labels and flags |
| POST | [`/api/set-comment`](#post-apiset-comment) | Set or clear a Finder comment |
| POST | [`/api/fix-tc`](#post-apifix-tc) | Repair Type/Creator |
| POST | [`/api/fix-icons`](#post-apifix-icons) | Repair icon flags |
| POST | [`/api/unpack`](#post-apiunpack) | Unpack a file (including ShrinkIt `.shk`/`.sdk`/`.bxy` and Binary II `.bny`/`.bqy`) |
| GET | [`/api/apple2/ls`](#apple-ii-routes) | List a ProDOS, DOS 3.3, or 2IMG disk image |
| POST | [`/api/apple2/extract`](#apple-ii-routes) | Extract files from an Apple II disk image |
| POST | [`/api/apple2/convert`](#apple-ii-routes) | Losslessly convert between `.po`, `.do`/`.dsk`, and `.2mg` |
| GET | [`/api/apple2/lookup`](#apple-ii-routes) | Search the Apple II file type catalog |
| GET | [`/api/apple2/preview`](#apple-ii-routes) | Read-only Apple II text preview (high-bit ASCII, CR to LF) |
| GET/PUT | [`/api/apple2/types`](#apple-ii-routes) | Read or save user Apple II file type overrides |
| GET/POST | [`/api/prodos`](#apple-ii-routes) | Show or set ProDOS metadata, dates, and filename warnings |
| GET | [`/api/bundle`](#get-apibundle) | Download a folder as a Mac ZIP or HFS image |
| GET | [`/api/repack`](#get-apirepack) | Download an archive repacked as an HFS image or Mac ZIP |
| GET, POST | [`/api/pack`](#get-post-apipack) | Pack or download a file |
| GET, POST | [`/api/audit`](#get-post-apiaudit) | Audit a folder |
| POST | [`/api/migrate`](#post-apimigrate) | Migrate sidecars |
| GET | [`/api/lookup`](#get-apilookup) | Search the catalog |
| GET | [`/api/hfs/ls`](#get-apihfsls) | List a disk image |
| POST | [`/api/hfs/extract`](#post-apihfsextract) | Extract a disk image (or selected entries) |
| POST | [`/api/hfs/add`](#post-apihfsadd) | Add a file to a Classic HFS image |
| POST | [`/api/hfs/replace`](#post-apihfsreplace) | Replace a file in a Classic HFS image |
| POST | [`/api/hfs/rm`](#post-apihfsrm) | Remove a file or folder from a Classic HFS image |
| POST | [`/api/hfs/mkdir`](#post-apihfsmkdir) | Create a folder in a Classic HFS image |
| POST | [`/api/hfs/create`](#post-apihfscreate) | Create a disk image |
| POST | [`/api/hfs/fix-icons`](#post-apihfsfix-icons) | Repair icons in a disk image |
| POST | [`/api/hfs/bluescsi`](#post-apihfsbluescsi) | Prepare a BlueSCSI/ZuluSCSI image |
| GET | [`/api/rsrc`](#get-apirsrc) | Read a resource fork |
| GET, PUT | [`/api/rules`](#get-put-apirules) | Read or replace custom rules |
| POST | [`/api/upload`](#post-apiupload) | Upload a file |
| POST | [`/api/fetch`](#post-apifetch) | Download from a URL |
| GET | [`/api/archive-credentials`](#get-put-delete-apiarchive-credentials) | Show whether Internet Archive credentials are configured |
| PUT | [`/api/archive-credentials`](#get-put-delete-apiarchive-credentials) | Save Internet Archive credentials |
| DELETE | [`/api/archive-credentials`](#get-put-delete-apiarchive-credentials) | Delete saved Internet Archive credentials |
| GET | [`/api/archive/connectors`](#get-apiarchiveconnectors) | List archive connectors and whether each is on |
| GET | [`/api/archive/internet-archive/search`](#get-apiarchiveinternet-archivesearch) | Search Internet Archive |
| GET | [`/api/archive/internet-archive/item`](#get-apiarchiveinternet-archiveitem) | List one Internet Archive item's files |
| POST | [`/api/archive/internet-archive/download`](#post-apiarchiveinternet-archivedownload) | Download one file from an Internet Archive item |

## Server and browsing

### GET /healthz

Returns `{"status":"ok","version":...,"backend":...,"watch_dir":...}`.

### GET /api/status

Returns the version, backend, `root`, `watch_dir`, `watch_enabled`, `listen`, `auto_fix_tc`, `rules`, `poll_interval`, `started`, `uptime`, `scans`, `last_scan`, `read_only`, `auth_enabled`, `max_upload_mb`, `mdns`, `mdns_name`, and `allow_private_fetch`. It never returns the authentication token.

### GET /api/activity

Returns `{"events":[...]}`, newest first, with up to 200 events. Each event has `time`, `action`, `path`, `detail`, and `level`.

### GET /api/browse

Query: `path`. Returns `path`, `parent`, `at_root`, and `entries`. Folders come first, then files by name. Entries include fork sizes, Type/Creator, backend, container format, and modification time. `is_disk_image` is `true` when a file looks like a disk image ResFork can open, judged by extension, Finder type, content, or a MacBinary, BinHex, or AppleSingle wrapper around an image. It is a hint for clients and is left out when false.

### GET /api/inspect

Query: `path`. Returns `{"ok":true,"file":{...},"sidecar_style":...}`. If the file is missing a Type or Creator and ResFork finds a match, `suggested` contains `type`, `creator`, `rule`, and `by`.

## Changing metadata

### POST /api/set-tc

```json
{"path":"Read Me","type":"TEXT","creator":"ttxt","flags":"0x2000"}
```

Give at least one of `type`, `creator`, or `flags`. Type and Creator must each be four bytes. `flags` is a string holding a decimal or `0x` hexadecimal value. Optional: `backend`, `dry_run`.

### POST /api/set-comment

```json
{"path":"Read Me","comment":"Saved from Classic Mac"}
```

Sets or clears (`""`) the Finder Get Info comment (up to 200 bytes). Optional: `backend`, `dry_run`. `GET /api/inspect` returns `file.comment` when set.

### POST /api/set-flags

```json
{"path":"Read Me","label":6,"has_bundle":true,"has_custom_icon":false,"invisible":false,"stationery":false,"inited":false}
```

Give at least one flag field. `label` is a number from 0 to 7 or a [label name](cli.md#set-flags). The other fields are booleans. Optional: `backend`, `dry_run`.

### POST /api/fix-tc

```json
{"path":"games","dry_run":true,"force":false,"recursive":true}
```

`recursive` defaults to true for a folder. `force` and `dry_run` default to false. Optional: `backend`. Returns `ok`, `dry_run`, `changed`, `results`, and `errors`.

### POST /api/fix-icons

```json
{"path":"games","recursive":true,"dry_run":true,"strip_desktop_db":false}
```

All three boolean options default to false. Optional: `backend`. Returns `scanned`, `changed`, `deleted`, and `results`.

## Packing, auditing, and migration

### POST /api/unpack

```json
{"path":"incoming/Game.bin","out":"games","dry_run":false,"force":false}
```

`out` is optional. Optional: `backend`. Returns `{"ok":true,"result":{...}}`. Besides containers, this unpacks StuffIt, Compact Pro, DiskDoubler, PackIt, and Mac ZIP archives; see [Mac archives](archives.md).

### GET /api/bundle

`GET /api/bundle?path=<folder>&format=zip|hfs` downloads a folder as one file that keeps forks: a Mac ZIP with `__MACOSX` AppleDouble entries (default) or a Classic HFS disk image. Optional: `image_format=raw|dc42`, `name`, `size`. Works in read-only mode.

### GET /api/repack

`GET /api/repack?path=<archive>&format=hfs|zip` unpacks an archive and downloads its contents as a Classic HFS disk image (default) or Mac ZIP. Optional: `image_format`, `name`, `size`. Nothing is written to the share. See [Mac archives](archives.md#repack-an-archive-for-older-macs).

### GET, POST /api/pack

`path` names one file. `format` is `macbinary` (default), `binhex`, or `applesingle`.

- GET downloads the packed file.
- POST with `"download": true` also downloads it.
- POST otherwise writes the packed file next to the original. It returns 409 if that file exists, unless `force` is true. `dry_run` previews the write.

```sh
curl -o Game.bin "http://localhost:8480/api/pack?path=games/Game"
```

### GET, POST /api/audit

`path` defaults to the root. `recursive` defaults to true. Returns `root`, `files_scanned`, `dirs_scanned`, `issue_count`, `counts`, and `issues`.

### POST /api/migrate

```json
{"path":"","dry_run":true,"cleanup":false,"from":"auto","to":"xattr"}
```

`from` defaults to `auto`, `to` defaults to the server backend, and `recursive` defaults to true. `dry_run` and `cleanup` default to false. Returns `ok`, `dry_run`, and `results`.

## Catalog, rules, and resources

### GET /api/lookup

Query: `q` (or `query`), `type`, `creator`, `ext`, `group`, `ignore_case`, and `limit`. Returns `{"total_matches":...,"returned":...,"entries":[...]}`. `limit` defaults to 50 and is capped at 500; `0` also means 500. A bad limit returns 400.

### GET, PUT /api/rules

GET returns `ok`, `rules_file`, `writable`, `read_only`, `builtin_count`, and the custom `rules`.

PUT replaces all custom rules with `{"rules":[...]}` or a bare JSON array. See [custom rules](type-creator.md#custom-rules). The API adds a missing leading dot to extensions. It saves the file atomically and reloads the rules immediately. It returns 400 if the rules are invalid or the server has no rules file. It reads at most 2 MiB of the request.

### GET /api/rsrc

Query: `path` and optional `backend` (`auto` by default, `xattr`, `appledouble`, or `dotunderscore`). Returns `has_resource_fork`, `size`, `count`, `types`, `resources`, `icons`, `sounds`, and `texts`, plus decoded versions, strings, bundles, and file references. It also returns `pictures`: PNG previews of a PICT file (with or without the 512-byte PICT file header), of `PICT` resources in the resource fork, and of a MacPaint file (Type `PNTG`, or a `.mac` or `.pntg` name). Each picture has `kind`, `source` (`data`, `data+512`, or `resource`), `width`, `height`, and `data_url`. A PICT that uses an opcode the preview does not draw stops there and returns what was drawn with `partial: true` and a `note`. An invalid resource fork returns 422.

## Uploads and downloads

### POST /api/upload

Uploads one file. Use `multipart/form-data` with one `file` part, or send the raw bytes as `application/octet-stream` with an `X-Filename` header or `filename` query parameter.

| Parameter | Default | Meaning |
|---|---|---|
| `dir` | Share root | Existing destination folder under `--root`. Use `dir=incoming` to save into `incoming/`. |
| `filename` | Uploaded file's name | Name to save as. Multipart: send this field before the `file` part to use it. For raw uploads, `X-Filename` wins over `filename`. |
| `unpack` | `false` | Unpack the uploaded file next to itself. |
| `force` | `false` | Lets unpacking overwrite existing unpacked output. |
| `backend` | Server backend | Backend for unpacking. |

By default, an upload does not replace an existing file with the same name. The server returns 409 and leaves the existing file unchanged. Send `overwrite=true` to replace it. `force=true` also replaces it, and still lets unpacking overwrite existing unpacked output. If the destination is a folder, the server returns 400; it refuses to overwrite a symlink with 403.

Multipart form fields can also set `dir`, `unpack`, `force`, `overwrite`, and `backend`, and override the query values.

```sh
curl -F "file=@Game.bin" "http://localhost:8480/api/upload?dir=incoming&unpack=true"
curl --data-binary @Game.bin -H "Content-Type: application/octet-stream" \
  -H "X-Filename: Game.bin" http://localhost:8480/api/upload
```

Returns `{"ok":true,"uploaded":...,"name":...,"size":...}`, plus `unpack` when requested. Files over `max_upload_mb` return 413. If unpacking fails, the uploaded file stays and the response is 422.

### POST /api/fetch

```json
{"url":"https://example.com/file.sit","dir":"incoming","filename":"file.sit","unpack":false,"auto_fix":false,"force":false,"backend":"xattr"}
```

`url` is required. `dir` defaults to the root and must exist. The filename comes from `filename`, then the response's `Content-Disposition` header, then the URL. `fix` is an alias for `auto_fix`, which repairs missing Type/Creator codes and Finder icon flags. All boolean options default to false.

Returns `ok`, `url`, `final_url`, `fetched`, `name`, `size`, and `content_type`, plus `unpack`, `fix`, and `fixed` when requested. An existing destination returns 409 unless `force` is true. A blocked address returns 403 unless the server allows [private fetching](configuration.md). A file over the limit returns 413. Other download failures usually return 502. If unpacking fails, the downloaded file stays and the response is 422.

If the server has [Internet Archive credentials](configuration.md#internet-archive-credentials), it uses them for HTTPS downloads from archive.org. Set `"anonymous": true` to download once without them. If an item needs a login or access is denied, the request returns 502 with an explanation. This also happens when Internet Archive redirects to its login page.

### GET, PUT, DELETE /api/archive-credentials

`GET` returns whether Internet Archive credentials are configured. It never returns the keys or cookies.

```json
{"ok":true,"configured":true,"source":"saved","writable":true}
```

`PUT` saves credentials with a JSON body:

```json
{"access_key":"YOUR_ACCESS_KEY","secret_key":"YOUR_SECRET_KEY"}
```

Optional `logged_in_user` and `logged_in_sig` fields add Internet Archive login cookies. Supply both together. Passwords aren't accepted.

`DELETE` removes the saved credentials. It succeeds if no saved file exists.

Saving and deleting require the administrator to set `--archive-credentials-store` to a file outside the root and watch directories. ResFork writes that file atomically with `0600` permissions. If credentials come from a flag, environment variable, or config file, `PUT` and `DELETE` return 409.

These routes use the server's normal authentication. Read-only mode allows `GET` and blocks `PUT` and `DELETE`. Changes don't accept query parameters or cross-origin browser requests. Use HTTPS through a reverse proxy when sending keys to a remote server.

### GET /api/archive/connectors

Lists the archive connectors and whether each is turned on. It sends no request to any archive site.

```json
{"ok":true,"connectors":[{"id":"internet-archive","name":"Internet Archive","site_url":"https://archive.org/","enabled":false}]}
```

### GET /api/archive/internet-archive/search

Searches Internet Archive once, because a user asked. Parameters: `q` (required), `page` (default 1), `rows` (default 25, max 100), `all_media` (default false, which limits results to software), and `anonymous`.

Returns `results`, each with `identifier`, `title`, `creator`, `year`, `mediatype`, `downloads`, and `item_url`, plus `total`, `search_url`, and `cached`.

### GET /api/archive/internet-archive/item

Lists one item's files. Parameters: `id` (required), `show_derived` (default false), and `anonymous`.

Returns the item title, `item_url`, `access` (`open`, `restricted`, `dark`, `nodownload`, or `collection`), a plain `note` when access isn't open, and `files` with `name`, `size`, `format`, `md5`, `sha1`, `available`, `status`, and `download_url`. Derived and metadata files are hidden unless `show_derived` is true, and `hidden_files` counts them.

### POST /api/archive/internet-archive/download

Downloads one file from an item into the share.

```json
{"id":"mac_Paint_2","file":"Paint_2.dsk","dir":"incoming","unpack":true,"auto_fix":true}
```

`id` and `file` are required. `dir`, `filename`, `unpack`, `auto_fix` (or `fix`), `force`, `backend`, and `anonymous` work as they do for [`POST /api/fetch`](#post-apifetch).

The file must be listed in the item. If Internet Archive lists an MD5 or SHA-1 checksum, ResFork checks it before saving and discards a file that doesn't match. A web page returned instead of the file is also discarded. An existing destination returns 409 unless `force` is true. The result includes `item_url`, the checksums, and `checksum_verified`.

### Generic connector routes

All registered connectors share the same route pattern:

- `GET /api/archive/{connector}/search`
- `GET /api/archive/{connector}/item`
- `POST /api/archive/{connector}/download`

`GET /api/archive/connectors` lists every registered connector with `id`, `name`, `site_url`, `enabled`, and `caps` (`search`, `browse`, `supports_all_media`, `supports_derived`, `supports_auth`, `supports_folder_download`). Existing `/api/archive/internet-archive/...` routes continue to work unchanged. On Hotline, downloading a folder entry saves the entire folder tree and returns `is_folder: true`, `folder_files`, and `folder_dirs`.

### Macintosh Garden FTP mirror routes

These routes use connector ID `macintosh-garden` and return 403 while `archive_macintosh_garden_enabled` is off.

- `GET /api/archive/macintosh-garden/search?q=macpaint&page=1&rows=25` searches the cached index of the FTP mirror locally. Each result's `identifier` is the file path, such as `apps/MacPaint151-image.hqx`, and `cached` says whether the cached index was used.
- `GET /api/archive/macintosh-garden/item?id=manuals` lists a folder. An empty `id` lists the FTP root. With the path of an indexed file, it returns that file.
- `POST /api/archive/macintosh-garden/download` downloads one file into the share.

```json
{"id":"manuals/example.txt","file":"manuals/example.txt","dir":"incoming"}
```

The connector uses only `ftp.macintosh.garden`, and results link to `ftp://ftp.macintosh.garden/...`. Paths containing `..` are rejected. An existing destination file returns 409 unless `force` is true. Macintosh Garden supports single-file downloads only; folder downloads are not supported.

### Archive connector errors

- Turned off: 403, with a message saying an administrator can turn it on.
- Bad input: 400.
- Unknown item or file: 404.
- Dark, not downloadable, or restricted without credentials: 403.
- Internet Archive asked clients to slow down (HTTP 429 or 503): 503, with the time ResFork will try again.
- Read-only mode allows the GET routes and blocks the download.
- The download rejects cross-origin browser requests, like the credential routes.

## Disk images

### GET /api/hfs/ls

Query: `path`. Returns `{"ok":true,"path":...,"volume":{...},"entries":[...]}`. Entries have `path`, `name`, `is_dir`, and fork sizes as both `data_size`/`rsrc_size` and `data_fork_size`/`resource_fork_size`. Files also include `type`, `creator`, and `finder_flags` when present.

### POST /api/hfs/extract

```json
{"path":"disk.img","out":"from-disk","backend":"xattr","dry_run":true,"entry":"Apps/Docs/Letter"}
```

Pass optional `entry` (string) or `entries` (array of strings) to extract only specific files or folders instead of the whole image.

### POST /api/hfs/add

```json
{"path":"disk.img","src":"Apps/MyApp","dst":"Apps/MyApp","overwrite":false,"parents":true}
```

Adds a file from the share into a Classic HFS raw, DC42, or APM image, keeping its forks and Finder info. Returns 409 if the destination already exists unless `overwrite: true`.

### POST /api/hfs/replace

```json
{"path":"disk.img","src":"Apps/MyApp-v2","dst":"Apps/MyApp"}
```

Replaces an existing file inside a Classic HFS image.

### POST /api/hfs/rm

```json
{"path":"disk.img","entry":"Apps/OldFolder","recursive":true}
```

Removes a file or folder from a Classic HFS image. Non-empty folders require `recursive: true`.

### POST /api/hfs/mkdir

```json
{"path":"disk.img","entry":"Apps/Utilities","parents":true}
```

Creates a folder inside a Classic HFS image.

`out` defaults to `<image>-extracted` beside the image and must be a subfolder of the root. `backend` defaults to the server backend. Returns `files`, `dirs`, and `entries`. Extracting writes over files with the same names in the output folder.

### POST /api/hfs/create

```json
{"src":"games","out":"games.dsk","name":"Games","size":"20M","format":"raw","backend":"auto"}
```

`src` (or `path`) is a source folder. `format` is `raw` (default) or `dc42`. If `out` is omitted, the image is saved beside the source folder with `.dsk` or `.dc42` added to its name; `out` is required when the source is the share root. The output can't be inside the source folder. By default, an existing output image is not replaced: the server returns 409. Send `overwrite: true` (or `force: true`) to replace it. `name`, `size`, and `backend` work as in [`hfs create`](cli.md#hfs-create).

### POST /api/hfs/fix-icons

```json
{"path":"disk.img","out":"disk-fixed.dsk","format":"raw","size":"auto"}
```

Repairs icon flags, removes `Desktop DB` and `Desktop DF`, and writes a new Classic HFS image. The default output is `<image>-fixed.dsk`, or `<image>-fixed.dc42` for `dc42`. `path` is required.

### POST /api/hfs/bluescsi

```json
{"src":"games","kind":"hd","id":1,"out_dir":"sdcard","label":"Games","name":"Games","size":"auto","strip_desktop":false,"backend":"auto"}
```

`src` (or `path`) is required. `kind` is `hd` (default) or `cd`. See [BlueSCSI and ZuluSCSI](bluescsi.md) for the defaults and naming. `out_dir` defaults to the source's parent folder and is created if missing.

### Apple II Documentation Project routes

These routes use connector ID `apple2-docs` and return 403 while `archive_apple2_docs_enabled` is off.

- `GET /api/archive/apple2-docs/search?q=prodos&page=1&rows=25` searches the cached recursive listing. Each result's `identifier` is the folder that holds the file, and `item_url` links to the file on the mirror.
- `GET /api/archive/apple2-docs/item?id=Books` lists a folder. Leave `id` empty for the top level.
- `POST /api/archive/apple2-docs/download` with `{"id":"Books","file":"Books/Beneath Apple ProDOS.pdf","dir":"manuals"}` saves one file into the share, as-is.

#### GET /api/archive/apple2-docs/suggest

Suggests manuals for an Apple II disk image on the share.

```
GET /api/archive/apple2-docs/suggest?path=disks/Prince%20of%20Persia.po
```

```json
{"ok":true,"connector":"apple2-docs","path":"disks/Prince of Persia.po","apple2":true,"format":"prodos","volume_name":"PRINCE.OF.PERSIA","matched_from":["PRINCE.OF.PERSIA","Prince of Persia"],"suggestions":[{"record":{"id":"mh-aec5d0a5-2edc-828e-93ff-05c934a896d0","source":"apple2_docs","source_url":"https://mirrors.apple2.org.za/Apple%20II%20Documentation%20Project/Software/Broderbund/Prince%20of%20Persia/Manuals/Prince%20of%20Persia%20-%20Manual.pdf","license_note":"Apple II Documentation Project; credit the project and the original rights holder. Rights unclear unless this file has a license or permission note.","rights_status":"unclear","platform":"apple2","region":"unknown","serial":null,"title":"Prince of Persia - Manual","doc_type":"manual","sha256":null,"page_count":null,"complete":null,"dpi":null},"score":1,"matched_on":"PRINCE.OF.PERSIA","path":"Software/Broderbund/Prince of Persia/Manuals/Prince of Persia - Manual.pdf","folder":"Software/Broderbund/Prince of Persia/Manuals"}]}
```

`apple2` is false and `suggestions` is empty when the file isn't an Apple II disk image; in that case the mirror isn't contacted. `path` is required and must stay inside the share. Download a suggestion with `POST /api/archive/apple2-docs/download`, passing its `folder` as `id` and its `path` as `file`.

Each suggestion is an object with five fields: `record`, `score`, `matched_on`, `path` and `folder`. `record` is a strict BookletVault version 1 index record and can be published to the shard for its platform as it is:

- `id` is derived from the source and the decoded relative file path, as described below, so it stays the same across requests and when the configured mirror changes.
- `source` is `apple2_docs`. `source_url` is the configured mirror base followed by the percent-encoded path from `index.txt`. Use it to open the manual on the mirror.
- `title` is the file name without its extension. `platform` is one primary platform: `apple2`, or another Apple platform when the path clearly names Apple I, Apple III, Lisa or Macintosh. `doc_type` is inferred from the file and folder names. Technical books, such as Beneath Apple DOS, are `technical_reference`; magazines and general non-technical books are `magazine`.
- `license_note` is `Apple II Documentation Project; credit the project and the original rights holder. Rights unclear unless this file has a license or permission note.` If an authorization, permission or license file is directly in the same folder, ResFork appends ` See <file name>` (a space, then `See` and the original file name). Several such files are listed in file-name order, separated by a period and the next `See`. If a rights file is named after a specific document in that folder, such as `Monitor Peeled - Authorization.txt` beside `Monitor Peeled.pdf`, only that document gets the reference. Generic rights files apply to every document in the folder. Parent and subfolders aren't used. These files are recognized by name from the file list and aren't downloaded.
- `rights_status` is always `unclear`, even when a rights file is present; only a human review can mark rights as clear. `region` is `unknown`. Unknown optional details (`serial`, `sha256`, `page_count`, `complete`, `dpi`) are `null`. ResFork doesn't download manuals to fill in metadata.

The other fields are `score` (the match score, from 0 to 1), `matched_on` (the name that matched), and `path` and `folder` (used to download the file).

#### Apple II manual ID derivation

The ID is a custom version 8 UUID derived with SHA-256 from the source and the relative path.

1. Take the file path relative to the Apple II Documentation Project root, using `/` separators and including the file name and extension. For a line of `index.txt`, ResFork removes that line's leading UTF-8 byte order mark (U+FEFF) if present, trims leading and trailing Unicode whitespace, and removes one leading `./`. Index lines are already decoded; ResFork doesn't percent-decode them. For the fallback directory crawl, ResFork decodes the percent-encoded link once and joins the folder names and file name with `/`. Invalid paths are skipped.
2. Don't apply any further normalization. Preserve uppercase and lowercase letters, Unicode composition, internal spaces, punctuation and the file extension. ResFork only validates the path after this preprocessing; it doesn't rewrite accepted paths.
3. Build the input bytes as the UTF-8 encoding of `apple2_docs`, followed by one NUL byte (0x00), followed by the UTF-8 encoding of the relative path: `UTF8("apple2_docs") || 0x00 || UTF8(relative_path)`. The separator is a single zero byte, not the text characters `\x00`. The mirror URL, platform and file contents aren't part of the input.
4. Compute SHA-256 and keep the first 16 bytes, numbered 0 to 15. Set byte 6 to `(byte6 & 0x0f) | 0x80` (version 8), and byte 8 to `(byte8 & 0x3f) | 0x80` (RFC 4122 variant).
5. Encode those 16 bytes as 32 lowercase hexadecimal characters and format them as `mh-` followed by groups of 8, 4, 4, 4 and 12 characters, separated by hyphens.

For example, `Books/Beneath Apple DOS.pdf` gives `mh-7ba79b18-cc10-8085-ae7e-2f484d14300e`. In Python:

```python
import hashlib

def manual_id(source, relative_path):
    b = bytearray(hashlib.sha256(source.encode("utf-8") + b"\x00" + relative_path.encode("utf-8")).digest()[:16])
    b[6] = (b[6] & 0x0F) | 0x80
    b[8] = (b[8] & 0x3F) | 0x80
    h = b.hex()
    return f"mh-{h[0:8]}-{h[8:12]}-{h[12:16]}-{h[16:20]}-{h[20:32]}"
```

### Apple II Diskware routes

These routes use connector ID `apple2-diskware` and return 403 while `archive_apple2_diskware_enabled` is off.

- `GET /api/archive/apple2-diskware/search?q=prodos&page=1&rows=25` searches the cached recursive listing. Each result's `identifier` is the folder that holds the file, `mediatype` is `software`, and `item_url` links to the file on the mirror. `cached` is true when the saved list was used. `partial` is true if the folder walk reached its limit.
- `GET /api/archive/apple2-diskware/item?id=Pascal` lists a folder. Leave `id` empty for the top level. Each file's `name` is relative to the collection root.
- `POST /api/archive/apple2-diskware/download` with `{"id":"ProDOS","file":"ProDOS/ProDos Users Disk - 680-0224-C.dsk"}` saves one file into the share, as-is. `dir` selects an existing destination folder; the default is the share root. An existing file returns 409 unless `force` is true. Requesting `unpack` still saves the original file and returns `unpack_note`.

If `archive_apple2_docs_enabled` is also on, downloading a disk image with extension `.dsk`, `.po`, `.do`, `.2mg`, `.nib`, `.woz`, or `.shk` returns `manuals_url`, for example:

```json
{"ok":true,"connector":"apple2-diskware","fetched":"ProDos Users Disk - 680-0224-C.dsk","manuals_url":"/api/archive/apple2-docs/suggest?path=ProDos+Users+Disk+-+680-0224-C.dsk"}
```

The example above shows only some of the response fields. The download itself doesn't request manuals; call `manuals_url` to look them up through [the Apple II Documentation Project](#get-apiarchiveapple2-docssuggest).

## Apple II routes

- `GET /api/apple2/ls?path=<image>` — lists entries in a ProDOS, DOS 3.3, or 2IMG disk image (and delegates HFS-in-2IMG volumes to the HFS reader).
- `POST /api/apple2/extract` — JSON body `{"path":"...","dest":"...","file":"...","naps":false,"overwrite":false,"dry_run":false,"backend":"auto"}`.
- `POST /api/apple2/convert` — JSON body `{"path":"...","format":"po|do|dsk|2mg","dest":"...","overwrite":false}`.
- `GET /api/apple2/lookup?q=<query>&platform=prodos|dos33` — searches built-in ProDOS/DOS 3.3 file types plus user overrides.
- `GET /api/apple2/preview?path=<file-or-image>&entry=<optional>&max=65536` — decodes high-bit ASCII and CR line endings for preview without modifying the stored file.
- `GET /api/apple2/types` and `PUT /api/apple2/types` — reads or updates user Apple II file type overrides (`apple2-types.json`).
- `GET /api/prodos?path=<file>` and `POST /api/prodos` — shows or sets ProDOS file type, aux type, access, creation/modification dates, and filename compatibility warnings.
