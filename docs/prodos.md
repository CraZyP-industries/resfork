# Apple II ProDOS metadata

Apple II and IIgs files carry a ProDOS file type, an auxiliary type (often a load address), and access flags. On a Linux share these can be lost or hidden. ResFork can store them and keep them consistent with the Finder info that Apple II clients read.

This is the metadata part of Apple II support. Disk images, ShrinkIt archives, and the Apple II file type catalog are not included yet. See the [roadmap](roadmap.md).

ProDOS metadata support is available starting with ResFork v0.6.0.

## Where the information lives

| Storage | Finder info | Full ProDOS record |
|---|---|---|
| Extended attributes (Netatalk `ea = sys`, Samba `fruit:metadata = netatalk`) | `user.org.netatalk.Metadata` | Separate attribute `user.resfork.ProDOSInfo` |
| `.AppleDouble/<name>` sidecars | Entry 9 | Entry 11 |
| `._<name>` sidecars | Entry 9 | Entry 11 |
| AppleSingle exports | Entry 9 | Entry 11 |

The full record is the 8-byte AppleDouble entry 11 from RFC 1740: access, file type, and aux type, all big-endian.

ResFork never adds entry 11 to Netatalk's fixed 402-byte metadata attribute. Netatalk treats that attribute as invalid if its layout changes, and may delete it.

Netatalk serves Apple II clients from Finder info, not from entry 11. So ResFork always writes matching `pdos` Finder info:

| ProDOS file | Finder type | Finder creator |
|---|---|---|
| TXT $04, aux $0000 | `TEXT` | `pdos` |
| SYS $FF, aux $0000 | `PSYS` | `pdos` |
| S16 $B3, aux $0000 | `PS16` | `pdos` |
| $00, aux $0000 | `BINA` | `pdos` |
| Everything else | `p`, type byte, aux high byte, aux low byte | `pdos` |

The generic `p` form is used whenever the aux type is not zero, including text files, because the short forms cannot hold an aux type.

ResFork treats a file as Apple II only when the creator is `pdos` or a ProDOS record is saved. A Mac type that starts with `p` is not treated as Apple II.

## Commands

`resfork prodos show <path>` prints the saved record and the Finder info.

`resfork prodos set --type $06 --aux $2000 <path>` writes both forms. Numbers can be `$06`, `0x06`, or decimal. `--access` sets the access word (default `$00C3`). If the file already has Mac Finder info that is not a `pdos` mapping, ResFork refuses unless you pass `--force`. With `--force`, it backs up the old metadata first.

`resfork prodos repair <dir>` checks for mismatches. It is a dry run unless you pass `--apply`. Before each change it saves the old metadata in `.resfork-prodos-backup` next to the file.

| Finding | Default repair |
|---|---|
| Only the ProDOS record exists | Add matching `pdos` Finder info |
| Only `pdos` Finder info exists | Add the matching ProDOS record |
| The two differ | Keep the Finder info, because that is what clients see. Use `--prefer record` to keep the record instead |
| Mac Finder info beside a different ProDOS record | Report only |
| Record with a bad length | Report only, and keep the original bytes |

`resfork audit` reports the same ProDOS findings. It does not report Apple II files as missing Type/Creator codes.

## Protection and migration

`fix-tc`, the watch daemon, fetch auto-fix, and the `/api/fix-tc` endpoint skip Apple II files.

`migrate` carries entry 11 from sidecars into `user.resfork.ProDOSInfo`, and back into sidecars. With `--cleanup`, it removes a source sidecar only after the destination record matches.

Unpacking AppleSingle keeps entry 11. Packing to AppleSingle writes it. MacBinary and BinHex have no ProDOS entry, but they keep the `pdos` Finder info.

Netatalk reserves an all-zero entry 11 in its `.AppleDouble` sidecars. ResFork treats that placeholder as "no record".

## Limits

- Finder info holds an 8-bit type and a 16-bit aux type. Larger GS/OS values and the full access word stay in the ProDOS record. ResFork warns when an Apple II client would see less.
- When an older client sets a text file, Netatalk stores `TEXT` and drops a nonzero text aux type. If that aux type was never saved in a ProDOS record, repair cannot recover it.
- Netatalk does not read ProDOS info from `._` files in extended-attribute mode. Prefer `.AppleDouble` sidecars or extended attributes there.
- If a IIgs changes a file's type, Netatalk updates Finder info only. The saved record can then be stale. `audit` reports the mismatch.
- Testing used Netatalk 4.2.3 and Samba 4.22 over the network protocols and on disk. A real IIgs or emulator check is still needed.

## Netatalk metadata layout

Older ResFork versions wrote new metadata attributes with private entry IDs 16 to 19. Netatalk 4.2.3 rejected those attributes and deleted them when a client opened the file. New attributes now use the private entry IDs that Netatalk writes. When ResFork updates an older attribute, it rebuilds it in that layout and keeps the Finder info, comment, and dates.
