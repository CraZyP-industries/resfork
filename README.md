# ResFork

Classic Mac OS file, resource fork, and Type/Creator manager for Linux NAS, Netatalk 4, and Samba vfs_fruit shares (CraZyP Productions).

Classic Mac files have two forks (data and resource) plus Finder metadata such as the Type and Creator codes. Linux file systems can only hold one stream per file, so servers store the extra pieces elsewhere:

- **Netatalk 4** (`ea = sys`) and **Samba vfs_fruit** (`fruit:metadata = netatalk`, `fruit:resource = xattr`) keep Finder info in the `user.org.netatalk.Metadata` extended attribute and the resource fork in `user.org.netatalk.ResourceFork`.
- **Netatalk 2** keeps them in `.AppleDouble/<name>` files (with `.AppleDouble/.Parent` for folders).
- **macOS** writes `._<name>` AppleDouble sidecar files when it copies to file systems without native forks.

ResFork reads and writes all of these, unpacks and packs the old transfer formats, moves legacy sidecars into xattrs, audits a share, and repairs missing Type/Creator codes.

> Status: Phase 1 MVP. Written in Go with no external dependencies.

## Build

```sh
git clone https://github.com/CraZyP-industries/resfork.git
cd resfork
go build -o resfork ./cmd/resfork
./resfork version
```

Docker (static binary, scratch image):

```sh
docker build -t resfork .
docker run --rm -v /srv/retronas/shares:/data resfork audit -r /data/mac
```

Mount the share read-write if you want the container to change files.

## Commands

| Command | What it does |
|---|---|
| `resfork inspect [--json] [-r] <path...>` | Show data fork size, resource fork size, Type, Creator, Finder flags, and backend (`xattr`, `appledouble`, `macbinary`, `binhex`, `applesingle`, `plain`) |
| `resfork set-tc --type XXXX --creator YYYY [--flags 0xNNNN] [--backend ...] [--dry-run] <path...>` | Set Type, Creator, and Finder flags on live files |
| `resfork fix-tc [--dry-run] [--force] [--only-missing] [--rules file.json] [-r] <path...>` | Detect and repair missing Type/Creator codes |
| `resfork unpack [--out dir] [--backend xattr\|appledouble\|dotunderscore] [--dry-run] [--force] <path...>` | Unpack `.bin`, `.hqx`, `.as`, `._*`, or `.AppleDouble/<name>` into live forked files |
| `resfork pack [--out dir] [--format macbinary\|binhex\|applesingle] [--force] [-r] <path...>` | Pack live forked files into MacBinary III `.bin` (default) for FAT, HTTP, or Windows transfer |
| `resfork migrate [--from auto\|appledouble\|dotunderscore] [--to xattr\|appledouble\|dotunderscore] [--cleanup] [--dry-run] [-r] <dir>` | Move legacy sidecar metadata into Netatalk 4 / vfs_fruit xattrs (or the other sidecar style) |
| `resfork audit [--json] [-r] <dir>` | Report orphaned sidecars, missing Type/Creator, zero-byte resource forks, corrupt AppleDouble headers, duplicate metadata, and file name encoding issues |
| `resfork version` | Print the version |

Flags may go before or after the paths.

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

`fix-tc` checks rules in this order:

1. Custom magic rules from `--rules`
2. Built-in magic rules
3. Custom extension rules from `--rules`
4. Built-in extension rules (case-insensitive)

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
| NDIF / UDIF (`koly` trailer) | magic, `.smi`, `.dmg` | `rohd` / `ddsk` |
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

## Formats

- **AppleDouble v2 / AppleSingle**: header and entry table parsing with bounds checks; Finder info (9), resource fork (2), data fork (1), real name (3), comment (4), and file dates (8).
- **MacBinary I / II / III**: 128-byte header, CRC-16/XMODEM check for II/III, secondary header skip, 128-byte padding. Packing writes MacBinary III.
- **BinHex 4.0**: banner, 6-bit alphabet, RLE (`0x90`), header, data fork, and resource fork CRCs. Encoding is supported too.

## Limits

- Files are processed in memory (data forks up to 2 GiB).
- Resource forks in xattrs are limited by the file system's xattr size (about 64 KiB on ext4). Larger forks fail with an error from the kernel; use a sidecar backend for those.
- Only Linux stores the Netatalk xattrs. On other systems the sidecar backends still work.
- HFS disk image extraction is not part of Phase 1.

## Test

```sh
go test -race -count=1 ./...
```

Xattr tests run on `/tmp` or the working directory when the file system supports user xattrs, and skip otherwise.

## License

MIT. Copyright (c) 2026 Paul Doyle / CraZyP Industries LLC.
