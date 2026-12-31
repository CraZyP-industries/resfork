# BlueSCSI and ZuluSCSI

`resfork hfs bluescsi` makes an image file that you can copy to a BlueSCSI or ZuluSCSI SD card. ResFork writes a regular file; it doesn't write directly to a card.

| Kind | Output name | Data | Default SCSI ID |
|---|---|---|---|
| `hd` (default) | `HD<id>0_512_<Label>.hda` | Classic HFS or HFS+ hard disk, 512-byte sectors (raw or bootable APM) | 1 |
| `cd` | `CD<id>0_2048_<Label>.iso` | Raw CD image, padded to 2048-byte sectors | 3 |

```sh
# From a folder
resfork hfs bluescsi --id 2 --label Games --size 40M /srv/mac/games

# Bootable Classic HFS or HFS+ hard disk (clean-room 68k/PowerPC SCSI Manager 4.3 driver)
resfork hfs bluescsi --id 0 --bootable --label MacOS7 /srv/mac/sys7

# HFS+ hard disk
resfork hfs bluescsi --id 1 --fs hfs+ --label MacOS9 /srv/mac/sys9

# From an existing disk image, removing stale desktop databases
resfork hfs bluescsi --id 0 --strip-desktop --out-dir /tmp/sdcard old.dmg

# CD-ROM from an existing disc image
resfork hfs bluescsi --kind cd --id 3 disc.toast
```

## Details

- SCSI IDs run from 0 to 6. ID 7 belongs to the Mac itself. Give each device on the card a different ID.
- Hard disk mode turns a folder, or any readable disk image, into a new Classic HFS (`--fs hfs`, default) or HFS+ (`--fs hfs+`) image.
- Pass `--bootable` (clean-room 68k/PowerPC `Apple_Driver43` SCSI driver, or `--driver-type 68k` for `Apple_Driver`) or `--driver <file>` to wrap the `.hda` in an Apple Partition Map with automatic System Folder and New World `tbxi` blessing (`--bless auto|none|<folder>`).
- CD mode needs an existing disc image and won't accept a folder. It removes UDIF, NDIF, or Disk Copy 4.2 wrappers; other files are copied as raw data.
- The label comes from `--label`, or else from the volume or source name. ResFork keeps ASCII letters and digits (including lowercase), `-`, and `_`. Other characters become `_`. Labels are limited to 32 characters.
- `--strip-desktop` leaves out `Desktop DB`, `Desktop DF`, and `Desktop` files at the root of a hard disk image.
- By default, the command refuses to replace an existing file with the same name. Add `--overwrite`, or send `overwrite: true` in the API, to replace it.

Check the image, then copy it to the root of your SD card:

```sh
resfork hfs ls /srv/mac/HD20_512_Games.hda
```

See the [CLI reference](cli.md#hfs-bluescsi) and [`POST /api/hfs/bluescsi`](api.md#post-apihfsbluescsi).
