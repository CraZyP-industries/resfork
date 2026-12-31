# Troubleshooting

## "unar not found"

Install `unar` with `apt install unar` or `brew install unar`, or set `--unar` or `RESFORK_UNAR`. The published Docker image already includes it.

## Resource fork is too large for an extended attribute

Extended attributes have a size limit set by the file system; on ext4, one attribute holds at most about 4 KiB. StuffIt and Compact Pro unpacking fall back to a `._*` sidecar. Other writes can fail.

Unpack or extract with `--backend dotunderscore` or `--backend appledouble` instead. Remember that with `auto`, ResFork reads existing xattrs before sidecars.

## "filesystem does not support extended attributes"

The file system doesn't support user extended attributes, or ResFork isn't running on Linux. Choose `appledouble` or `dotunderscore`.

## A Mac shows generic icons or can't open a file

Run `resfork inspect` on the file and check its Type, Creator, and resource fork size. If the codes are missing, preview a repair with `resfork fix-tc --dry-run`. If the icons are wrong, preview `resfork fix-icons --dry-run`. Also check that your [Netatalk and Samba settings](netatalk-samba.md) match the backend.

## Metadata disappeared after copying files

Many copy tools and ZIP archives drop extended attributes and hidden sidecars. Use `resfork pack` to make a single MacBinary, BinHex, or AppleSingle file before moving it.

## Upload refused because the file exists

Since v0.7.0, `/api/upload` keeps an existing file with the same name and returns 409. The web UI says so and offers **Replace existing file**, which asks you to confirm. To replace it from the API, send `overwrite=true`. Without `dir`, it saves to the share root. Set `dir` to an existing folder, such as `incoming`, to save elsewhere.

## "output ... already exists"

Choose another output folder or rename the existing file. Use `--force` only if you want to replace the unpacked or packed output.

## "refusing to fetch from loopback, private, or link-local IP address"

ResFork blocks these addresses by default. If you trust the source, start the server with `--allow-private-fetch`, or add that flag to `resfork fetch`.

## The watcher doesn't process a file

- Make sure `--watch` is set. The watcher is off by default, except in the Docker image's default command.
- `--read-only` turns the watcher off.
- Wait at least two scans so the file is stable.
- If the output file already exists, the watcher leaves it alone. Check `/api/activity` for skip or error events.
- Temporary files and files that the watcher doesn't recognize are ignored.

## API returns 401 or 403

401 means the authentication token is missing or wrong. 403 usually means the path is outside `--root`, or the server is in read-only mode. Read the `error` message in the response.

## The version looks old

Builds without an explicit version report the fallback value `dev`, for both `go build` and Docker, including the Docker `main` image. See [Install](install.md) for builds with an explicit version. Published releases report the correct version.

## A disk image won't open

Check the [supported image formats](hfs.md#supported-images). Convert LZFSE or LZMA disk images to another format first. For NDIF images, keep the resource fork that contains `bcem`.

## mDNS discovery doesn't find the server

mDNS may not pass through Docker bridge networks. Enter the server's address by hand. ResFork keeps running if mDNS fails to start.
