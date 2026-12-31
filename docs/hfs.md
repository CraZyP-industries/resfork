# HFS disk images

ResFork reads Classic HFS (Mac OS Standard), HFS+, and HFSX disk images in pure Go.

## Supported images

| Container | Examples |
|---|---|
| Raw volume | `.dsk`, `.img`, `.hfs`, `.hda` |
| Disk Copy 4.2 | `.dc42`, and `.img` files with an 84-byte Disk Copy 4.2 header |
| Apple Partition Map | Partitioned disks and `.toast` CD images, including 2048-byte blocks |
| Wrapped HFS+ | HFS+ volume embedded in an HFS wrapper |
| UDIF | `.dmg` images using zero-fill, raw, ADC, zlib, bzip2, LZFSE, or LZMA (xz) data, with either an XML plist or a binary `blkx` resource fork |
| Disk Copy 6 NDIF | Images using raw, zero-fill, ADC, KenCode, Apple RLE, Apple LZH, or ShrinkWrap StuffIt data described by the `bcem` resource, including segmented images |
| DART | Apple DART floppy images (`.dart`, `.image`, or extensionless) using uncompressed, fast (RLE), or best (LZH) compression |
| Wrapped images | Any of the above inside a MacBinary (`.bin`), BinHex (`.hqx`), or AppleSingle file |

An NDIF image needs its `bcem` resource fork attached, either as a sidecar or xattr, or inside the MacBinary, BinHex, or AppleSingle wrapper. A segmented NDIF image is joined from the other parts in the same folder: each part carries a `bcm#` resource with its segment number, the segment count, and an image ID shared by every part, and the parts are matched by that ID rather than by file name. Any part can be opened. Encrypted ShrinkWrap images are not supported, because they need the password they were encrypted with.

## List and extract

```sh
resfork hfs ls disk.img
resfork hfs extract --dry-run disk.img
resfork hfs extract --out /srv/mac/from-image --backend xattr disk.img
```

Listing and extracting don't change the image. Extraction keeps both forks, Finder info, and dates. File and folder names are written safely for Linux: `/`, backslashes, and control characters become `_`; `.` becomes `_`; and `..` becomes `__`. If two names in the image become the same, the later one gets `~2`, `~3`, and so on.

By default, extraction refuses to write anything if any output file, or an AppleDouble sidecar for one, already exists, and reports which path exists. Add `--overwrite` to replace existing files. In the API, send `overwrite: true` (or `force: true`); otherwise an existing output returns 409.

!!! warning "Folder custom icons"
    A Classic Mac folder stores its custom icon in a file named `Icon` followed by a carriage return. In v0.6.0, extraction replaces that control character, so the file becomes `Icon_`. This also affects `hfs fix-icons` and `hfs bluescsi` when they repack an existing image.

## Create an image

```sh
resfork hfs create --name "Games" --size 20M /srv/mac/games /tmp/games.dsk
resfork hfs create --size 1440K --format dc42 ./floppy /tmp/floppy.dc42
```

New images are always Classic HFS, either raw or wrapped as Disk Copy 4.2.

- The volume name is converted to Mac OS Roman and cut to 27 bytes. File and folder names are cut to 31 bytes. Colons become `-`, and duplicate names get a `~2` style suffix.
- Sizes accept bytes or `K`, `M`, and `G` suffixes (powers of 1024), plus floppy sizes such as `400K`, `800K`, and `1440K`. Explicit sizes must be from 64 KiB to 2 GiB and are rounded up to 512-byte sectors. The default, `auto`, picks a size that fits.
- `--backend` chooses where to read the source metadata. `auto` reads xattrs first, then sidecars. `plain` ignores metadata.
- Sidecars, `.DS_Store`, symlinks, and other non-regular files are skipped.
- By default, an existing output image is kept and the command reports that it exists. Add `--overwrite` to replace it.

## Repair icons in an image

```sh
resfork hfs fix-icons old.dmg old-fixed.dsk
```

This always writes a Classic HFS image. Converting an HFS+ image this way changes its file system to Classic HFS, with Classic HFS name limits.

The web UI page **More**, **Disk images** (formerly the HFS Images tab) can inspect and extract images and prepare BlueSCSI/ZuluSCSI images. **Find images in share** looks for `.dsk`, `.img`, `.dc42`, `.toast`, and `.hfs` files.
