# ResFork documentation

<div class="rf-hero">
<img src="assets/master-R2d-productions-1024.png" alt="CraZyP Productions logo" width="150">
<div>
<p><strong>CraZyP Productions</strong></p>
<p class="rf-lead">Keep Classic Mac OS files whole on a Linux NAS.</p>
</div>
</div>

**Coming next: Apple II, Amiga, RISC OS and more. See the [ResFork Roadmap](roadmap.md).**

ResFork manages Classic Mac OS files, resource forks, and Type/Creator codes on Linux NAS shares served by Netatalk 4 and Samba `vfs_fruit`.

**Current version: [v0.6.0](https://github.com/CraZyP-industries/resfork/releases/tag/v0.6.0).** The Docker image is `ghcr.io/crazyp-industries/resfork`, with tags `0.6.0`, `0.6`, and `latest`. See the [changelog](changelog.md) for what changed in each release.

## What ResFork does

- Inspects data forks, resource forks, Type/Creator codes, and Finder flags.
- Unpacks and packs MacBinary, BinHex 4.0, AppleSingle, and AppleDouble files.
- Extracts StuffIt and Compact Pro archives with the external `unar` tool.
- Moves Netatalk 2 and macOS sidecars into extended attributes that Netatalk 4 and Samba share.
- Audits a share and repairs missing Type/Creator codes and icon flags.
- Reads, extracts, and creates Classic Mac disk images, and prepares images for BlueSCSI and ZuluSCSI.
- Runs a watch daemon with an embedded web UI and an HTTP API.

## Start here

| I want to… | Read |
|---|---|
| Install and run ResFork | [Install](install.md) |
| Set up the server | [Configuration](configuration.md) |
| Use the command line | [CLI reference](cli.md) |
| Call the server from another program | [HTTP API](api.md) |
| Share files with old Macs | [Netatalk and Samba setup](netatalk-samba.md) |
| See how archive sites fit in | [Archive integration](archive-integration.md) |

ResFork is written in Go with no external Go dependencies. The server, CLI, web UI, Docker image, and RetroNAS module are free and open source under the [MIT license](https://github.com/CraZyP-industries/resfork/blob/main/LICENSE). Separate from the code license, the ResFork name, CraZyP / CraZyP Productions / CraZyP Industries LLC branding, and official ResFork app icon artwork are reserved to CraZyP Industries LLC.
