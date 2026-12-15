#!/bin/bash
set -euo pipefail

go version
go env GOOS GOARCH CGO_ENABLED CC
CGO_ENABLED=1 go test -race -count=1 -timeout=15m \
  ./cmd/snapforge ./cmd/snapforge-agent ./cmd/snapforge-dashboard ./internal/agent ./internal/agentruntime \
  ./internal/github ./internal/dashboard ./internal/ledger ./internal/databranch \
  ./internal/action ./internal/notification ./internal/scan ./internal/repair ./internal/validation
