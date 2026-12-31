# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/resfork ./cmd/resfork

# Runtime image: debian-slim (not scratch) so the "unar" tool can be installed.
# unar (The Unarchiver) is used to unpack StuffIt (.sit/.sitx/.sea) and
# Compact Pro (.cpt) archives.
FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends unar \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --system --gid 568 resfork \
 && useradd --system --uid 568 --gid 568 --home-dir /data --no-create-home --shell /usr/sbin/nologin resfork
COPY --from=build /out/resfork /usr/local/bin/resfork
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
# Share data is mounted at /data. The web UI and daemon listen on 8480.
WORKDIR /data
EXPOSE 8480
# Run as an unprivileged user. Override with --user if the mounted share
# is owned by a different user.
USER 568:568
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
# Default: serve the web UI on 8480, read-only, without watching or
# automatically unpacking anything. An access token is required unless
# RESFORK_ALLOW_UNAUTHENTICATED=1 is set.
# Override with e.g. `docker run ... resfork audit -r /data/mac`.
CMD ["serve", "--listen", "0.0.0.0:8480", "--root", "/data", "--read-only", "--backend", "xattr"]
