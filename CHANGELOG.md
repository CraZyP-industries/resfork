# Changelog

All notable changes to ResFork are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

The RetroNAS installer module lives in Paul Doyle's own RetroNAS fork. It is still being fine-tuned and isn't in upstream RetroNAS yet.

## [Unreleased]

## [0.9.0] - 2026-12-31

### Added

- **Apple II and IIgs disk images**: browse and extract ProDOS and DOS 3.3 disk images (`.po`, `.do`, `.dsk`, `.2mg`/`.2img`) covering 140K floppies, 800K disks, and ProDOS hard disk images under 32 MB, auto-detecting sector order and file system from contents. Preserves ProDOS file type, aux type, access, creation/modification dates, and GS/OS extended (`$05`) resource forks into Netatalk/Samba metadata; IIgs HFS volumes delegate to the existing HFS reader.
- **ProDOS dates and filename warnings**: carry ProDOS creation and modification dates through xattrs, AppleDouble/`._` sidecars, AppleSingle exports, and `resfork migrate`, and warn about file names old ProDOS 8 clients cannot use.
- **ShrinkIt/NuFX and Binary II unpacking**: native Go unpacking in `resfork unpack` and `POST /api/unpack` for `.shk`, `.sdk` (extracted as disk images), `.bxy`, `.bny`, and `.bqy` (Uncompressed, SQueeze, Dynamic LZW/1, Dynamic LZW/2), preserving both forks, ProDOS metadata, and dates with CRC verification before saving.
- **Apple II file type catalog**: built-in ProDOS and DOS 3.3 file type and auxiliary type catalog with user overrides (`apple2-types.json`), exposed via `resfork apple2 lookup`, `GET /api/apple2/lookup`, `GET/PUT /api/apple2/types`, and the web UI.
- **ADTPro / CiderPress II interop & Apple II text previews**: lossless sector-order and 2IMG conversion between `.po`, `.do`/`.dsk`, and `.2mg` (`resfork apple2 convert`, `POST /api/apple2/convert`), optional NAPS file names (`NAME#062000`) on extract and import (`resfork apple2 naps`), and read-only Apple II text previews (high-bit ASCII, CR line endings) in CLI, HTTP API, and web UI.
- Apple II Diskware connector (`apple2-diskware`, off by default) using `mirrors.apple2.org.za`: checks robots.txt for each folder, browses and searches with a 24-hour cache, saves disk images as-is, and offers matching Apple II Documentation Project manuals after a download.
- Apple II Documentation Project manual suggestions now return a strict BookletVault version 1 record (`source: apple2_docs`) in `record`, with match score and download fields alongside it; license notes name any authorization or permission files in the same folder, and the web UI marks unclear rights.
- Generic archive connector framework: `sourceConnector` registry, per-connector runtime (independent cache, spacing, concurrency 1, and pause state), generic `/api/archive/{connector}/search`, `/item`, and `/download` routes (keeping `/api/archive/internet-archive/...` backward compatible), `--connector` / `--enable` in `resfork archive`, and a connector picker in the web UI.
- Clean stdlib-only passive FTP client helper (`internal/remote`) with private-IP blocking and size limits.
- Info-Mac Archive connector (`info-mac`, off by default) using the NLUUG HTTPS mirror, with local search via `help/all-files.txt` and category abstracts.
- Asimov Apple II Archive connector (`asimov`, off by default) using the `mirrors.apple2.org.za` HTTPS mirror, with local search via `site_index.txt` and ShrinkIt (`.shk`/`.sdk`/`.bxy`) files kept as-is.
- Clean-room MIT Hotline v1 client (`internal/hotline`) and `hotline` connector (off by default) supporting user-configured servers, optional tracker queries, folder browsing, and single-file or whole-folder downloads preserving data forks, resource forks, Type/Creator codes, and Finder flags.
- Macintosh Garden connector (`macintosh-garden`, off by default) using only its public FTP mirror, with a cached local filename search and single-file downloads.
- Apple II Documentation Project connector (`apple2-docs`, off by default) using the `mirrors.apple2.org.za` HTTPS mirror: checks robots.txt, browses folders, searches a cached recursive listing (`index.txt`, or a polite one-at-a-time folder crawl if it is missing), and saves files such as PDFs as-is. Matching manuals: `GET /api/archive/apple2-docs/suggest?path=` suggests up to 5 documentation files for an Apple II disk image, using its ProDOS volume name, file names, and file name, and the web UI file details page shows them with a download button. Also fixed mirror URLs for file names with spaces, which were escaped twice (`%2520`).

### Fixed

- Web UI archive source picker now switches between enabled connectors, and Browse folders opens the top level of a browsable connector.

## [0.8.1] - 2026-12-31

### Added

- PowerPC boot support for the clean-room SCSI disk driver (`drivers/scsi68k/`) and APM image builder: added a SCSI Manager 4.3 (`_SCSIAtomic`, offset 8) entry point alongside the classic 68k (`_SCSIDispatch`, offset 0) entry point, emitted in an `Apple_Driver43` partition by default for `--bootable` (with `--driver-type auto|68k|ppc` to override).
- New World PowerPC Open Firmware `tbxi` (`Mac OS ROM`) discovery during HFS+ and HFS blessing: auto-blesses `System Folder` containing `System` or a `'tbxi'` bootfile and writes `finderInfo[0]`, `finderInfo[1]` (`tbxi` CNID), and `finderInfo[3]`.

## [0.8.0] - 2026-12-31

### Added

- Open compressed UDIF (`.dmg`) images that use LZFSE (including LZVN blocks) or LZMA (xz), and UDIF images whose block map is stored in a resource fork instead of an XML plist.
- Open Disk Copy 6 NDIF images that use KenCode, Apple RLE, Apple LZH, or ShrinkWrap StuffIt data, including segmented NDIF images split across several files. Opening any part finds the other parts in the same folder and joins them.
- Open Apple DART floppy images, uncompressed or compressed.
- Open disk images wrapped in MacBinary (`.bin`), BinHex (`.hqx`), or AppleSingle directly. `/api/browse` and `/api/inspect` add an `is_disk_image` hint that clients can use instead of checking file extensions.
- Read MFS floppy images (the original 400K Mac file system), raw or in a Disk Copy 4.2 wrapper. `hfs ls`, `hfs extract`, and the disk image API list and extract their files with both forks and Finder info. MFS images are read-only.
- Read Mac-style ISO 9660 CD images that keep resource forks in ISO 9660 associated files and Type, Creator, and Finder flags in the Apple `AA` or `BA` System Use extensions. Joliet names are used when present, and raw 2352-byte sector dumps are accepted.
- Preview PICT files, `PICT` resources, and MacPaint files as PNG in `GET /api/rsrc` and in the web UI's resource view.
- Unpack Mac ZIP files (`.zip`) that keep resource forks and Finder info in `__MACOSX/._*` AppleDouble entries. This is built in and does not need `unar`. The web UI already offered **Unpack** for `.zip` files.
- Unpack DiskDoubler (`.dd`) and PackIt (`.pit`) archives with `unar`, which the Docker image already includes.
- `resfork bundle` and `GET /api/bundle` save a folder as one file that keeps forks: a Mac ZIP with `__MACOSX` AppleDouble entries, or a Classic HFS disk image. The web UI **Files** list has **Download folder as ZIP** and **as HFS image** links.
- `resfork repack` and `GET /api/repack` convert an archive (StuffIt, Compact Pro, DiskDoubler, PackIt, or ZIP) into a Classic HFS disk image or Mac ZIP that older Macs can open. The web UI offers the same downloads under **Advanced details** for an archive.
- Edit existing Classic HFS disk images: `resfork hfs add`, `replace`, `rm`, and `mkdir`, the `POST /api/hfs/add`, `replace`, `rm`, and `mkdir` routes, and actions in the web UI's disk image view. Data and resource forks, Type/Creator codes, Finder info, boot blocks, and the blessed System Folder are kept. Works on raw, Disk Copy 4.2, and Apple Partition Map images.
- Extract single files or folders from a disk image: `resfork hfs extract <image> [path...]`, `entry` or `entries` in `POST /api/hfs/extract`, or **Extract** on individual rows in the web UI.
- View and edit Classic Mac Finder (Get Info) comments with `resfork inspect`, `resfork set-comment`, `GET /api/inspect`, `POST /api/set-comment`, and the file inspector in the web UI.
- Create HFS+ (Mac OS Extended) disk images with `--fs hfs+` in `resfork hfs create` and `resfork hfs bluescsi`, and in the HTTP API. `hfs fix-icons` keeps HFS+ when the source is HFS+.
- Create Apple Partition Map images (`--format apm`) and bootable images (`--bootable`) with a driver partition and System Folder blessing (`--bless`). A custom driver binary can be supplied with `--driver`. The web UI's **Make a disk image from a folder** form has controls for these options.
- An experimental clean-room 68k SCSI disk driver (`drivers/scsi68k/`), written only from public Apple documentation. It booted System 7.5 in the QEMU Quadra 800 emulator. It has not been tested on real Macintosh hardware, and it does not support PowerPC.

### Fixed

- HFS+ disk images listed with an empty volume name and no entries. The B-tree header attributes were read from the wrong offset.
- HFS extraction renamed the folder custom-icon file `Icon\r` to `Icon_`, which broke custom folder icons. The name is now kept through extract and pack.

### Known limits

- Encrypted ShrinkWrap images, DiskDoubler Pro 4 archives, and password-protected PackIt archives are not supported and return a clear error.
- Editing works on Classic HFS images only, not HFS+ or compressed images.

## [0.7.0] - 2026-12-30

**Breaking changes:** the Docker image now starts read-only, does not watch the share, runs as user 568, and needs an access token. Uploads, HFS extraction, HFS image creation, `hfs fix-icons`, and BlueSCSI preparation no longer replace an existing file unless you ask them to. See **Changed** below and the upgrade notes in the install documentation.

### Changed

- The web UI is reorganized into four places named for jobs: **Files** (the first screen), **Fix problems**, **Add files**, and **More**. Files shows a plain list with each item's kind and size, and a file's most likely actions come first, with technical details and the other actions under **Advanced details**. The former Dashboard, Lookup, HFS Images, Rules, and Migrate pages are under **More**, Audit is under **Fix problems**, and uploads, URL downloads, and archive.org search are under **Add files**. A server that needs a token shows a sign-in screen, and a read-only server shows a **View only** banner. The HTTP API is unchanged. When an upload, HFS extract, HFS create, HFS fix-icons, or BlueSCSI prep is refused because the destination exists (HTTP 409), the web UI says so and offers **Replace existing file**, which asks for confirmation and then retries with `overwrite=true`.
- Existing files are no longer replaced silently. HFS extraction, HFS image creation, `hfs fix-icons`, BlueSCSI image preparation, and uploads now refuse to replace an existing file by default, leave it unchanged, and say which path already exists. The command line accepts `--overwrite` for the HFS commands, and the API accepts `overwrite: true` or `force: true` and returns 409 when it refuses. Unpacking, packing, and downloads already refused existing outputs unless `--force` or `force` was set; they now also refuse when an AppleDouble sidecar for the output already exists, and they place new files so that a file created at the same moment is not replaced.
- The Docker image now starts read-only, does not watch or automatically unpack the mounted share, runs as the unprivileged user 568, and refuses to start `serve` without an access token. Set `RESFORK_AUTH_TOKEN`, or set `RESFORK_ALLOW_UNAUTHENTICATED=1` to run without a token. See the upgrade notes in the install documentation. The `resfork` binary's own defaults are unchanged.

### Changed

- Existing files are no longer replaced silently. HFS extraction, HFS image creation, `hfs fix-icons`, BlueSCSI image preparation, and uploads now refuse to replace an existing file by default, leave it unchanged, and say which path already exists. The command line accepts `--overwrite` for the HFS commands, and the API accepts `overwrite: true` or `force: true` and returns 409 when it refuses. Unpacking, packing, and downloads already refused existing outputs unless `--force` or `force` was set; they now also refuse when an AppleDouble sidecar for the output already exists, and they place new files so that a file created at the same moment is not replaced.
- The Docker image now starts read-only, does not watch or automatically unpack the mounted share, runs as the unprivileged user 568, and refuses to start `serve` without an access token. Set `RESFORK_AUTH_TOKEN`, or set `RESFORK_ALLOW_UNAUTHENTICATED=1` to run without a token. See the upgrade notes in the install documentation. The `resfork` binary's own defaults are unchanged.

### Added

- **Search archive.org** on the web UI **Add files** page: search Internet Archive, browse result pages and item files, and download a file to a chosen folder on the share. Downloads ask before replacing an existing file.
- Internet Archive search, item file listing, and single-file download in the `resfork archive` command and the `/api/archive/` routes. This is off by default and must be turned on by an administrator. Searches run only when a user starts one. Results link back to each item page, and downloads check the checksums Internet Archive lists.

## [0.6.0] - 2026-12-30

### Added

- Apple II ProDOS metadata support: `resfork prodos show`, `resfork prodos set`, and `resfork prodos repair`. ResFork stores the ProDOS file type, aux type, and access word as AppleDouble entry 11 in sidecars and AppleSingle files, or in the separate `user.resfork.ProDOSInfo` attribute on extended-attribute shares, and writes matching `pdos` Finder info for Apple II clients.
- `audit` reports ProDOS mismatches: a record without `pdos` Finder info, `pdos` Finder info without a record, conflicting values, Mac Finder info beside a ProDOS record, and records with a bad length.
- Download files from Internet Archive with your own access and secret keys, and optional login cookies, in `resfork fetch` and `POST /api/fetch`. Credentials can come from environment variables, a secret file, or the config file. The API can save them to a private file when the administrator enables it.
- Info icons in the web UI explain tabs, sections, fields, options, and actions, including which actions change or overwrite files.
- Open-core and brand notice in the README ([#16](https://github.com/CraZyP-industries/resfork/pull/16)).

### Changed

- `migrate` carries ProDOS records between sidecars and extended attributes. With `--cleanup`, it keeps the source sidecar if the destination record does not match.
- `fix-tc`, the watch daemon, fetch auto-fix, and `/api/fix-tc` skip Apple II files.
- Builds without an explicit version now report `dev`.
- Updated the mobile companion app plan in [docs/MOBILE_APPS.md](docs/MOBILE_APPS.md) ([#16](https://github.com/CraZyP-industries/resfork/pull/16)).

### Fixed

- New Netatalk metadata attributes written by ResFork used private entry IDs that Netatalk 4.2.3 rejects. Netatalk deleted them when a client opened the file. New attributes now use Netatalk's own layout, and writing Finder info to an older attribute rebuilds it.

## [0.5.0] - 2026-12-28

### Added

- Previews of Classic Mac sounds and text in `resfork rsrc ls --json`, `GET /api/rsrc`, and the web UI. Uncompressed `snd ` resources play as WAV, and `TEXT` resources are shown as UTF-8 ([#13](https://github.com/CraZyP-industries/resfork/pull/13)).
- Downloads from a direct URL with `resfork fetch` and `POST /api/fetch`, with optional unpacking and automatic Type/Creator and Finder icon repair. Private and local network addresses are blocked by default ([#14](https://github.com/CraZyP-industries/resfork/pull/14)).
- BlueSCSI / ZuluSCSI image preparation with `resfork hfs bluescsi`, `POST /api/hfs/bluescsi`, and the web UI ([#14](https://github.com/CraZyP-industries/resfork/pull/14)).
- Finder icon repair for shares and disk images with `resfork fix-icons` and `resfork hfs fix-icons`, plus matching API endpoints and web UI actions ([#15](https://github.com/CraZyP-industries/resfork/pull/15)).
- Finder label and flag editing with `resfork set-flags`, `POST /api/set-flags`, and the web UI. Inspection now decodes labels and flags ([#15](https://github.com/CraZyP-industries/resfork/pull/15)).
- Continuous integration workflow for the Go project.

## [0.4.0] - 2026-12-28

### Added

- File uploads through `POST /api/upload` and the web UI, with optional unpacking. Set `dir` to `incoming` to save into that folder ([#11](https://github.com/CraZyP-industries/resfork/pull/11)).
- Bonjour/mDNS discovery through `_resfork._tcp.local.` ([#11](https://github.com/CraZyP-industries/resfork/pull/11)).
- Pure-Go reading and extraction of compressed UDIF `.dmg` and Disk Copy 6 NDIF images, plus Classic Mac regression tests ([#12](https://github.com/CraZyP-industries/resfork/pull/12)).
- Specification for the native iOS and Android companion apps in [docs/MOBILE_APPS.md](docs/MOBILE_APPS.md) ([#10](https://github.com/CraZyP-industries/resfork/pull/10)).

## [0.3.0] - 2026-12-28

### Added

- HFS disk image browser in the web UI, with `GET /api/hfs/ls` and `POST /api/hfs/extract` ([#5](https://github.com/CraZyP-industries/resfork/pull/5)).
- Docker image publishing workflow.
- StuffIt and Compact Pro unpacking through `unar`. Large resource forks fall back to `._*` AppleDouble sidecars when they don't fit in an extended attribute ([#7](https://github.com/CraZyP-industries/resfork/pull/7)).
- Pure-Go Classic HFS disk image creation with `resfork hfs create`, `POST /api/hfs/create`, and the web UI ([#9](https://github.com/CraZyP-industries/resfork/pull/9)).
- Reading and extraction of HFS+, HFSX, and `.toast` images ([#9](https://github.com/CraZyP-industries/resfork/pull/9)).
- Resource fork and icon viewer with `resfork rsrc ls`, `GET /api/rsrc`, and the web UI ([#8](https://github.com/CraZyP-industries/resfork/pull/8)).
- Custom rule editor in the web UI, with `GET /api/rules` and `PUT /api/rules` ([#8](https://github.com/CraZyP-industries/resfork/pull/8)).
- Optional read-only mode (`--read-only`) and authentication (`--auth-token` or `RESFORK_AUTH_TOKEN`) ([#8](https://github.com/CraZyP-industries/resfork/pull/8)).

### Changed

- The Docker image now uses `debian:bookworm-slim` and includes `unar` ([#7](https://github.com/CraZyP-industries/resfork/pull/7)).

### Fixed

- HFS volume `file_count` and `folder_count` now come from the volume catalog ([#6](https://github.com/CraZyP-industries/resfork/pull/6)).

## [0.2.0] - 2026-12-28

First tagged release.

### Added

- Unpacking and packing of MacBinary I/II/III, BinHex 4.0, AppleSingle, and AppleDouble v2.
- Storage in Netatalk 4 / Samba `vfs_fruit` extended attributes or AppleDouble sidecars, migration from Netatalk 2, and share auditing and repair.
- Watch daemon and embedded web UI with `resfork serve` (alias `watch`), and JSON output for CLI commands ([#1](https://github.com/CraZyP-industries/resfork/pull/1)).
- 384 default Type/Creator rules and a searchable catalog of 18,984 Classic Mac OS entries through `resfork lookup` ([#2](https://github.com/CraZyP-industries/resfork/pull/2)).
- Web UI Lookup tab and `GET /api/lookup` ([#3](https://github.com/CraZyP-industries/resfork/pull/3)).
- Pure-Go listing and extraction of Classic HFS disk images with `resfork hfs ls` and `resfork hfs extract` ([#4](https://github.com/CraZyP-industries/resfork/pull/4)).
- Static Linux builds for amd64 and arm64.

[Unreleased]: https://github.com/CraZyP-industries/resfork/compare/v0.6.0...HEAD
[0.6.0]: https://github.com/CraZyP-industries/resfork/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/CraZyP-industries/resfork/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/CraZyP-industries/resfork/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/CraZyP-industries/resfork/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/CraZyP-industries/resfork/releases/tag/v0.2.0
