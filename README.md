# Snapcrafters Monitor

A durable maintenance harness for repositories in
`snapcrafters/tokenator:tokenator.yaml`. It collects GitHub workflows, issues and
PRs, classifies failures, reruns transient failures and delegates eligible source
repairs to an isolated agent. Validated patches can be staged to a `clwsgruk` fork;
opening a PR requires human approval of the exact proposal.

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
go run ./cmd/snapcrafters-monitor serve --scheduler=false --state-dir /tmp/snapcrafters-monitor
```

The Go backend uses Cobra/Viper and DBOS with embedded SQLite. The frontend uses
React/TypeScript, Pragma and Vite+; Bun and `bun.lock` manage dependencies.
Backend features live in `internal/features/`, frontend pages in
`frontend/src/views/`. The release binary embeds `internal/httpserver/dist/`;
`mise run generate` builds that bundle. Generated assets are not committed.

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

Authenticated dashboard controls support discovery, cancellation, classification
review and remediation decisions. All use the same write policy and approval gates.

## Configuration

Use [config.example.yaml](config.example.yaml) with `--config PATH`, or place
`snapcrafters-monitor.yaml` in `/etc/snapcrafters-monitor` or the working directory.
Unknown YAML keys and invalid values fail startup.

Precedence: file/defaults → `SNAPCRAFTERS_MONITOR_*` environment → saved dashboard
overrides. The file/environment result is the deployment baseline; clearing and
saving an override restores it. Deployment trust and runner isolation settings
are visible but locked. See [settings behaviour](docs/dashboard-design.md#settings).

Defaults: listen `:8080`; hourly cron `0 0 * * * *`; state
`/var/lib/snapcrafters-monitor`; Tokenator inventory; no agent profiles or dashboard
approver; GitHub writes disabled. Agent profiles may use any image implementing
the [task/result contract](docs/hermes-runner.md#host-preparation).

## Safety and state

Keep `SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=false` unless writes are authorized.
Enabling writes permits guarded reruns, FYI comments, fork creation and staging;
PR submission additionally requires a nonce-bound approval of base, patch,
validation and staging commit. Agent/validation execution has no GitHub credentials.

DBOS and application records share `monitor.db`. The journal stores compact
inputs/results, step state, messages and references. Large logs, patches and snaps
live under `<state-dir>/artifacts`: default capacity 10 GiB, warning at 80%, cleanup
at 90%. Active/submitted proposal evidence is pinned. The dashboard exposes scoped
read-only artifacts and structured step results, not filesystem paths, built snaps
or raw DBOS administration controls.

Runtime state belongs in `snapcrafters-monitor-state`; never commit databases,
WAL/SHM files, credentials, worktrees or logs. The service uses the current SQLite
schema and repository-observation format without importing other state formats.
See [DBOS persistence](docs/dbos-pipeline.md#persistence-recovery-and-decisions).

## Container and deployment

```bash
docker build -t snapcrafters-monitor:local .
```

The image builds/tests frontend and Go, then runs an unprivileged binary under
Pebble in Chiseled Ubuntu 24.04, without a package manager. Host `mise run check`
provides the type-aware frontend check; that analyzer exceeds Docker builder memory.

The private `clwsgruk/workspace` repository owns Hermes Compose, credentials,
volumes, proxy configuration and deployment procedures. Monitor and dedicated
[host runner](docs/hermes-runner.md) must use the same release. A commit or local
build is not a deployment: verify service recreation, health and served assets.
