# HFS disk images

ResFork reads Classic HFS (Mac OS Standard), HFS+, and HFSX disk images in pure Go.

## Supported images

| Container | Examples |
|---|---|
| Raw volume | `.dsk`, `.img`, `.hfs`, `.hda` |
| Disk Copy 4.2 | `.dc42`, and `.img` files with an 84-byte Disk Copy 4.2 header |
| Apple Partition Map | Partitioned disks and `.toast` CD images, including 2048-byte blocks |
| Wrapped HFS+ | HFS+ volume embedded in an HFS wrapper |
| UDIF | `.dmg` images using zero-fill, raw, ADC, zlib, or bzip2 data |
| Disk Copy 6 NDIF | Images using raw, zero-fill, or ADC data described by the `bcem` resource |

Newer UDIF codecs such as LZFSE and LZMA, and NDIF images using KenCode, are not supported. An NDIF image needs its `bcem` resource fork attached.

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
resfork hfs create --fs hfs+ --name "MacOS Extended" /srv/mac/files /tmp/files.hfsp.img
resfork hfs create --bootable --name "MacHD" /srv/mac/sys7 /tmp/boot.hda
resfork hfs create --driver ./my-driver.bin --name "MacHD" /srv/mac/sys7 /tmp/custom.hda
```

New images support both **Classic HFS** (`--fs hfs`, default) and **HFS+** (`--fs hfs+`), in raw (`--format raw`), Disk Copy 4.2 (`--format dc42`, Classic HFS only), or Apple Partition Map (`--format apm`) containers.

- For Classic HFS, the volume name is converted to Mac OS Roman and cut to 27 bytes, and file/folder names are cut to 31 bytes. For HFS+, volume and file/folder names use UTF-16 up to 255 code units. Colons become `-`, and duplicate names get a suffix.
- **System Folder blessing** (`--bless auto|none|<folder>`): by default (`auto`), if a top-level `System Folder` contains a `System` file, its CNID is recorded in the volume header / MDB Finder info (and Classic HFS boot blocks are written). Pass `--bless <folder>` to bless a specific relative folder path, or `--bless none` to skip blessing.
- **Partitioned and bootable images**: `--format apm` writes a Block 0 Driver Descriptor Map and Apple Partition Map. `--bootable` implies `--format apm` and embeds ResFork's clean-room 68k SCSI disk driver (`drivers/scsi68k/`, see `drivers/scsi68k/CLEAN-ROOM.md`). To use your own driver binary instead, pass `--driver <path>`.

!!! warning "Experimental clean-room 68k SCSI driver"
    The built-in `--bootable` SCSI driver (`drivers/scsi68k/`) is **experimental**. It is a clean-room 68000 driver written solely from public Apple documentation for classic 68k Macs using the original SCSI Manager (PowerPC / SCSI Manager 4.3 is not included). It has been verified by 68k assembly/disassembly and automated binary/APM checks, but has not yet been boot-tested on real Macintosh hardware. Use `--driver <path>` if you need a hardware-verified driver.
- Sizes accept bytes or `K`, `M`, and `G` suffixes (powers of 1024), plus floppy sizes such as `400K`, `800K`, and `1440K`. Explicit sizes must be from 64 KiB to 2 GiB and are rounded up to 512-byte sectors. The default, `auto`, picks a size that fits.
- `--backend` chooses where to read the source metadata. `auto` reads xattrs first, then sidecars. `plain` ignores metadata.
- Sidecars, `.DS_Store`, symlinks, and other non-regular files are skipped.
- By default, an existing output image is kept and the command reports that it exists. Add `--overwrite` to replace it.

## Repair icons in an image

```sh
resfork hfs fix-icons old.dmg old-fixed.dsk
resfork hfs fix-icons --fs hfs+ old-hfsp.img fixed-hfsp.img
```

By default (`--fs auto`), `hfs fix-icons` preserves HFS+ when the source image is HFS+/HFSX (unless `--format dc42` is requested) and writes Classic HFS for Classic HFS sources.

The web UI page **More**, **Disk images** (formerly the HFS Images tab) can inspect, extract, and create Classic HFS or HFS+ images (raw, Disk Copy 4.2, or partitioned/bootable APM with an optional uploaded driver binary and bless folder) and prepare BlueSCSI/ZuluSCSI images. **Find images in share** looks for `.dsk`, `.img`, `.dc42`, `.toast`, and `.hfs` files.
