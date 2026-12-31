# FAQ

## What does ResFork preserve?

The data fork, the resource fork, and Finder metadata, including Type/Creator codes and Finder flags. Disk image extraction also keeps file dates. See [Storage backends and formats](storage.md).

## Which backend should I use?

Use `xattr` on Linux shares served by Netatalk 4 or Samba `vfs_fruit`. Use `appledouble` for Netatalk 2-style sidecars, or `dotunderscore` for `._*` sidecars.

## Can I try a command before changing files?

Yes. Many commands have `--dry-run`, including `fix-tc`, `fix-icons`, `unpack`, `pack`, `migrate`, `set-tc`, `set-flags`, and `hfs extract`. `audit`, `inspect`, `lookup`, `rsrc ls`, and `hfs ls` only read.

## Does unpacking delete the original archive?

No. Unpacking and the watcher keep the original container.

## Can ResFork create StuffIt archives or HFS+ images?

No. It extracts StuffIt and Compact Pro archives, and it reads HFS+ and HFSX images. It writes MacBinary, BinHex, and AppleSingle files, and Classic HFS disk images.

## Does ResFork need the Internet?

No, except for downloads you start with `resfork fetch`. The Type/Creator rules and catalog are built into the binary, and the web UI is embedded.

## Can ResFork search archive sites?

Starting with v0.7.0, ResFork can search archive.org, list an item's files, and download one file to the share. This is off by default and must be turned on by an administrator. It can also download from a direct URL. See [Archive integration](archive-integration.md).

## Does the server need root?

No. Run it as a user that can read and write the shared folder.

## Is the RetroNAS module available upstream?

No. It's in Paul Doyle's own RetroNAS fork, is still being fine-tuned, and isn't in upstream RetroNAS yet. See [Install](install.md#retronas).

## How do I build this documentation site?

```sh
python3 scripts/gen_rules_docs.py
pip install -r requirements-docs.txt
mkdocs build --strict
```

## Where can I read what a web UI option does?

Select the small **i** icon next to it. On a phone, tap the icon; with a keyboard, focus it and press Enter or Space. Tap or click outside the description, or press Escape, to close it.
