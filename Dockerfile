# syntax=docker/dockerfile:1.7

FROM oven/bun:1.4.0-debian AS web
WORKDIR /src/frontend
COPY frontend/package.json frontend/bun.lock ./
RUN bun install --frozen-lockfile
COPY frontend/ ./
RUN bunx --bun vp fmt --check --threads=1 && \
    bunx --bun oxlint src --threads=1 && \
    bunx --bun vp exec vitest run && \
    bunx --bun vp build && \
    bun run test:production

FROM golang:1.26.7-bookworm AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY config.example.yaml ./
COPY cmd/ cmd/
COPY internal/ internal/
COPY fixtures/ fixtures/
COPY --from=web /src/internal/httpserver/dist/ internal/httpserver/dist/
RUN CGO_ENABLED=0 go test ./... && \
    CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/snapcrafters-monitor ./cmd/snapcrafters-monitor

FROM node:24-bookworm-slim AS runtime
ARG CODEX_VERSION=0.152.1
RUN apt-get update && \
    apt-get install --no-install-recommends -y ca-certificates gh git openssh-client && \
    rm -rf /var/lib/apt/lists/* && \
    npm install --global "@openai/codex@${CODEX_VERSION}" && \
    npm cache clean --force
COPY --from=backend /out/snapcrafters-monitor /usr/local/bin/snapcrafters-monitor
COPY --chmod=755 docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN install -d -o node -g node -m 0750 /var/lib/snapcrafters-monitor
USER node
ENV SNAPCRAFTERS_MONITOR_LISTEN=:8080 \
    SNAPCRAFTERS_MONITOR_STATE_DIR=/var/lib/snapcrafters-monitor \
    SNAPCRAFTERS_MONITOR_CODEX_LAUNCHER=direct
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 CMD ["snapcrafters-monitor", "healthcheck"]
ENTRYPOINT ["docker-entrypoint.sh"]
CMD ["serve"]
