# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY . .
ARG VERSION=0.1.0-mvp
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/resfork ./cmd/resfork

FROM scratch
COPY --from=build /out/resfork /usr/local/bin/resfork
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/resfork"]
CMD ["help"]
