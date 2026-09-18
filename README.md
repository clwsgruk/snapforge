# Snapforge

A durable maintenance harness for repositories in
`snapcrafters/tokenator:tokenator.yaml`: collect GitHub activity, classify failures,
rerun transient failures and validate agent repairs. Patches are staged to a
`clwsgruk` fork; opening a PR requires approval of the exact proposal.

[Documentation](docs/index.md): [pipeline](docs/dbos-pipeline.md),
[classifiers](docs/classifiers.md), [remediators](docs/remediators.md),
[safety](docs/safety-model.md), [architecture](docs/architecture.md).

## Development

```bash
mise install
mise run install
mise run generate
mise run format:go
mise run check
mise run test
go run ./cmd/snapforge serve --scheduler=false --state-dir /tmp/snapforge
```

Stack: Go, Cobra/Viper, DBOS/SQLite and React/TypeScript with Pragma, Vite+ and Bun.
The binary embeds `internal/httpserver/dist/`, built by `mise run generate` and
never committed. See [architecture](docs/architecture.md) for source ownership.

Go linting uses [`.golangci.yml`](.golangci.yml), which enables all non-deprecated
autofix linters in the pinned golangci-lint release alongside its standard checks.
`mise run check:go` reports findings without changing source. To apply available
fixes, run `mise exec -- golangci-lint run --fix ./...`, then `mise run format:go`
and review the diff. Autofix support does not mean every finding can be fixed
automatically. The initial configuration exposes the existing cleanup backlog;
Go lint checks will fail until those findings are resolved.

Additional checks:

```bash
cd frontend
bun run test:production
# Optional browser review; requires Chromium:
bun run test:visual
```

## Commands and endpoints

| Command / endpoint | Purpose |
| --- | --- |
| `serve --scheduler` | Serve dashboard/API and register the configured DBOS cron |
| `run` | Enqueue one durable inventory discovery |
| `runner` | Run the dedicated host worker; see [host setup](docs/hermes-runner.md) |
| `healthcheck` | Check readiness without curl |
| `GET /api/v1/dashboard` | Findings, classifications, pending actions and executions |
| `GET /api/v1/health` | Liveness/readiness |
| `GET /metrics` | Prometheus metrics |

Dashboard controls provide authenticated discovery, cancellation and review.

## Configuration

Use [config.example.yaml](config.example.yaml) with `--config PATH`, or place
`snapforge.yaml` in `/etc/snapforge` or the working directory.
Unknown YAML keys and invalid values fail startup.

Precedence: file/defaults → `SNAPFORGE_*` environment → saved dashboard
overrides. The file/environment result is the deployment baseline; clearing and
saving an override restores it. Deployment trust and runner isolation settings
are visible but locked. See [settings behaviour](docs/dashboard-design.md#settings).

Defaults: listen `:8080`; hourly cron `0 0 * * * *`; state
`/var/lib/snapforge`; Tokenator inventory; no agent profiles or dashboard
approver; GitHub writes disabled. Agent images must implement
the [task/result contract](docs/hermes-runner.md#host-preparation).

## Safety and state

Keep `SNAPFORGE_WRITE_ACTIONS=false` unless writes are authorized.
The [safety model](docs/safety-model.md) defines write gates, isolation and approvals.

DBOS and application records share `monitor.db`. Logs, patches and snaps live under
`<state-dir>/artifacts`: default capacity 10 GiB, warning at 80%, cleanup at 90%.
Active/submitted proposal evidence is pinned. Dashboard artifact access is scoped
and read-only; filesystem paths, built snaps and raw DBOS controls are not exposed.

Runtime state belongs in `snapforge-state`; never commit databases,
WAL/SHM files, credentials, worktrees or logs.
See [DBOS persistence](docs/dbos-pipeline.md#persistence-recovery-and-decisions).

## Container and deployment

```bash
docker build -t snapforge:local .
```

The image builds/tests frontend and Go, then runs an unprivileged binary under
Pebble in Chiseled Ubuntu 24.04, without a package manager. Host `mise run check`
provides the type-aware frontend check; that analyzer exceeds Docker builder memory.

The private `clwsgruk/workspace` repository owns deployment configuration,
credentials and procedures. Monitor and [host runner](docs/hermes-runner.md) must
use the same release. Deployment requires service recreation, health checks and
served-asset verification; a commit or local build is insufficient.
