# Limits

| Area | Limit |
|---|---|
| Data forks | Files are processed in memory. A single data fork read is limited to 2 GiB. |
| AppleDouble sidecars | A sidecar read by the storage layer is limited to 64 MiB. |
| Resource forks in xattrs | Limited by the file system; about 4 KiB per attribute on ext4. |
| Uploads and server downloads | 512 MiB by default, changed with `--max-upload-mb`. |
| CLI downloads | 512 MiB by default, changed with `resfork fetch --max-size-mb`. |
| Archives | Up to 4 GiB imported from one StuffIt, Compact Pro, DiskDoubler, PackIt, or ZIP archive; `unar` has a 10-minute timeout. |
| HFS / HFS+ creation | Classic HFS and HFS+ (raw, DC42 for Classic HFS, or APM). Explicit sizes from 64 KiB to 2 GiB. Classic HFS names up to 27/31 bytes; HFS+ names up to 255 UTF-16 code units. Built-in `--bootable` clean-room SCSI driver supports classic 68k (`_SCSIDispatch`) and PowerPC / Quadra AV SCSI Manager 4.3 (`Apple_Driver43`, `_SCSIAtomic`), plus New World Open Firmware HFS+ `tbxi` blessing. No clean-room `Apple_Driver_ATA` (Old World IDE) driver is included; New World IDE Macs boot via Open Firmware `tbxi`. |
| HFS reading | One fork up to 2 GiB. UDIF virtual disks up to 4 GiB. |
| Disk image compression | Encrypted ShrinkWrap images aren't supported. Segmented NDIF images are joined only when every part is in the same folder and keeps its resource fork. |
| Preview data | Sounds up to 8 MiB each; text previews show the first 8 KiB. Uncompressed sounds only. |
| Picture previews | PICT frames up to 8192 pixels on a side and 16 megapixels. Data forks over 64 MiB are not previewed. At most 16 `PICT` resources per file. |
| API requests | Common JSON POST bodies: 1 MiB. Rules upload: 2 MiB. |
| Catalog API | At most 500 results per request. |
| Activity | Last 200 events, kept in memory only. |
| MacBinary and BinHex names | Names are cut to 63 bytes when packing. |
| Operating systems | Netatalk xattrs are supported on Linux only. Published release builds are for Linux amd64 and arm64. |

## Known behavior in v0.7.0

- Since v0.7.0, uploading a file keeps an existing file with the same name and returns 409, unless `overwrite=true` or `force=true` is sent.
- Since v0.7.0, HFS extraction, HFS creation, `hfs fix-icons`, and BlueSCSI preparation keep existing output files and report which path exists, unless `--overwrite` or `overwrite: true` is used.
- MFS and Mac ISO 9660 images are read-only.
- PICT previews draw bitmaps and pixmaps (1, 2, 4, 8, 16, and 32-bit, packed or unpacked), rectangles, rounded rectangles, ovals, arcs (as ovals), lines, and polygons. Text, regions, clipping, patterns, and transfer modes are not drawn.
