# Snapforge

A durable maintenance harness for repositories in
`snapcrafters/tokenator:tokenator.yaml`: collect GitHub activity, classify failures,
rerun transient failures and validate agent repairs. Patches are staged to a
`clwsgruk` fork; opening a PR requires approval of the exact proposal.

[Documentation](docs/index.md): [pipeline](docs/dbos-pipeline.md),
[classifiers](docs/classifiers.md), [remediators](docs/remediators.md),
[safety](docs/safety-model.md), [architecture](docs/architecture.md).

## Development

Install [Canonical Workshop and LXD](https://ubuntu.com/workshop/docs/tutorial/part-1-get-started/#tut-install).
From the checkout, launch the development environment and run the same actions
used in CI:

```bash
workshop launch
workshop run -- install
workshop run -- generate
workshop run -- check
workshop run -- test
workshop run -- test-production
```

`workshop.yaml` uses Canonical SDKs for Go 1.26, Node.js 24, Codex, and the
GitHub CLI, plus an in-project SDK for Bun, golangci-lint, and the C compiler.
No project toolchain needs to be installed on the host. Run `workshop refresh`
to apply SDK changes or `workshop shell` for an interactive shell. Authenticate
inside the workshop with `gh auth login` and `codex login` as needed. The
Workshop Codex SDK does not configure Snapforge's deployed remediation agents.

To connect the workshop to Tailscale, set up the `Canonical-Workshop` OAuth app
credential in the Workshop host's desktop keyring. See the
[Tailnet SDK setup guide](https://github.com/canonical/tailscale-sdk#using-the-sdk)
for creating the app or importing an existing credential. From the Workshop host,
refresh an existing workshop (or run `workshop launch` on first setup), then run:

```bash
workshop connect snapforge-dev/tailnet:tailscale-oauth-app \
  snapforge-dev/system:tailscale-oauth-app
workshop shell
```

Open the authorization URL printed by the shell in a browser on the Workshop
host and approve the request. The browser returns to
`http://127.0.0.1:8765/callback`. Run `tailscale status` inside the workshop to
verify that it joined your tailnet.

After generating the bundle, run `workshop run -- serve` and open
<http://localhost:8080>. This serves the dashboard with scheduling and write
actions disabled and uses `/tmp/snapforge` inside the workshop for state.

Stack: Go, Cobra/Viper, DBOS/SQLite and React/TypeScript with Pragma, Vite+ and Bun.
The binary embeds `internal/httpserver/dist/`, built by `workshop run -- generate`
and never committed. See [architecture](docs/architecture.md) for source ownership.

Go linting uses [`.golangci.yml`](.golangci.yml), which enables all non-deprecated
autofix linters in the pinned golangci-lint release alongside its standard checks.
`workshop run -- check` reports findings without changing source. To apply
available fixes, run `workshop exec -- golangci-lint run --fix ./...`, then
`workshop run -- format-go` and review the diff.

`workshop run -- test-race` runs the uncached Go race suite used in CI.
For optional browser checks, install Playwright's Chromium and its system
dependencies in the workshop after installing frontend dependencies:

```bash
workshop exec --uid 0 --cwd /project/frontend -- bun run playwright install-deps chromium
workshop exec --cwd /project/frontend -- bun run playwright install chromium
workshop exec --cwd /project/frontend -- bun run test:visual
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
Pebble in Chiseled Ubuntu 24.04, without a package manager. Workshop's `check`
action provides the type-aware frontend check; that analyzer exceeds Docker builder memory.

The private `clwsgruk/workspace` repository owns deployment configuration,
credentials and procedures. Monitor and [host runner](docs/hermes-runner.md) must
use the same release. Deployment requires service recreation, health checks and
served-asset verification; a commit or local build is insufficient.
