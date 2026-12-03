# syntax=docker/dockerfile:1.7

ARG UBUNTU_RELEASE=24.04

FROM oven/bun:1.4.0-debian AS web
WORKDIR /src/frontend
COPY frontend/package.json frontend/bun.lock ./
COPY frontend/patches/ ./patches/
RUN bun install --frozen-lockfile
COPY frontend/ ./
RUN bun run build

FROM golang:1.26.7-bookworm AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=web /src/internal/dashboard/dist/ internal/dashboard/dist/
RUN CGO_ENABLED=0 go test -run '^TestEmbeddedDashboardAssets$' ./internal/dashboard && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
        -o /out/snapforge-dashboard ./cmd/snapforge-dashboard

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
COPY frontend/dashboard.example.yaml /etc/snapforge/dashboard.yaml
USER 1000:1000
ENV HOME=/home/snapforge
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/snapforge-dashboard"]
CMD ["--config", "/etc/snapforge/dashboard.yaml"]
