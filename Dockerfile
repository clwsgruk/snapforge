# syntax=docker/dockerfile:1.7

ARG UBUNTU_RELEASE=24.04
ARG CHISEL_VERSION=v1.5.0
ARG PEBBLE_VERSION=v1.32.2

FROM oven/bun:1.4.0-debian AS web
WORKDIR /src/frontend
COPY frontend/package.json frontend/bun.lock ./
COPY frontend/patches/ ./patches/
RUN bun install --frozen-lockfile
COPY frontend/ ./
COPY fixtures/snapshot/ /src/fixtures/snapshot/
RUN bunx --bun vp fmt --check --threads=1 && \
    bunx --bun oxlint src --threads=1 && \
    bunx --bun vp exec vitest run && \
    bunx --bun vp build && \
    bun run test:production

FROM golang:1.26.7-bookworm AS backend
ARG APP_REVISION=development
WORKDIR /src
RUN apt-get update && \
    apt-get install --no-install-recommends -y jq && \
    rm -rf /var/lib/apt/lists/*
COPY go.mod go.sum ./
RUN go mod download
COPY config.example.yaml ./
COPY cmd/ cmd/
COPY internal/ internal/
COPY fixtures/ fixtures/
COPY .github/ .github/
COPY --from=web /src/internal/httpserver/dist/ internal/httpserver/dist/
RUN CGO_ENABLED=0 go test ./... && \
    CGO_ENABLED=0 go build -trimpath \
        -ldflags="-s -w -X github.com/clwsgruk/snapforge/internal/httpserver/legacy.applicationVersion=${APP_REVISION}" \
        -o /out/snapforge ./cmd/snapforge-legacy && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
        -o /out/snapforge-dashboard ./cmd/snapforge-dashboard

FROM golang:1.26.7-bookworm AS pebble
ARG PEBBLE_VERSION
RUN CGO_ENABLED=0 go install github.com/canonical/pebble/cmd/pebble@${PEBBLE_VERSION} && \
    install -D -m 0644 /go/pkg/mod/github.com/canonical/pebble@${PEBBLE_VERSION}/COPYING /out/pebble/copyright

FROM ubuntu:${UBUNTU_RELEASE} AS runtime-rootfs
ARG TARGETARCH
ARG UBUNTU_RELEASE
ARG CHISEL_VERSION
RUN apt-get update && \
    DEBIAN_FRONTEND=noninteractive apt-get install --no-install-recommends -y ca-certificates gh && \
    rm -rf /var/lib/apt/lists/*
ADD https://github.com/canonical/chisel/releases/download/${CHISEL_VERSION}/chisel_${CHISEL_VERSION}_linux_${TARGETARCH}.tar.gz /tmp/chisel.tar.gz
COPY pebble/001-snapforge.yaml /tmp/001-snapforge.yaml
RUN tar -xzf /tmp/chisel.tar.gz -C /usr/local/bin chisel && \
    mkdir /rootfs && \
    chisel cut --release ubuntu-${UBUNTU_RELEASE} --root /rootfs \
        base-files_base \
        base-files_chisel \
        base-files_release-info \
        ca-certificates_data \
        dash_bins \
        git_bins \
        git_http-support \
        openssh-client_bins \
        openssh-client_config && \
    install -D -m 0755 /usr/bin/gh /rootfs/usr/bin/gh && \
    install -D -m 0644 /usr/share/doc/gh/copyright /rootfs/usr/share/doc/gh/copyright && \
    install -d -o 1000 -g 1000 -m 0750 \
        /rootfs/home/snapforge \
        /rootfs/var/lib/pebble/default/layers \
        /rootfs/var/lib/snapforge && \
    install -o 1000 -g 1000 -m 0644 /tmp/001-snapforge.yaml \
        /rootfs/var/lib/pebble/default/layers/001-snapforge.yaml && \
    printf 'snapforge:x:1000:\n' >>/rootfs/etc/group && \
    printf 'snapforge:x:1000:1000:Snapforge:/home/snapforge:/bin/sh\n' >>/rootfs/etc/passwd && \
    chown -R 1000:1000 /rootfs/var/lib/pebble/default

FROM ubuntu:${UBUNTU_RELEASE} AS dashboard-rootfs
RUN apt-get update && \
    DEBIAN_FRONTEND=noninteractive apt-get install --no-install-recommends -y ca-certificates && \
    rm -rf /var/lib/apt/lists/* && \
    install -D -m 0644 /etc/ssl/certs/ca-certificates.crt /rootfs/etc/ssl/certs/ca-certificates.crt && \
    install -d -o 1000 -g 1000 -m 0750 /rootfs/home/snapforge && \
    install -d -m 0755 /rootfs/etc && \
    printf 'snapforge:x:1000:\n' >>/rootfs/etc/group && \
    printf 'snapforge:x:1000:1000:Snapforge:/home/snapforge:/bin/sh\n' >>/rootfs/etc/passwd

FROM scratch AS dashboard
COPY --from=dashboard-rootfs /rootfs /
COPY --from=backend /out/snapforge-dashboard /usr/local/bin/snapforge-dashboard
COPY dashboard.example.yaml /etc/snapforge/dashboard.yaml
USER 1000:1000
ENV HOME=/home/snapforge
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/snapforge-dashboard"]
CMD ["--config", "/etc/snapforge/dashboard.yaml"]

FROM scratch AS runtime
COPY --from=runtime-rootfs /rootfs /
COPY --from=pebble /go/bin/pebble /usr/bin/pebble
COPY --from=pebble /out/pebble/copyright /usr/share/doc/pebble/copyright
COPY --from=backend /out/snapforge /usr/local/bin/snapforge
USER 1000:1000
ENV HOME=/home/snapforge \
    GH_CONFIG_DIR=/run/host-gh \
    PEBBLE=/var/lib/pebble/default \
    SNAPFORGE_LISTEN=:8080 \
    SNAPFORGE_STATE_DIR=/var/lib/snapforge
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 CMD ["snapforge", "healthcheck"]
ENTRYPOINT ["/usr/bin/pebble", "enter", "--verbose", "--args", "snapforge"]
CMD ["serve"]
