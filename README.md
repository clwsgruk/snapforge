# Snapforge

Snapforge monitors the Snapcrafters repositories listed in Tokenator. Every two hours, a GitHub Actions run scans them, classifies findings and reserves work. The dashboard shows each outcome, including the validated patch and its staged fork commit when available.

## Development

Install [Canonical Workshop and LXD](https://ubuntu.com/workshop/docs/tutorial/part-1-get-started/#tut-install). From this checkout, run the same checks as CI.

```bash
workshop launch
workshop run -- install
workshop run -- generate
workshop run -- check
workshop run -- test
```

Frontend or dashboard changes also need `workshop run -- test-production` and `workshop run -- test-visual`. Use `workshop run -- test-race` for the worker's race checks. The generated frontend under `internal/dashboard/dist/` is embedded at build time.

## Operate

- [Follow a monitor run](docs/actions-pipeline.md) from repository coverage to its findings and workers.
- [Review a patch, its validation logs and GitHub diff](docs/dashboard.md#review-or-approve-a-repair), then approve or request a revision.
- [Recover interrupted work](docs/observability.md#recover-an-interrupted-run) or [verify the running source revision](docs/actions-pipeline.md#worker-revisions).
- [Start the dashboard](docs/dashboard.md#configuration-and-startup) with a copy of [dashboard.example.yaml](frontend/dashboard.example.yaml).

See the [documentation index](docs/index.md) for architecture, credentials and audit records.
