# Snapcrafters Monitor

A durable maintenance harness for the repositories declared by
`snapcrafters/tokenator:tokenator.yaml`. It collects GitHub workflow, issue, and
pull-request state, classifies failures, performs one guarded rerun for transient
failures, and can ask an isolated agent to remediate non-transient failures. A
validated change may be staged to a `clwsgruk` fork automatically, but a pull
request is never created until the configured human approves the exact bound
proposal in the dashboard.

DBOS provides durable workflows, queues, recovery, cancellation, and cron. DBOS
and application state use the same embedded `monitor.db`; large logs, patches,
snap builds, and agent output live in a bounded content-addressed artifact store
outside the workflow journal.

See the [documentation index](docs/index.md) for the design and operational
guides maintained with the application.

## Architecture

The backend and frontend are organised feature-first, with shared packages introduced only after a concrete second consumer exists. The full conventions and rationale are in [the architecture guide](docs/architecture.md).

```text
cmd/snapcrafters-monitor/  process entry and Cobra command families
internal/features/         collection, maintenance, triage, recovery, remediation, validation, and dashboard
internal/<capability>/     shared models and process adapters
internal/httpserver/       HTTP routes, middleware, and embedded frontend
frontend/src/views/        route/page features
```

- `internal/features`: domain capabilities, each exposed as one Go package and
  divided into cohesive sibling files as it grows.
- `internal/harness`, `internal/execution`, `internal/agent`,
  `internal/artifact`, and `internal/runner`: durable records, DBOS, provider-neutral
  agent contracts, large-output storage, and the Unix-socket worker boundary.
- `internal/github`, `internal/state`, and `internal/telemetry`: named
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
GitHub REST operations use the authenticated `go-gh` client. `gh` is used for
failed-job logs and harness-owned fork/PR operations. Agent execution is
provider-neutral; configured profiles may use Codex, Pi, OpenRouter, or another
image implementing the task/result contract.

## Safe defaults

GitHub writes are disabled by default. One automatic failed-job rerun, an FYI
comment, fork creation, and staging pushes require `--write-actions` or
`SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=true`. PR submission additionally requires
an authenticated dashboard decision whose nonce and binding cover the base
SHA, patch, validation evidence, and staging commit. The target base is checked
again immediately before submission.
Malformed legacy inventory, retry, observation, or action-history JSON fails
closed during the one-time database import instead of being interpreted as
empty state. New state is committed transactionally by SQLite.

Never commit `/var/lib/snapcrafters-monitor`, `monitor.db` (including its WAL
and shared-memory files), copied auth files, or remediation worktrees.

The implemented write and approval boundaries are described in the
[safety model](docs/safety-model.md).

## Local development

```bash
mise install
mise run install
mise run generate
mise run format:go
mise run check
mise run test
go run ./cmd/snapcrafters-monitor serve --scheduler=false --state-dir /tmp/snapcrafters-monitor
```

The dashboard API is `GET /api/v1/dashboard`; liveness/readiness is
`GET /api/v1/health`; Prometheus metrics are exposed at `GET /metrics`. The
dashboard includes open findings, immutable classification revisions, pending
actions, and DBOS executions (queued, running, retrying, failed, cancelled, or
succeeded). Authenticated controls can request a repository scan, cancel an
execution, classify uncertain evidence, and approve/reject remediation.
`snapcrafters-monitor healthcheck` checks readiness without requiring curl.

Useful commands:

```bash
go run ./cmd/snapcrafters-monitor run --state-dir /tmp/snap-monitor
go run ./cmd/snapcrafters-monitor runner --state-dir /tmp/snap-monitor
```

`run` enqueues one durable inventory discovery. `serve --scheduler` registers
the configured cron expression with DBOS; there is no application timer loop.

### State migration

On its first database open, the service transactionally imports existing
snapshots, observations, inventory, retry state, classifications, action plans,
caches, and action ledger entries from the legacy JSON layout. The migration is
recorded in `schema_migrations` and is not repeated. Legacy files are left in
place as a rollback aid but are no longer read after the import succeeds; an
operator may archive or remove them after validating the new deployment.

Legacy snapshots are retained only as migration/dashboard compatibility data.
New collection writes one immutable repository observation per execution and
does not create aggregate snapshots.

## Container image

The `Dockerfile` builds the frontend and Go binary, then runs the service as an
unprivileged user in a Chiseled Ubuntu 24.04 runtime. The runtime contains only
the Ubuntu slices needed for GitHub and Git operations; it has no package
manager. Pebble runs as PID 1 and manages the monitor process from the bundled
service layer. No secret belongs in this repository or the image. The separate
rootless runner and its read-only provider credentials are described in
[Hermes maintenance runner contract](docs/hermes-runner.md).

```bash
docker build -t snapcrafters-monitor:local .
```

The private `clwsgruk/workspace` repository owns the Hermes host's Compose
configuration, credentials mounts, persistent volume, TSDProxy labels, update
procedure, and live verification runbook. Enabling automated writes is a
separate reviewed change.

## Configuration

Configuration is loaded by Viper from `--config PATH`, or from an optional
`snapcrafters-monitor.yaml` in `/etc/snapcrafters-monitor` or the working
directory. Unknown YAML keys and invalid values fail startup. CLI flags override
configuration; the existing environment contract overrides the file. The
effective configuration is stored in `monitor.db`; on later starts it supplies
the baseline for values not explicitly set by a file or environment variable.
Start from `config.example.yaml` for file-based configuration. Defaults:

- listen on `:8080`;
- register an hourly DBOS cron (`0 0 * * * *`, including seconds);
- store state in `/var/lib/snapcrafters-monitor`;
- use `snapcrafters/tokenator` and `tokenator.yaml` as inventory;
- serialize scans per repository while allowing different repositories to progress;
- leave agent profiles and the exact dashboard approver unset;
- keep all GitHub actions disabled.

## Journal and artifacts

The DBOS journal contains compact workflow inputs/results, step status, retry
state, messages, and references. Application tables contain findings,
classification history, proposals, action items, decision outbox records, and
small audit metadata. Full GitHub logs, agent transcripts, patches, validation
logs, and snap files do not enter either journal; they are content-addressed
under `<state-dir>/artifacts` with a 10 GiB default capacity (warning at 80%,
cleanup beginning at 90%). Active and submitted proposal evidence is pinned.

The dashboard provides an application-owned view of every recent DBOS
execution, its step timing/error metadata, and expandable structured step
outputs. Structured results can also be opened or downloaded as JSON. Patches,
agent logs, and validation logs referenced by an execution are available through
execution-scoped, read-only browser links; filesystem paths and built snaps are
not exposed. The raw DBOS administration server is not exposed through the
dashboard because it also contains mutation endpoints.

## Verification

```bash
go test ./...
go vet ./...
cd frontend
vp check
vp exec vitest run
vp build
bun run test:production
# Optional browser design review (installs Chromium separately):
bun run test:visual
cd ..
docker build -t snapcrafters-monitor:local .
```

The image build repeats frontend format/lint checks with one worker, plus
frontend and Go tests and the production frontend build, before producing the
runtime image. `vp check` remains the required host-side type-aware check; its
Go-based TypeScript analyzer exceeds the constrained Docker builder's memory.
