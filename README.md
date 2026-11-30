# Snapforge

Snapforge monitors the repositories in `snapcrafters/tokenator:tokenator.yaml`
through GitHub Actions. It records findings, classifies failures, and supports
guarded reruns and agent repairs. A local dashboard reads the publisher's
immutable snapshot and dispatches operator requests.

Start with the [documentation index](docs/index.md), the
[Actions pipeline](docs/actions-pipeline.md) and the [safety model](docs/safety-model.md).

## Development

Install [Canonical Workshop and LXD](https://ubuntu.com/workshop/docs/tutorial/part-1-get-started/#tut-install).
From the checkout, launch the environment and run the same actions used in CI.

```bash
workshop launch
workshop run -- install
workshop run -- generate
workshop run -- check
workshop run -- test
workshop run -- test-production
workshop run -- test-visual
```

Workshop provides Go, Node, Bun, golangci-lint, Chromium libraries and the GitHub
CLI. Run `workshop refresh` after SDK changes or `workshop shell` for an
interactive shell. `workshop run -- test-race` runs the uncached Go race suite.
The production dashboard embeds the React frontend generated under
`internal/httpserver/dist/`.

`workshop run -- serve /path/to/dashboard.yaml` starts the dashboard with the
specified [local configuration](docs/dashboard.md). The defaults in
[`dashboard.example.yaml`](dashboard.example.yaml) select the production
controller repository and its data branch.

## Commands and endpoints

| Command or endpoint | Purpose |
| --- | --- |
| `snapforge discover`, `scan`, `reconcile` | Discover Tokenator inventory, collect a batch and reconcile coverage. |
| `snapforge decision`, `apply` | Bind an operator decision and perform its guarded effect. |
| `snapforge repair`, `validate` | Produce and validate a repair candidate. |
| `snapforge sweep`, `measure`, `publish` | Recover missing outcomes, measure data growth and publish durable records. |
| `snapforge-dashboard --config PATH` | Serve the embedded UI and read the verified data-branch snapshot. |
| `GET /api/v1/dashboard` | Load findings, coverage, operations and available controls. |
| `POST /api/v1/actions` | Dispatch an authorized operator request. |
| `GET /api/v1/health` | Report cached snapshot health and trust. |

The public controller repository retains only redacted records and evidence. See
[publication and bootstrap](docs/data-branch.md) for branch ownership and
[operator authorization](docs/safety-model.md#dashboard-authorization) for
effect admission.
