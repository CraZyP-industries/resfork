# Storage backends and formats

Classic Mac files have a data fork, a resource fork, and Finder metadata such as Type and Creator codes. ResFork keeps the data fork as the normal file and stores the rest in one of three backends.

## Backends

| Backend | Resource fork | Finder info | Used by |
|---|---|---|---|
| `xattr` | Extended attribute `user.org.netatalk.ResourceFork` | Extended attribute `user.org.netatalk.Metadata` | Netatalk 4 with `ea = sys`; Samba `vfs_fruit` with `fruit:metadata = netatalk` and `fruit:resource = xattr` |
| `appledouble` | `.AppleDouble/<name>` | Same file | Netatalk 2. Netatalk 2 stores folder metadata in `.AppleDouble/.Parent` |
| `dotunderscore` | `._<name>` | Same file | macOS, when copying to file systems without native forks |

Only Linux supports the Netatalk xattrs in ResFork. On other systems, use `appledouble` or `dotunderscore`.

## Reading order

ResFork reads live files in this order:

1. Netatalk/Samba xattrs, if either one exists.
2. `._<name>`.
3. `.AppleDouble/<name>`.

It doesn't combine metadata from different locations. If a file has both xattrs and a sidecar, `resfork audit` reports `duplicate_metadata`. Migration and auditing also understand Netatalk 2's `.AppleDouble/.Parent` folder metadata.

## Writing

When a CLI command uses its default `--backend auto` to change an existing file, ResFork:

1. Updates the xattrs if the file already has them.
2. Otherwise updates an existing sidecar, in the same style.
3. Otherwise uses xattrs if the file system supports them, or writes `._<name>`.

When unpacking a container or extracting an HFS image with `auto`, ResFork uses xattrs if supported and a sidecar otherwise. The server writes to its configured `--backend` by default.

Choosing `xattr` explicitly fails on a file system without xattr support. Updating an existing Netatalk metadata xattr replaces only the 32-byte Finder info, keeping comments, dates, and Netatalk's private fields. A new xattr uses the 402-byte layout that Netatalk and Samba use.

## Transfer formats

| Format | Extension | Read | Write |
|---|---|---|---|
| MacBinary I, II, III | `.bin` | Yes | MacBinary III |
| BinHex 4.0 | `.hqx` | Yes | Yes |
| AppleSingle | `.as` | Yes | AppleSingle v2 |
| AppleDouble | `._<name>`, `.AppleDouble/<name>` | Yes | As sidecar storage |

**MacBinary** starts with a 128-byte header. ResFork checks the CRC-16/XMODEM in MacBinary II and III, skips any secondary header, and handles 128-byte padding. MacBinary and BinHex store up to 63 bytes of the file name.

**BinHex 4.0** is a text encoding. ResFork recognizes its banner and decodes the 6-bit text and run-length encoding. It checks the CRCs of the header, data fork, and resource fork.

**AppleSingle** holds both forks and Finder info in one file (magic `0x00051600`). **AppleDouble** holds the resource fork and Finder info next to a separate data file (magic `0x00051607`).

## Archives

`resfork unpack` extracts StuffIt (`.sit`, including StuffIt 5), StuffIt X (`.sitx`), StuffIt self-extracting archives (`.sea`), and Compact Pro (`.cpt`) with the external `unar` tool. ResFork recognizes them by magic bytes or by extension.

ResFork runs `unar -forks hidden` and moves the extracted resource forks and Finder info into the chosen backend. It keeps modification dates. A resource-fork-only item becomes an empty data file with its resource fork attached. Paths outside the output folder and writes through symlinks are refused. ResFork can't create StuffIt or Compact Pro archives.

If the chosen backend is `xattr` and a resource fork is too large for an extended attribute, StuffIt and Compact Pro unpacking saves that file's metadata in a `._*` sidecar instead.
