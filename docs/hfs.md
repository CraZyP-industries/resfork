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
