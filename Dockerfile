# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY . .
ARG VERSION=0.2.0
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/resfork ./cmd/resfork

# Runtime image: debian-slim (not scratch) so the "unar" tool can be installed.
# unar (The Unarchiver) is used to unpack StuffIt (.sit/.sitx/.sea) and
# Compact Pro (.cpt) archives.
FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends unar \
 && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/resfork /usr/local/bin/resfork
# Share data is mounted at /data. The web UI and daemon listen on 8480.
WORKDIR /data
EXPOSE 8480
ENTRYPOINT ["/usr/local/bin/resfork"]
# Default: serve the web UI on 8480 and watch /data for dropped containers.
# Override with e.g. `docker run ... resfork audit -r /data`.
CMD ["serve", "--listen", "0.0.0.0:8480", "--root", "/data", "--watch", "/data", "--backend", "xattr"]
