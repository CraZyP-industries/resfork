# HFS disk images

ResFork reads Classic HFS (Mac OS Standard), HFS+, and HFSX disk images in pure Go. It also reads MFS floppy images and Mac-style ISO 9660 CD images, read-only.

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
| MFS floppy | 400K MFS images, raw or in a Disk Copy 4.2 wrapper |
| Mac ISO 9660 CD | `.iso`, `.cdr`, and raw 2352-byte `.bin` dumps that use the Apple ISO 9660 extensions |

An NDIF image needs its `bcem` resource fork attached, either as a sidecar or xattr, or inside the MacBinary, BinHex, or AppleSingle wrapper. A segmented NDIF image is joined from the other parts in the same folder: each part carries a `bcm#` resource with its segment number, the segment count, and an image ID shared by every part, and the parts are matched by that ID rather than by file name. Any part can be opened. Encrypted ShrinkWrap images are not supported, because they need the password they were encrypted with.

## MFS floppies and Mac ISO 9660 CDs

`hfs ls` and `hfs extract` (and the matching API routes) also open these older formats. Both are read-only: ResFork never writes to the image.

- **MFS** is the flat file system of the original 400K Mac floppies. Every file is listed at the top level, with its data fork, resource fork, Type, Creator, Finder flags, and dates.
- **Mac ISO 9660 CDs** store Mac files in an ordinary ISO 9660 file system. The resource fork is an ISO 9660 *associated file* with the same name, recorded just before the data fork. Type, Creator, and Finder flags are in the Apple `AA` (or older `BA`) System Use extension of the directory record. When the disc also has a Joliet tree, ResFork uses its longer names. When a disc has an Apple Partition Map with an HFS partition, that HFS partition is read instead. Files without Apple extensions are listed as `TEXT`/`hscd`, as the Mac ISO 9660 driver did. The `;1` version suffix and a trailing dot are removed from names. Hybrid discs that carry Mac files only as AppleDouble files in the ISO tree are not joined back together.

## List and extract

```sh
resfork hfs ls disk.img
resfork hfs extract --dry-run disk.img
resfork hfs extract --out /srv/mac/from-image --backend xattr disk.img
resfork hfs extract --out /srv/mac/picked disk.img "Apps/Docs/Letter" "Read Me"
```

Listing and extracting don't change the image. Pass one or more HFS paths after the image to extract only those files or folders instead of the whole volume. Extraction keeps both forks, Finder info (including folder Finder info), and dates. File and folder names are written safely for Linux: `/`, backslashes, and control characters become `_`; `.` becomes `_`; and `..` becomes `__`. The Classic Mac folder custom-icon file `Icon\r` is preserved verbatim (and Samba `vfs_fruit` `Icon\uf00d` maps back to `Icon\r` when packing), so custom folder icons survive extract and repack. If two names in the image become the same, the later one gets `~2`, `~3`, and so on.

By default, extraction refuses to write anything if any output file, or an AppleDouble sidecar for one, already exists, and reports which path exists. Add `--overwrite` to replace existing files. In the API, send `overwrite: true` (or `force: true`); otherwise an existing output returns 409.

## Edit an existing image

```sh
resfork hfs mkdir -p disk.img "Apps/Utilities"
resfork hfs add disk.img /srv/mac/MyApp "Apps/Utilities/MyApp"
resfork hfs replace disk.img /srv/mac/MyApp-v2 "Apps/Utilities/MyApp"
resfork hfs rm -r disk.img "Apps/Utilities"
```

Editing works on Classic HFS raw (`.dsk`, `.img`, `.hfs`, `.hda`), Disk Copy 4.2 (`.dc42`), and Apple Partition Map (`.apm`, `.hda`) images. Added and replaced files keep their data fork, resource fork, Type/Creator, Finder info, and dates. Changes rebuild the Catalog B-tree, Extents B-tree, and Volume Bitmap cleanly, verify the result before writing, and replace the image atomically via a temporary copy.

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
- **Partitioned and bootable images**: `--format apm` writes a Block 0 Driver Descriptor Map and Apple Partition Map. `--bootable` implies `--format apm` and embeds ResFork's clean-room dual-entry 68k + PowerPC SCSI Manager 4.3 disk driver (`Apple_Driver43`, `drivers/scsi68k/`, see `drivers/scsi68k/CLEAN-ROOM.md`) while auto-blessing `System Folder` (including New World Open Firmware `'tbxi'` bootfiles such as `Mac OS ROM`). Use `--driver-type 68k` to force a classic `Apple_Driver` partition, or pass `--driver <path>` to embed your own driver binary.

!!! warning "Experimental clean-room 68k & PowerPC SCSI driver"
    The built-in `--bootable` SCSI driver (`drivers/scsi68k/`) is **experimental**. It is a clean-room 68000 driver written solely from public Apple documentation with dual entry points: offset 0 for classic 68k Macs (`_SCSIDispatch`) and offset 8 for PowerPC / Quadra AV SCSI Manager 4.3 (`Apple_Driver43`, `_SCSIAtomic`). Classic 68k booting has been tested to the System 7.5 Finder in QEMU `-M q800`, and New World HFS+ `tbxi` booting has been verified to Mac OS 9's `Mac OS ROM` startup in QEMU `-M mac99`. Live SCSI Manager 4.3 booting on real PowerPC SCSI hardware and clean-room `Apple_Driver_ATA` (IDE) drivers are not yet verified/included. Use `--driver <path>` if you need a hardware-verified driver.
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
