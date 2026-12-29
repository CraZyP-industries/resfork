# Install

## Docker

Pull and run the published image for Linux amd64 or arm64:

```sh
docker pull ghcr.io/crazyp-industries/resfork:0.5.0
mkdir -p /srv/mac/incoming
docker run -d --name resfork -p 8480:8480 \
  -v /srv/mac:/data \
  ghcr.io/crazyp-industries/resfork:0.5.0
```

Open `http://<host>:8480/`. The image includes `unar`.

The default command is:

```sh
resfork serve --listen 0.0.0.0:8480 --root /data --watch /data --backend xattr
```

This watches the whole mounted share and automatically unpacks supported containers and archives. To watch only a drop folder, override the command:

```sh
docker run -d --name resfork -p 8480:8480 \
  -v /srv/mac:/data \
  -e RESFORK_AUTH_TOKEN \
  ghcr.io/crazyp-industries/resfork:0.5.0 \
  serve --listen 0.0.0.0:8480 --root /data --watch /data/incoming --backend xattr
```

In this second example, set `RESFORK_AUTH_TOKEN` in your shell first, or remove the `-e` line to run without authentication. Mount the share read-write if ResFork should change files.

Run a single CLI command:

```sh
docker run --rm -v /srv/mac:/data:ro ghcr.io/crazyp-industries/resfork:0.5.0 audit -r /data
```

Build your own image with an explicit version:

```sh
docker build --build-arg VERSION=0.5.0 -t resfork .
```

Without `--build-arg VERSION=...`, a local Docker build reports `0.2.0`.

## Binary

Download a static Linux build from the [v0.5.0 release](https://github.com/CraZyP-industries/resfork/releases/tag/v0.5.0). Use `arm64` in place of `amd64` for an ARM server.

```sh
curl -LO https://github.com/CraZyP-industries/resfork/releases/download/v0.5.0/resfork_0.5.0_linux_amd64.tar.gz
curl -LO https://github.com/CraZyP-industries/resfork/releases/download/v0.5.0/checksums.txt
sha256sum --check --ignore-missing checksums.txt
tar -xzf resfork_0.5.0_linux_amd64.tar.gz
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
git checkout v0.5.0
CGO_ENABLED=0 go build -ldflags "-X main.version=0.5.0" -o resfork ./cmd/resfork
./resfork version
```

Always pass `-X main.version=...` with the version you are building. A plain `go build` reports the fallback value `0.1.0-mvp`.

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
