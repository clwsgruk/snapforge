# Snapcrafters Monitor

A standalone Go service that monitors the repositories declared by
`snapcrafters/tokenator:tokenator.yaml`. It collects GitHub workflow, issue, and
pull-request state, classifies failures, applies deterministic safety policy,
and serves an embedded React dashboard. Runtime observations, monitor cycles,
configuration, caches, and action history live in an embedded SQLite database
outside git; the old generated Quartz dashboard is no longer used.

## Architecture

The backend and frontend are organised feature-first, with shared packages introduced only after a concrete second consumer exists. The full conventions and rationale are in [CODE-STRUCTURE.md](CODE-STRUCTURE.md).

```text
cmd/snapcrafters-monitor/  process entry and Cobra command families
internal/features/         collect, classify, decide, act, monitor, and dashboard capabilities
internal/<capability>/     shared models and process adapters
internal/httpserver/       HTTP routes, middleware, and embedded frontend
frontend/src/views/        route/page features
```

- `internal/features`: domain capabilities, each exposed as one Go package and
  divided into cohesive sibling files as it grows.
- `internal/snapshot` and `internal/failure`: narrow shared models and evidence
  vocabulary with multiple feature consumers.
- `internal/github`, `internal/state`, `internal/codex`, `internal/command`,
  `internal/diagnostic`, and `internal/telemetry`: named
  process infrastructure rather than horizontal layer buckets.
- `internal/httpserver`: cross-cutting JSON endpoints, middleware, and the
  `go:embed` frontend.
- `frontend`: React 19, TypeScript, the Pragma application/global component
  packages and design tokens, and Vite+ (`vp`), with UI under
  `src/views/dashboard`. Bun is the package manager and `bun.lock` is
  authoritative.

Generated frontend bundles under `internal/httpserver/dist` are ignored
by git. Only a placeholder is tracked so a clean checkout can compile and run
Go tests; `mise run generate` and the container build produce the assets that
are embedded in a release binary.

The Go backend uses Cobra for its command tree, Viper for strict YAML and
environment configuration, and `go.yaml.in/yaml/v3` for Tokenator inventory.
GitHub REST operations use the authenticated `go-gh` client; `gh` is retained
only for failed-job log retrieval. Ambiguous classification and remediation
planning are through Codex.

## Safe defaults

`serve`, `run`, `act`, and remediation commands are read-only/dry-run by
default. Workflow writes require `--write-actions` or
`SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=true` plus applicable operator approval.
PR creation separately requires `--write-prs` plus approval. These flags do
not authorize each other.

The action service revalidates the latest Tokenator-derived observation,
endpoint, workflow role, evidence, dedupe key, and retry budget immediately
before a GitHub write. The implementation-facing safety summary is in
[SAFE-WORKFLOW-ACTIONS.md](SAFE-WORKFLOW-ACTIONS.md); the live operator policy
is maintained with the Hermes deployment.
Malformed legacy inventory, retry, observation, or action-history JSON fails
closed during the one-time database import instead of being interpreted as
empty state. New state is committed transactionally by SQLite.

Never commit `/var/lib/snapcrafters-monitor`, `monitor.db` (including its WAL
and shared-memory files), copied auth files, or remediation worktrees.

## Local development

```bash
mise install
mise run install
mise run generate
mise run check
mise run test
go run ./cmd/snapcrafters-monitor serve --scheduler=false --state-dir /tmp/snapcrafters-monitor
```

The dashboard API is `GET /api/v1/dashboard`; liveness/readiness is
`GET /api/v1/health`; Prometheus metrics are exposed at `GET /metrics`. The
metrics cover bounded-label HTTP traffic, GitHub operations, scheduler cycles,
and latest-cycle counts. The health endpoint returns 503 until the first successful cycle
exists and after any failed scheduler cycle until a later cycle succeeds. The
dashboard response includes current scheduler status, effective configuration,
and the latest 100 append-only audit records. The Automation panel shows the
configured harness/model/write boundary and durable action history across
cycles. It preserves the dashboard state from the last successful cycle alongside a visible
cycle-failure notification.
`snapcrafters-monitor healthcheck` checks readiness without requiring curl.

Useful one-shot commands:

```bash
go run ./cmd/snapcrafters-monitor collect --dry-run --state-dir /tmp/snap-monitor
go run ./cmd/snapcrafters-monitor run --state-dir /tmp/snap-monitor
go run ./cmd/snapcrafters-monitor act --dry-run --state-dir /tmp/snap-monitor plan.json
```

Run `snapcrafters-monitor --help` for the compatibility-oriented pipeline
subcommands.

### State migration

On its first database open, the service transactionally imports existing
snapshots, observations, inventory, retry state, classifications, action plans,
caches, and action ledger entries from the legacy JSON layout. The migration is
recorded in `schema_migrations` and is not repeated. Legacy files are left in
place as a rollback aid but are no longer read after the import succeeds; an
operator may archive or remove them after validating the new deployment.

Existing database snapshots are converted once into a completed monitor cycle.
New cycles link their observation, classifications, and action audit rows by ID;
the dashboard reconstructs its read model from the latest successful cycle, so
failed cycles cannot publish mixed-generation state. Snapshot documents are no
longer written.

## Container image

The `Dockerfile` builds the frontend and Go binary, then runs the service as the
unprivileged `node` user. The entrypoint copies only Codex `auth.json` and
`config.toml` from a read-only host mount into ephemeral container storage.
No secret belongs in this repository or the image.

```bash
docker build -t snapcrafters-monitor:local .
```

The private `clwsgruk/workspace` repository owns the Hermes host's Compose
configuration, credentials mounts, persistent volume, TSDProxy labels, update
procedure, and live verification runbook. The service remains the sole monitor
scheduler. Enabling automated writes is a separate reviewed change.

## Configuration

Configuration is loaded by Viper from `--config PATH`, or from an optional
`snapcrafters-monitor.yaml` in `/etc/snapcrafters-monitor` or the working
directory. Unknown YAML keys and invalid values fail startup. CLI flags override
configuration; the existing environment contract overrides the file. The
effective configuration is stored in `monitor.db`; on later starts it supplies
the baseline for values not explicitly set by a file or environment variable.
Start from `config.example.yaml` for file-based configuration. Defaults:

- listen on `:8080`;
- run immediately and every `1h`;
- store state in `/var/lib/snapcrafters-monitor`;
- use `snapcrafters/tokenator` and `tokenator.yaml` as inventory;
- collect up to four repositories concurrently;
- launch `codex` directly in the container and through `mise` on the host;
- keep deterministic action guardrails enabled;
- keep all GitHub actions disabled.

## Verification

```bash
go test ./...
go vet ./...
cd frontend
vp check
vp exec vitest run
vp build
bun run test:production
cd ..
docker build -t snapcrafters-monitor:local .
```

The image build repeats frontend format/lint checks with one worker, plus
frontend and Go tests and the production frontend build, before producing the
runtime image. `vp check` remains the required host-side type-aware check; its
Go-based TypeScript analyzer exceeds the constrained Docker builder's memory.
