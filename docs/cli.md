# CLI reference

```sh
resfork <command> [options] <path...>
resfork help
resfork <command> -h
```

Flags can go before or after paths. Single-dash and double-dash forms both work (`-r`, `--r`); this page uses `-r` for the short recursive flag and `--` for longer names. Put `--` before a path that starts with a dash.

Exit codes are `0` for success, `1` for an error, and `2` when no command is given or the command is unknown.

Every data command below accepts `--json`, as does `version`. The `serve` and `watch` daemon writes logs instead.

When a command uses the common recursive walker, `-r` visits regular files and skips symlinks, `._*` files, and `.AppleDouble` folders. Without `-r`, a folder you name is itself the target.

## Commands

| Command | Purpose |
|---|---|
| [`inspect`](#inspect) | Show forks and Finder metadata |
| [`set-tc`](#set-tc) | Set Type, Creator, and Finder flags |
| [`fix-tc`](#fix-tc) | Detect and repair Type/Creator codes |
| [`set-flags`](#set-flags) | Set Finder labels and flags |
| [`set-comment`](#set-comment) | Set or clear Finder Get Info comments |
| [`fix-icons`](#fix-icons) | Repair icon flags |
| [`unpack`](#unpack) | Unpack containers and archives |
| [`pack`](#pack) | Pack files for transfer |
| [`bundle`](#bundle) | Save a folder as a Mac ZIP or HFS disk image |
| [`repack`](#repack) | Convert an archive into an HFS disk image or Mac ZIP |
| [`migrate`](#migrate) | Move metadata between backends |
| [`audit`](#audit) | Report problems on a share |
| [`lookup`](#lookup) | Search the Type/Creator catalog |
| [`fetch`](#fetch) | Download a file from a URL |
| [`archive`](#archive) | Search Internet Archive, list an item's files, or download one file |
| [`rsrc`](#rsrc) | Read a resource fork |
| [`hfs`](#hfs) | Work with Classic Mac HFS disk images |
| [`prodos`](#prodos) | Show, set, or repair Apple II ProDOS metadata and dates |
| [`apple2`](#apple2) | Browse/extract ProDOS & DOS 3.3 disks, convert .po/.do/.2mg, lookup types, preview text, NAPS |
| [`serve` / `watch`](#serve-and-watch) | Run the daemon and web UI |
| [`version`](#version) | Print the version |

## inspect

```text
resfork inspect [options] <path...>
```

Shows the data fork size, resource fork size, Type, Creator, Finder flags, and backend. The backend is `xattr`, `appledouble`, `macbinary`, `binhex`, `applesingle`, or `plain`. If the file is a recognized container, ResFork shows the contents of that container.

| Flag | Default | Meaning |
|---|---|---|
| `--json` | off | Output JSON |
| `-r`, `--recursive` | off | Recurse into directories |

```sh
resfork inspect -r --json /srv/mac > /tmp/mac-inspect.json
```

JSON output also decodes the Finder label and the bundle, custom icon, invisible, stationery, and inited flags.

## set-tc

```text
resfork set-tc [--type XXXX] [--creator YYYY] [--flags 0xNNNN] [options] <path...>
```

Sets Finder metadata on live files or folders. Give at least one of `--type`, `--creator`, or `--flags`. Codes must be exactly four bytes. Quote codes that contain spaces, such as `'PDF '`. Anything you leave out keeps its current value. `--flags` replaces the whole 16-bit flag value and accepts hexadecimal (`0x2000`) or decimal.

| Flag | Default | Meaning |
|---|---|---|
| `--type` | — | 4-character Finder type |
| `--creator` | — | 4-character Finder creator |
| `--flags` | — | Finder flags, e.g. 0x2000 |
| `--backend` | `auto` | Where to store: auto, xattr, appledouble, dotunderscore |
| `--dry-run` | off | Show changes without writing |
| `--json` | off | Output JSON |
| `-r`, `--recursive` | off | Recurse into directories |

```sh
resfork set-tc --type TEXT --creator ttxt "Read Me"
```

## fix-tc

```text
resfork fix-tc [options] <path...>
```

Fills in missing Type/Creator codes. A code is missing when it is empty, spaces, zero bytes, or made of `?`. If only one half is missing, ResFork keeps the other half. `--force` replaces both. `--force` and `--only-missing` can't be used together. Folders are skipped. See [Type/Creator detection](type-creator.md).

| Flag | Default | Meaning |
|---|---|---|
| `--dry-run` | off | Show changes without writing |
| `--force` | off | Overwrite existing non-empty Type/Creator codes |
| `--only-missing` | off | Only fill missing/blank/???? codes (default) |
| `--rules` | — | Custom JSON rules file (checked before built-in rules) |
| `--backend` | `auto` | Where to store: auto, xattr, appledouble, dotunderscore |
| `--json` | off | Output JSON |
| `-r`, `--recursive` | off | Recurse into directories |

```sh
resfork fix-tc --dry-run -r /srv/mac
resfork fix-tc -r /srv/mac
```

## set-flags

```text
resfork set-flags [options] <path...>
```

Changes only the Finder labels and flags you name. It works on live files and folders.

| Flag | Default | Meaning |
|---|---|---|
| `--label` | — | Classic Mac Finder label (0..7 or none, gray, green, purple, blue, yellow, red, orange) |
| `--has-bundle` | — | Set HasBundle flag (`true\|false`) |
| `--has-custom-icon` | — | Set HasCustomIcon flag (`true\|false`) |
| `--invisible` | — | Set Invisible flag (`true\|false`) |
| `--stationery` | — | Set Stationery flag (`true\|false`) |
| `--inited` | — | Set Inited flag (`true\|false`) |
| `--backend` | `auto` | Where to store: auto, xattr, appledouble, dotunderscore |
| `--dry-run` | off | Show changes without writing |
| `-r`, `--recursive` | off | Recurse into directories |
| `--json` | off | Output JSON |

Labels are `0` none, `1` gray, `2` green, `3` purple, `4` blue, `5` yellow, `6` red, and `7` orange. You can also use the default Finder names `cool` (blue), `project1` (green), `project2` (gray), `personal` (purple), `in progress` (yellow), `hot` (red), and `essential` (orange).

```sh
resfork set-flags --label blue --invisible false "Read Me"
```

## set-comment

```text
resfork set-comment [options] <path...>
```

Sets or clears the Classic Mac Finder Get Info comment (up to 200 bytes) on live files and folders. Works with both Netatalk xattrs and AppleDouble sidecars without clobbering Finder info or dates.

| Flag | Default | Meaning |
|---|---|---|
| `--comment` | | Comment text (max 200 bytes) |
| `--clear` | off | Clear the existing comment |
| `--backend` | `auto` | `auto`, `xattr`, `appledouble`, or `dotunderscore` |
| `--dry-run` | off | Show changes without writing |
| `-r` | off | Recurse into directories |
| `--json` | off | Output JSON |

```sh
resfork set-comment --comment "Original System 7 floppy copy" "Read Me"
resfork set-comment --clear "Read Me"
```

## fix-icons

```text
resfork fix-icons [options] <path...>
```

Repairs Finder icon flags:

- A file with a `BNDL` resource gets `HasBundle`, and its `Inited` flag is cleared so the Finder reads its bundle again.
- A file with a custom icon resource (ID `-16455`) gets `HasCustomIcon`. If there is no such resource, the flag is cleared.
- A folder with an `Icon\r` file gets `HasCustomIcon`, and the `Icon\r` file is marked invisible. A folder without one loses `HasCustomIcon`.

Without `-r`, a named folder and the files directly inside it are checked. `--strip-desktop-db` deletes `Desktop DB` and `Desktop DF` files. Preview with `--dry-run` first.

| Flag | Default | Meaning |
|---|---|---|
| `--dry-run` | off | Show changes without writing |
| `-r`, `--recursive` | off | Recurse into directories |
| `--strip-desktop-db` | off | Delete stale Desktop DB and Desktop DF files |
| `--backend` | `auto` | Where to store: auto, xattr, appledouble, dotunderscore |
| `--json` | off | Output JSON |

## unpack

```text
resfork unpack [options] <path...>
```

Unpacks MacBinary, BinHex, AppleSingle, and AppleDouble files into live files. It also extracts StuffIt (`.sit`, `.sitx`, `.sea`), Compact Pro (`.cpt`), DiskDoubler (`.dd`), and PackIt (`.pit`) archives with `unar`, and Mac ZIP (`.zip`) archives in pure Go. See [Mac archives](archives.md). The input file stays where it is. ResFork won't overwrite existing output unless you add `--force`.

| Flag | Default | Meaning |
|---|---|---|
| `--out` | Next to input | Output directory (default: next to each input) |
| `--backend` | `auto` | Storage for forks: auto, xattr, appledouble, dotunderscore |
| `--sidecar-style` | `dotunderscore` | For archives with `--backend appledouble`, and as the fallback for `auto`: `dotunderscore` or `appledouble` |
| `--dry-run` | off | Show what would be written |
| `--force` | off | Overwrite existing output files |
| `--json` | off | Output JSON |
| `--unar` | — | Path to the unar tool used for .sit/.sitx/.sea/.cpt/.dd/.pit archives (default: unar in PATH) |

For archives, `--sidecar-style` selects the sidecar style when you use `--backend appledouble`. Its default is `dotunderscore`, so use `--backend dotunderscore` or `--backend appledouble --sidecar-style appledouble` to get the style you want.

```sh
resfork unpack --out /srv/mac/games --backend xattr "Game.sit.bin" "Read Me.hqx"
resfork unpack ./._OldFile
```

Unpacking a standalone AppleDouble sidecar creates a file with an empty data fork and the sidecar's resource fork and metadata. The sidecar stays.

## bundle

```text
resfork bundle [--format zip|hfs] [--image-format raw|dc42] [--out file|-] [--name vol] [--size auto|800K|...] [--force] [--json] <folder>
```

Saves a folder as one file that keeps resource forks and Finder info: a Mac ZIP with `__MACOSX` AppleDouble entries (default), or a Classic HFS disk image. See [Mac archives](archives.md#save-a-folder-as-one-file).

## repack

```text
resfork repack [--format hfs|zip] [--image-format raw|dc42] [--out file|-] [--name vol] [--size auto|...] [--unar path] [--force] [--json] <archive>
```

Unpacks an archive and saves its contents as a Classic HFS disk image (default) or Mac ZIP, so older Macs that cannot open newer archives can use them. See [Mac archives](archives.md#repack-an-archive-for-older-macs).

## pack

```text
resfork pack [options] <path...>
```

Packs live files for transfer over FAT, HTTP, or Windows. It adds `.bin` (MacBinary III, default), `.hqx` (BinHex 4.0), or `.as` (AppleSingle) to the file name. Use `-r` to pack the files in a folder.

| Flag | Default | Meaning |
|---|---|---|
| `--out` | Next to input | Output directory (default: next to each input) |
| `--format` | `macbinary` | Output format: macbinary, binhex, or applesingle |
| `--force` | off | Overwrite existing output files |
| `--dry-run` | off | Show what would be written |
| `--json` | off | Output JSON |
| `-r`, `--recursive` | off | Recurse into directories |

## migrate

```text
resfork migrate [options] <dir...>
```

Copies Finder info and resource forks from existing sidecars to another backend. It migrates sidecars only; it doesn't copy existing xattrs back into sidecars.

| Flag | Default | Meaning |
|---|---|---|
| `--from` | `auto` | Source: auto, appledouble (.AppleDouble/), or dotunderscore (._*) |
| `--to` | `xattr` | Destination: `xattr`, `appledouble`, or `dotunderscore` |
| `--cleanup` | off | Remove source sidecars after a successful migration |
| `--dry-run` | off | Show what would be migrated |
| `--json` | off | Output JSON |
| `-r`, `--recursive` | off | Recurse into directories |

`--to` accepts `xattr`, `appledouble`, and `dotunderscore`. Orphaned sidecars and sidecars with no Finder info or resource fork are skipped. `--cleanup` deletes a source sidecar only after its metadata was written, and removes empty `.AppleDouble` folders that it cleaned up.

Migration writes the sidecar's Finder info and resource fork over the target's metadata in the destination backend. Run `audit` first if a file may have duplicates, and preview with `--dry-run` before using `--cleanup`.

```sh
resfork migrate --from auto --to xattr --dry-run -r /srv/mac
resfork migrate --from auto --to xattr --cleanup -r /srv/mac
```

## audit

```text
resfork audit [options] <dir...>
```

Reports problems without changing anything. Finding issues doesn't make the command fail.

| Flag | Default | Meaning |
|---|---|---|
| `--json` | off | Output JSON |
| `-r`, `--recursive` | off | Recurse into directories |

| Issue | Meaning |
|---|---|
| `orphaned_sidecar` | A sidecar has no matching file |
| `missing_type_creator` | A file has no Finder info, or its Type or Creator is blank |
| `zero_byte_resource_fork` | A resource fork entry exists but is empty |
| `corrupt_appledouble` | A sidecar or metadata xattr can't be read as AppleDouble |
| `corrupt_container` | A MacBinary, BinHex, or AppleSingle container can't be decoded |
| `duplicate_metadata` | A file has both xattrs and a sidecar |
| `encoding` | A file name isn't valid UTF-8 or contains a line break |
| `unreadable` | A file or folder couldn't be read |

## prodos

```
resfork prodos show [options] <path...>
resfork prodos set --type <t> [--aux <a>] [--access <x>] [options] <path...>
resfork prodos repair [options] <dir...>
```

Shows, sets, or repairs Apple II ProDOS file type, aux type, and access information. `show` prints the saved ProDOS record and the Finder info. `set` writes matching `pdos` Finder info plus the full record. `repair` is a dry run unless you pass `--apply`. See [Apple II ProDOS metadata](prodos.md).

| Flag | Default | Meaning |
|---|---|---|
| `--type` | — | ProDOS file type for `set`, e.g. `$06` |
| `--aux` | saved value or 0 | ProDOS aux type for `set` |
| `--access` | saved value or `$00C3` | ProDOS access word for `set` |
| `--force` | off | `set` may replace existing Mac Finder info |
| `--apply` | off | `repair` writes changes |
| `--prefer` | `finder` | `repair` keeps `finder` or `record` when they differ |
| `--backup-dir` | `.resfork-prodos-backup` next to the file | Where `repair` saves old metadata |
| `--backend` | `auto` | Where to store: auto, xattr, appledouble, dotunderscore |
| `--dry-run` | off | `set` shows changes without writing |
| `--json` | off | Output JSON |
| `-r`, `--recursive` | off | Recurse into directories |

## lookup

```text
resfork lookup [options] [text...]
```

Searches the built-in Type/Creator catalog offline. See [Catalog lookup](catalog.md).

| Flag | Default | Meaning |
|---|---|---|
| `--type` | — | Exact 4-character Type code |
| `--creator` | — | Exact 4-character Creator code |
| `--ext` | — | Extension (with or without leading dot, case-insensitive) |
| `--group`, `--category` | — | Group or category substring (case-insensitive) |
| `--query` | — | Substring across type, creator, app, publisher, description, extensions |
| `--ignore-case` | off | Compare --type and --creator case-insensitively |
| `--limit` | `25` | Maximum entries to show (0 for all) |
| `--json` | off | Output JSON |

## fetch

```text
resfork fetch [options] <url>
```

Downloads one file from an HTTP or HTTPS URL. See [Archive integration](archive-integration.md) for details.

| Flag | Default | Meaning |
|---|---|---|
| `--dir` | `.` | Destination directory |
| `--filename` | — | Override output filename |
| `--unpack` | off | Automatically unpack the downloaded archive or container |
| `--fix`, `--auto-fix` | off | Automatically repair Type/Creator codes and Classic Mac Finder icon/bundle flags on downloaded/unpacked files |
| `--force` | off | Overwrite existing destination file and unpacked outputs |
| `--backend` | `xattr` | Storage backend for --unpack/--fix: xattr, appledouble, dotunderscore |
| `--max-size-mb` | `512` | Maximum download size in MiB |
| `--allow-private-fetch` | off | Allow fetching from loopback/private/link-local IP addresses |
| `--archive-credentials-file PATH` | — | JSON file with your Internet Archive access and secret keys |
| `--config PATH` | — | Read Internet Archive credential settings from this config file |
| `--anonymous` | off | Download without using Internet Archive account credentials |
| `--json` | off | Output JSON |

```sh
resfork fetch --dir /srv/mac/incoming --unpack --fix https://example.com/game.sit
resfork fetch --archive-credentials-file /etc/resfork/archive.json --dir /srv/mac/incoming https://archive.org/download/ITEM/file.sit
```

## archive

```text
resfork archive status [options]
resfork archive search [options] <text...>
resfork archive files [options] <identifier>
resfork archive download [options] <identifier> <file>
```

Searches Internet Archive, lists the files in one item, or downloads one file. See [Archive integration](archive-integration.md#internet-archive-search).

Internet Archive search is off by default. Turn it on with `archive_internet_archive_enabled: true` in a config file passed with `--config`, or with `--enable-internet-archive` for one command. When it's off, the command stops with an error and sends no request.

| Flag | Default | Meaning |
|---|---|---|
| `--json` | off | Output JSON |
| `--config PATH` | — | Config file with the archive settings and Internet Archive credentials |
| `--enable-internet-archive` | off | Turn on Internet Archive search for this command |
| `--archive-cache-dir DIR` | user cache directory | Where cached searches, listings, and pause state are kept |
| `--archive-credentials-file PATH` | — | JSON file with your Internet Archive access and secret keys |
| `--anonymous` | off | Don't use configured Internet Archive credentials |
| `--page N` | `1` | Search results page |
| `--rows N` | `25` | Search results per page, up to 100 |
| `--all-media` | off | Search every media type, not only software |
| `--show-derived` | off | Also list derived and metadata files |
| `--dir DIR` | `.` | Download destination directory |
| `--filename NAME` | file's own name | Download output file name |
| `--unpack` | off | Unpack the downloaded archive or container |
| `--fix`, `--auto-fix` | off | Repair Type/Creator codes and Finder icon flags after download |
| `--force` | off | Overwrite an existing destination file |
| `--backend` | `xattr` | Storage backend for `--unpack` and `--fix` |
| `--max-size-mb` | `512` | Maximum download size in MiB |
| `--allow-private-fetch` | off | Allow loopback, private, and link-local addresses |

```sh
resfork archive search --enable-internet-archive macpaint
resfork archive files --enable-internet-archive mac_Paint_2
resfork archive download --enable-internet-archive --dir ~/Downloads --unpack mac_Paint_2 Paint_2.dsk
```

## rsrc

```text
resfork rsrc ls [--backend auto|xattr|appledouble|dotunderscore] [--json] <file>
```

Lists the resources in one file's resource fork. `list` is an alias for `ls`. This command never changes the file.

| Flag | Default | Meaning |
|---|---|---|
| `--backend` | `auto` | Storage backend: auto, xattr, appledouble, or dotunderscore |
| `--json` | off | Output JSON |

With `auto`, ResFork detects the storage and can also read MacBinary, BinHex, AppleSingle, and AppleDouble files directly. `xattr` reads only the xattr. `appledouble` reads a `._name` sidecar first, then `.AppleDouble/name`. `dotunderscore` reads only `._name`.

The text output lists each resource's type, ID, size, and name. A file with no resource fork prints a message and exits successfully. JSON output includes versions (`vers`), strings (`STR `, `STR#`), bundles (`BNDL`), file references (`FREF`), icons as PNG, uncompressed `snd ` sounds as WAV (up to 8 MiB each), and `TEXT` previews (the first 8 KiB of each).

## hfs

`resfork hfs` has five subcommands. See [HFS disk images](hfs.md) and [BlueSCSI and ZuluSCSI](bluescsi.md).

### hfs ls

```text
resfork hfs ls [--json] <image>
```

Lists the volume and every folder and file in a disk image. `list` is an alias.

| Flag | Default | Meaning |
|---|---|---|
| `--json` | off | Output JSON |

### hfs extract

```text
resfork hfs extract [options] <image> [path...]
```

Extracts the whole volume, or only the named HFS files or folders, keeping both forks, Finder info, custom folder `Icon\r` files, and dates. The default output is `<image>-extracted` beside the image, without the image's extension.

### hfs add / replace / rm / mkdir

```text
resfork hfs add [--backend auto|...] [--overwrite] [-p] [--json] <image> <src-file> [dst-path]
resfork hfs replace [--backend auto|...] [--json] <image> <src-file> <dst-path>
resfork hfs rm [-r] [--json] <image> <hfs-path>
resfork hfs mkdir [-p] [--json] <image> <hfs-path>
```

Edits an existing Classic HFS raw, Disk Copy 4.2, or APM image safely via temp copy and atomic replace, preserving forks, Type/Creator, Finder info, and boot blocks.

| Flag | Default | Meaning |
|---|---|---|
| `--out` | `<image>-extracted` | Output directory (default: <image>-extracted next to the image) |
| `--backend` | `auto` | Storage for forks: auto, xattr, appledouble, dotunderscore |
| `--dry-run` | off | Show what would be extracted |
| `--overwrite` | off | Replace files that already exist in the output directory |
| `--json` | off | Output JSON |

By default, extraction writes nothing if any output file already exists.

### hfs create

```text
resfork hfs create [options] <src-dir> <out-image>
```

Creates a Classic HFS image from a folder. `pack` is an alias. By default, an existing output image is not replaced.

| Flag | Default | Meaning |
|---|---|---|
| `--name` | — | HFS volume name (max 27 Mac OS Roman bytes; default: source folder name) |
| `--size` | `auto` | Image size: auto, 400K, 800K, 1440K, 20M, etc. |
| `--format` | `raw` | Image format: raw (.dsk/.img) or dc42 (Disk Copy 4.2) |
| `--backend` | `auto` | Metadata source: auto, xattr, appledouble, dotunderscore, plain |
| `--overwrite` | off | Replace the output image if it already exists |
| `--json` | off | Output JSON |

### hfs bluescsi

```text
resfork hfs bluescsi [options] <src>
```

Prepares a BlueSCSI or ZuluSCSI SD-card image. `zuluscsi` is an alias.

| Flag | Default | Meaning |
|---|---|---|
| `--out-dir` | Source's folder | Output directory (default: same folder as source) |
| `--id` | 1 (hd), 3 (cd) | SCSI target ID, from 0 to 6 |
| `--kind` | `hd` | `hd` writes `.hda` (512-byte sectors); `cd` writes `.iso` (2048-byte sectors) |
| `--label` | From source | Label in the filename. Keeps ASCII letters, digits, `-`, and `_` |
| `--name` | — | HFS volume name for hd mode (max 27 Mac OS Roman bytes) |
| `--size` | `auto` | HFS image size for hd mode: auto, 20M, 40M, 100M, 250M, etc. |
| `--strip-desktop` | off | Omit stale Desktop DB/DF files at volume root (hd mode) |
| `--backend` | `auto` | Metadata source for folder input: auto, xattr, appledouble, dotunderscore, plain |
| `--overwrite` | off | Replace the BlueSCSI image if it already exists |
| `--json` | off | Output JSON |

By default, an existing BlueSCSI image is not replaced.

### hfs fix-icons

```text
resfork hfs fix-icons [options] <in-image> <out-image>
```

Extracts an image to a temporary folder, repairs icon flags, removes `Desktop DB` and `Desktop DF`, and writes a new Classic HFS image. By default, an existing output image is not replaced; add `--overwrite` to replace it.

| Flag | Default | Meaning |
|---|---|---|
| `--size` | `auto` | Output image size: auto, 400K, 800K, 1440K, 20M, etc. |
| `--format` | `raw` | Output image format: raw (.dsk/.img) or dc42 (Disk Copy 4.2) |
| `--json` | off | Output JSON |

## serve and watch

```text
resfork serve [options]
resfork watch [options]
```

Runs the watch daemon and web UI. See [Configuration](configuration.md) for every flag. Use `--archive-credentials-file PATH` to load Internet Archive keys, or `--archive-credentials-store PATH` to let API clients save them.

## version

```sh
resfork version
resfork version --json
```

`resfork --version` and `resfork -v` print the same thing. See [Install](install.md#build-from-source) if a build you made yourself shows an old version.


## prodos

```text
resfork prodos show [--json] [-r] <path...>
resfork prodos set --type <t> [--aux <a>] [--access <x>] [--created <date>] [--modified <date>] [options] <path...>
resfork prodos repair [--apply] [options] <directory...>
```

Shows, sets, or repairs Apple II ProDOS file type, aux type, access flags, and creation/modification dates, and warns about file names old ProDOS 8 clients cannot use.

## apple2

```text
resfork apple2 ls [--json] <image>
resfork apple2 extract [--to dir] [--file path] [--backend ...] [--naps] [--overwrite] [--dry-run] [--json] <image>
resfork apple2 convert --to po|do|dsk|2mg [-o output] [--overwrite] [--json] <image>
resfork apple2 lookup [--platform prodos|dos33] [--rules file] [--json] [query]
resfork apple2 preview [--max bytes] [--json] <file-or-image> [entry-path]
resfork apple2 naps [--import] [--rename] [--backend ...] [--dry-run] [--json] <path...>
```

Works with ProDOS and DOS 3.3 disk images (`.po`, `.do`, `.dsk`, `.2mg`/`.2img`), lossless sector-order and 2IMG conversion, the Apple II file type catalog, read-only Apple II text previews (high-bit ASCII, CR line endings), and NAPS tags (`NAME#062000`).
