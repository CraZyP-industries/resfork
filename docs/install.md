# Install

## Docker

Pull and run the published image for Linux amd64 or arm64. Set an access token first:

```sh
docker pull ghcr.io/crazyp-industries/resfork:0.6.0
export RESFORK_AUTH_TOKEN='choose-a-long-secret'
docker run -d --name resfork -p 8480:8480 \
  -e RESFORK_AUTH_TOKEN \
  -v /srv/mac:/data \
  ghcr.io/crazyp-industries/resfork:0.6.0
```

Open `http://<host>:8480/`. The image includes `unar`.

The default command is:

```sh
resfork serve --listen 0.0.0.0:8480 --root /data --read-only --backend xattr
```

By default the image is read-only, does not watch or automatically unpack the mounted share, runs as user and group 568, and requires an access token. If `serve` starts without a token, the container exits and logs that `RESFORK_AUTH_TOKEN` is missing. The token itself is never logged.

To allow changes, drop `--read-only` by overriding the command, and make sure user 568 can write the mounted folder, or run with `--user UID:GID`. To watch a drop folder, add `--watch`:

```sh
docker run -d --name resfork -p 8480:8480 \
  -e RESFORK_AUTH_TOKEN \
  -v /srv/mac:/data \
  ghcr.io/crazyp-industries/resfork:0.6.0   serve --listen 0.0.0.0:8480 --root /data --watch /data/incoming --backend xattr
```

### Upgrading the Docker image

Earlier images ran as root, watched and automatically unpacked the whole mounted share, allowed writes, and did not require a token. Existing containers keep running the image they were created from. A container recreated from a newer image gets the new defaults.

| Earlier behaviour | How to keep it |
|---|---|
| Watched and unpacked everything in `/data`, and allowed writes | Override the command: `serve --listen 0.0.0.0:8480 --root /data --watch /data --backend xattr` |
| Ran as root | Add `--user 0:0` |
| No access token | Add `-e RESFORK_ALLOW_UNAUTHENTICATED=1`. The log says the server started without a token. |

For example, to keep all of the earlier defaults:

```sh
docker run -d --name resfork -p 8480:8480   --user 0:0 \
  -e RESFORK_ALLOW_UNAUTHENTICATED=1 \
  -v /srv/mac:/data \
  ghcr.io/crazyp-industries/resfork:TAG \
  serve --listen 0.0.0.0:8480 --root /data --watch /data --backend xattr
```

The `resfork` binary and services that run it directly, such as a systemd unit that passes `--watch`, are not affected by the image defaults.

Run a single CLI command:

```sh
docker run --rm -v /srv/mac:/data:ro ghcr.io/crazyp-industries/resfork:0.6.0 audit -r /data
```

Build your own image with an explicit version:

```sh
docker build --build-arg VERSION=0.6.0 -t resfork .
```

Without `--build-arg VERSION=...`, a Docker build reports `dev`.

## Binary

Download a static Linux build from the [v0.6.0 release](https://github.com/CraZyP-industries/resfork/releases/tag/v0.6.0). Use `arm64` in place of `amd64` for an ARM server.

```sh
curl -LO https://github.com/CraZyP-industries/resfork/releases/download/v0.6.0/resfork_0.6.0_linux_amd64.tar.gz
curl -LO https://github.com/CraZyP-industries/resfork/releases/download/v0.6.0/checksums.txt
sha256sum --check --ignore-missing checksums.txt
tar -xzf resfork_0.6.0_linux_amd64.tar.gz
sudo install -m 755 resfork /usr/local/bin/resfork
resfork version
```

Each tarball contains `resfork`, `README.md`, and `LICENSE`.

Install `unar` if you want to extract StuffIt and Compact Pro archives:

```sh
sudo apt install unar
# macOS with Homebrew
brew install unar
```

Everything else works without `unar`.

### Build from source

The project requires Go 1.27.3 or later, as declared in `go.mod`.

```sh
git clone https://github.com/CraZyP-industries/resfork.git
cd resfork
git checkout v0.6.0
CGO_ENABLED=0 go build -ldflags "-X main.version=0.6.0" -o resfork ./cmd/resfork
./resfork version
```

Always pass `-X main.version=...` with the version you are building. A plain `go build` reports the fallback value `dev`.

## RetroNAS

The RetroNAS installer module lives in Paul Doyle's own RetroNAS fork. It is still being fine-tuned and isn't in upstream RetroNAS yet.

That fork's installer puts the binary at `/opt/retronas/bin/resfork`, with a symlink at `/usr/local/bin/resfork`. The config directory is `/etc/retronas/resfork/`. The daemon runs as `retronas:retronas` and uses TCP port 8480 by default.

On any RetroNAS system, you can also run the Docker image or a release binary yourself. Point `--root` at the RetroNAS `macintosh` share and `--watch` at a drop folder inside it:

```sh
resfork serve --root /data/retronas/macintosh \
  --watch /data/retronas/macintosh/incoming \
  --listen 0.0.0.0:8480 --backend xattr
```

Both folders must already exist. Then set up [Netatalk and Samba](netatalk-samba.md).

## Quick check

```sh
resfork audit -r /srv/mac
resfork inspect --json -r /srv/mac
```

Both commands only read the share.
