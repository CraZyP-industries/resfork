# ResFork roadmap

ResFork started as a tool for Classic Mac files on Linux NAS shares. CraZyP Productions is growing it into a tool that keeps files whole across many retro platforms. Whatever the computer, the goal is the same: store, unpack, and serve your files without losing the extra information that makes them work.

**You can follow along and suggest features in [GitHub Discussions](https://github.com/CraZyP-industries/resfork/discussions), or report problems in [GitHub issues](https://github.com/CraZyP-industries/resfork/issues).** Plans may change based on feedback from testers.

| Stage | What it covers |
|---|---|
| [Shipped](#shipped) | Classic Mac OS, Apple II and IIgs, and archive search |
| [Next](#next-amiga) | Amiga |
| [Planned](#planned-other-platforms) | Acorn RISC OS, Commodore 8-bit, BeOS/Haiku, and OS/2 |
| [In testing](#companion-apps-for-iphone-and-android) | Companion apps for iPhone and Android |
| [Exploring](#exploring) | More platforms and formats |

## Shipped

ResFork [v0.9.0](https://github.com/CraZyP-industries/resfork/releases/tag/v0.9.0) is available as a binary and as a Docker image. It keeps Classic Mac resource forks, Type/Creator codes, and icons intact on Linux, Netatalk 4, and Samba shares. It unpacks and packs MacBinary, BinHex, AppleSingle, and AppleDouble files, migrates and audits shares, and works with HFS disk images and BlueSCSI/ZuluSCSI cards. Earlier releases added Apple II ProDOS metadata, downloads with your own Internet Archive account, info icons in the web UI, a simpler web UI, archive.org search (off by default), and safer defaults: existing files are kept unless you choose to replace them, and the Docker image starts read-only and requires an access token. Version 0.8.0 added more disk image formats (compressed, segmented, DART, and wrapped images, MFS floppies, and Mac CDs), Mac ZIP, DiskDoubler, and PackIt unpacking, folder downloads and archive repacking, Classic HFS image editing, Finder comments, PICT and MacPaint previews, HFS+ image writing, and bootable Apple Partition Map images with an experimental clean-room 68k driver. Version 0.8.1 added experimental PowerPC boot support: the clean-room SCSI driver now has both 68k and SCSI Manager 4.3 entry points, bootable images use Apple_Driver43 by default, and HFS+ and HFS images can mark the Mac OS ROM file for newer PowerPC Macs. Version 0.9.0 adds Apple II and IIgs support and archive search. For Apple II and IIgs, it reads ProDOS and DOS 3.3 disk images, unpacks ShrinkIt/NuFX and Binary II archives, keeps ProDOS dates, includes an Apple II file type catalog, and converts disk images for use with ADTPro and CiderPress II. Archive search now covers archive.org plus optional connectors for Info-Mac, Asimov, Hotline, the Macintosh Garden FTP mirror, Apple II Documentation Project manuals, and Apple II Diskware, all off by default. Real Apple IIgs hardware testing is still a call for testers. See the [changelog](CHANGELOG.md) for the full list.

## Shipped: Apple II and IIgs

Apple II and IIgs support shipped in v0.9.0, starting with preserving file information and reading ProDOS and DOS 3.3 disks, and unpacking Apple II archives.

- **Keep ProDOS file information on Netatalk and Samba.** The metadata part is available starting with ResFork v0.7.0. ResFork can store the ProDOS file type, aux type, and access flags, write matching `pdos` Finder info, carry the information through migration and AppleSingle, and report mismatches in audits. Repairs are a dry run unless you ask to apply them. Mac Type/Creator fixes leave Apple II files alone. This was checked against Netatalk 4.2.3 and Samba 4.22 on disk and over their protocols. A real IIgs or emulator test is still needed. Since v0.9.0: ProDOS creation and modification dates are preserved across xattrs, AppleDouble sidecars, AppleSingle, and migration, and GS/OS extended (`$05`) resource forks extract directly into the Netatalk/Samba metadata layer. Real IIgs hardware testing over AppleShare and ADTPro is still open as a call for testers.
- **Work with existing servers.** This is designed to work with stock Netatalk 4 and Samba. You won't need a modified server. The metadata layer will also let ResFork warn about file names that old ProDOS clients can't use.
- **Browse and extract ProDOS and DOS 3.3 disk images.** Shipped in v0.9.0: covers `.po`, `.do`, `.dsk`, and `.2mg`/`.2img` files (140K floppies, 800K IIgs disks, and ProDOS hard disk images up to just under 32 MB), auto-detecting sector order and file system from contents and routing IIgs HFS volumes to the existing HFS reader.
- **Unpack ShrinkIt/NuFX and Binary II archives.** Shipped in v0.9.0: natively unpacks `.shk`, `.sdk`, and `.bxy` (Uncompressed, SQueeze, LZW/1, LZW/2) plus Binary II `.bny` and `.bqy` files, keeping both forks, ProDOS metadata, and dates, and verifying CRCs before saving.
- **Apple II file type catalog.** Shipped in v0.9.0: built-in ProDOS and DOS 3.3 file type and auxiliary type catalog with user overrides (`apple2-types.json`).
- **Work alongside ADTPro and CiderPress II.** Shipped in v0.9.0: lossless conversion between `.po`, `.do`/`.dsk`, and `.2mg` (sector-order and 2IMG conversion) plus optional NAPS file names (`NAME#062000`) on extract and import.
- **Use it from every interface.** Shipped in v0.9.0: available across the CLI (`resfork apple2`, `resfork prodos`, `resfork unpack`), HTTP API (`/api/apple2/*`, `/api/prodos`), and web UI, including read-only Apple II text previews (high-bit ASCII, CR line endings) and ProDOS 8 filename warnings.
- **Testing.** Compared byte-for-byte against CiderPress II (`cp2`) on ProDOS, DOS 3.3, 800K 2IMG, ShrinkIt LZW/2, and Binary II fixtures plus real public Apple II disks. Real Apple IIgs hardware testing over AppleShare and ADTPro remains open — volunteers welcome in GitHub Discussions!

Later Apple II work may include creating new ProDOS and DOS 3.3 disk images from a folder, and preparing Apple II images for BlueSCSI, ZuluSCSI, and similar SD storage. We may also propose an improvement to upstream Netatalk so that it reads and keeps the ProDOS entry in AppleDouble files itself. Apple II support in ResFork doesn't depend on that change.

## Shipped: archive search

Archive search shipped in v0.9.0. Search software archives from inside ResFork and download files with their forks and metadata intact. Users can sign in with their own archive.org account.

Besides archive.org, v0.9.0 adds optional connectors for Info-Mac, Asimov, Hotline, the Macintosh Garden FTP mirror, Apple II Documentation Project manuals, and Apple II Diskware. Every connector is off by default.

Support for a site is added only with that site's OK. Searches run only when a user asks, with caching and rate limits. Downloads follow each user's own permissions, and every file links back to its original listing. Read more about [archive integration](docs/archive-integration.md).

## Next: Amiga

The shared metadata work for Apple II makes it easier to add the other platforms. Amiga is next: keep Workbench `.info` icons, protection bits, file comments, and dates with their files, including FS-UAE `.uaem` metadata. Browse and extract ADF floppy images and Amiga hard disk images, and unpack LhA archives.

## Planned: other platforms

After Amiga, the other platforms are planned in this order:

1. **Acorn RISC OS.** Keep RISC OS file types and load and execution addresses, which are often stored only as a suffix on the file name. Extract ADFS disk images, Spark archives, and ZIP files that carry RISC OS data. Add BBC Micro DFS images and their load and execution addresses alongside it.
2. **Commodore 8-bit.** Browse and extract D64, D71, and D81 disk images and T64 tape archives, and read and write P00-style wrapper files. Keep PETSCII file names, PRG/SEQ/USR/REL file types, load addresses, and lock flags.
3. **BeOS and Haiku.** Keep extended attributes and their data types, including MIME types and icons. Transfer them through attribute-aware ZIP archives and Haiku packages.
4. **OS/2.** Keep OS/2 extended attributes such as file types, long names, and icons when files move from HPFS or JFS to a Linux share. Read and write ZIP archives that carry these attributes.

## Companion apps for iPhone and Android

Native companion apps for iPhone and Android are **in testing**. They connect to ResFork on your NAS, so you can work with your library from your phone.

## Exploring

These are ideas, not commitments. Tell us if one matters to you.

- **Apple Lisa.** Identify and extract files from Lisa Office System disks, keeping them separate from Mac disk images.
- **NeXT.** Keep NeXTSTEP application bundles, symbolic links, and file permissions intact, and look into UFS disk images.
- **Atari ST.** Browse and extract `.ST` and compressed `.MSA` disk images.
- **Classic DOS and Windows.** Preserve read-only, hidden, system, and archive flags, including the ones Samba already stores, and look into FAT floppy images.
- **CP/M.** Preserve user numbers and file attributes, and extract files from CP/M disk images.
- **More Apple II formats.** Read-only support for WOZ and NIB images, DOS 3.2, Apple Pascal, and CP/M disks. Also report damage in disk images without changing them.
- **Amiga DMS.** Look into unpacking DMS compressed disk images.
- **Other home computers.** Atari 8-bit, Amstrad CPC, Sinclair QL, TI-99/4A, and TRS-80.

## Get involved

We'd love help from people who use any of these computers. Each platform needs its own testers.

- **Apple II and IIgs:** test files on real hardware or emulators, especially over Netatalk AppleShare, Samba, and ADTPro.
- **Amiga, RISC OS, Commodore, BeOS/Haiku, and OS/2:** tell us which files and metadata you most often lose, and which tools the files need to work with.
- **Any other platform:** suggest it if you'd like ResFork to support it.

Say hi, volunteer to test, or suggest a feature in [GitHub Discussions](https://github.com/CraZyP-industries/resfork/discussions). Report bugs in [GitHub issues](https://github.com/CraZyP-industries/resfork/issues). Please put the platform name in the title.

Sample files, archives, and test disk images are very helpful, especially ones that break or behave unusually. Only share files you made yourself or have the right to share. Please don't upload copyrighted system software, ROMs, or commercial software unless you have permission to redistribute it. Remove any personal information first.
