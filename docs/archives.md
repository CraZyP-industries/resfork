# Mac archives: ZIP, DiskDoubler, PackIt, folders, and repacking

ResFork can unpack Mac ZIP files, DiskDoubler archives, and PackIt archives, save a whole folder as one file that keeps resource forks and Finder info, and convert an archive into a format older Macs can open.

## Supported archives

| Format | Extensions | How it is recognized | Unpacked with |
|---|---|---|---|
| StuffIt 1.x-5.x, StuffIt X, self-extracting | `.sit`, `.sitx`, `.sea` | Magic bytes or extension | `unar` |
| Compact Pro | `.cpt` | Header check or extension | `unar` |
| DiskDoubler | `.dd` | `DDAR` (DiskDoubler 3.x archives), `DDA2` (DiskDoubler Pro), `AB CD 00 54` (single compressed files), or extension | `unar` |
| PackIt | `.pit` | `PMag`, `PMa4`, `PMa5`, `PMa6`, or extension | `unar` |
| Mac ZIP | `.zip` | `.zip` extension plus the ZIP signature | Built in (pure Go, no `unar` needed) |

All of these work with `resfork unpack`, `POST /api/unpack`, and the **Unpack** button in the web UI. Resource forks, Type/Creator codes, Finder flags, and dates are kept, using the same storage backend as other unpacks.

### Mac ZIP files

ZIP files made on a Mac (for example by Finder's Compress or Archive Utility) store each file's data fork normally and put its resource fork and Finder info in an AppleDouble file under `__MACOSX/`, named `._<name>`. ResFork joins those pairs back together, so the unpacked files keep their forks and codes. The `__MACOSX` folder itself is not unpacked, and other files inside it (such as `.DS_Store`) are ignored. Plain ZIP files without `__MACOSX` entries unpack as ordinary files.

ZIP files are only treated as archives when they end in `.zip`, so other ZIP-based files are left alone. Encrypted ZIP entries, symbolic links, and paths that would escape the output folder are refused. When watching is on, new `.zip`, `.dd`, and `.pit` files are unpacked automatically like StuffIt archives.

### DiskDoubler and PackIt limits

Unpacking uses `unar` from The Unarchiver, which the Docker image already includes. `unar` handles DiskDoubler 3.x archives well. DiskDoubler Pro 4.x archives and split DiskDoubler segments (`.dd.1`, `.dd.2`) are only partly supported by `unar`; when `unar` cannot read one, ResFork reports the `unar` error and imports nothing from that archive. Password-protected PackIt archives (`PMa5`, `PMa6`) need a password, which ResFork does not ask for, so they fail with an error.

## Save a folder as one file

`resfork bundle` packs a folder into one file that keeps resource forks and Finder info.

```text
resfork bundle [--format zip|hfs] [--image-format raw|dc42] [--out file|-] [--name vol] [--size auto|800K|...] [--force] [--json] <folder>
```

- `--format zip` (default) writes a Mac ZIP. The folder is the top-level directory, and each file or folder with Mac metadata gets an AppleDouble entry `__MACOSX/<folder>/.../._<name>`, the layout macOS Archive Utility creates and reads. Hidden sidecar files (`._*`, `.AppleDouble`) and `.DS_Store` are folded into those entries rather than stored as files. Symbolic links are skipped.
- `--format hfs` writes a Classic HFS disk image, the same as `resfork hfs create`. `--image-format dc42` wraps it as Disk Copy 4.2.
- By default the output is `<folder>.zip` or `<folder>.dsk` next to the folder. `--out -` writes to standard output. An existing output file is not replaced unless you add `--force`.

```sh
resfork bundle "/srv/mac/Games"                  # Games.zip
resfork bundle --format hfs "/srv/mac/Games"     # Games.dsk
```

### HTTP API

`GET /api/bundle?path=<folder>&format=zip|hfs` downloads the folder. Optional: `image_format=raw|dc42`, `name`, `size`. It changes nothing on the server, so it works on a read-only server.

```sh
curl -o Games.zip "http://localhost:8480/api/bundle?path=Games&format=zip"
```

### Web UI

Under the file list on **Files**, **Download folder as ZIP** and **as HFS image** download the folder you are looking at.

## Repack an archive for older Macs

Newer archives, such as StuffIt 5 and StuffIt X, cannot be opened by older systems such as System 6. `resfork repack` unpacks an archive into a temporary folder, keeping forks, and then packs that folder into a Classic HFS disk image (default) or a Mac ZIP.

```text
resfork repack [--format hfs|zip] [--image-format raw|dc42] [--out file|-] [--name vol] [--size auto|...] [--unar path] [--force] [--json] <archive>
```

- Works with any archive `unpack` supports: `.sit`, `.sitx`, `.sea`, `.cpt`, `.dd`, `.pit`, and `.zip`.
- If the archive contains a single top-level folder, that folder becomes the volume (or the top of the ZIP), so there is no extra wrapper folder. Otherwise the volume is named after the archive.
- The default output is the archive name with `.dsk` (or `.zip`) in place of its extension, next to the archive. The archive itself is not changed.
- The HFS image is not bootable and has no driver partition; it is a plain HFS volume.

```sh
resfork repack "New App.sit"                 # New App.dsk
resfork repack --format hfs --image-format dc42 "New App.sitx"
resfork repack --format zip "Old.dd"
```

### HTTP API

`GET /api/repack?path=<archive>&format=hfs|zip` downloads the repacked file. Optional: `image_format`, `name`, `size`. Nothing is written to the share.

### Web UI

Select an archive, open **Advanced details**, and under **Unpack and pack** use **download as HFS disk image** or **download as Mac ZIP**.

To use the result on an old Mac, copy the `.dsk` or `.dc42` file to it (for example with a floppy image, an emulator, or a file server) and mount it with Disk Copy or a similar tool.
