# Repository guidance

These instructions apply throughout Snapforge. Follow the more specific
[backend](internal/features/AGENTS.md) and [frontend](frontend/AGENTS.md) rules
in those trees. Product documentation starts at [docs/index.md](docs/index.md).
Keep task reports, implementation plans, proposal mockups, and review captures
outside the repository.

## Runtime boundaries

- `gha` is the executable source and workflow branch. `data` is a public,
  data-only branch holding immutable audit records and the dashboard snapshot.
  The data branch ruleset gives `snapforge-publisher` exclusive write access.
- `snapforge-operator` reads the snapshot and dispatches dashboard actions.
  Its private key stays on the operator host. The dashboard image serves the
  embedded React bundle from `internal/httpserver/dist/`.
- Keep GitHub Actions secrets in their protected environments. The publisher
  key belongs to `data-publisher` and the provider key belongs to `repair-agent`.
  Repository-level secrets would be forwarded by reusable workflow calls.
- The operator controls target writes with `SNAPFORGE_TARGET_PAT` in
  `target-writes`. Apply and staging record a typed skip when it is absent.
  Keep provider and target credentials inside their owning execution boundaries.
- Public Actions artifacts, logs, summaries, and data records require
  redaction. Evidence links must point to redacted material. Keep credentials,
  runtime artifacts, generated assets, and local worktrees out of Git.

## Structure

Follow the [architecture guide](docs/architecture.md). Backend capabilities live
in `internal/features/<name>` and frontend route features live in
`frontend/src/views/<name>`. Extract a shared Go package at
`internal/<capability>` for a concrete second consumer. Organize code by feature
ownership.

## Command-line interfaces

Follow the [Snapforge CLI conventions](docs/cli-guidelines.md) when editing
commands, workflow invocations or runtime launchers. Check command help,
machine-readable outputs and release compatibility as part of the change.

## Development workflow

Use Canonical Workshop for development and CI. Launch it from the checkout as
described in [README.md](README.md), then run:

```bash
workshop run -- install
workshop run -- generate
workshop run -- check
workshop run -- test
workshop run -- test-production
workshop run -- test-visual
```

For focused frontend work, run the checks in `frontend` inside `workshop shell`.
Run `bun run check`, `bun run test`, `bun run build`, `bun run test:production`,
and `bun run test:visual`. Run `git diff --check` and inspect the scoped status
before committing. Builds regenerate `internal/httpserver/dist/`.

Go source follows the Google Go style guide. Run `workshop run -- format-go`,
document packages and exported names, handle returned errors deliberately,
prefer keyed non-trivial struct literals, and derive test contexts from
`t.Context()`.

Use [Hegel](https://hegel.dev/) property tests for parsing, decoding,
validation, redaction, and other input handling. Use `hegel.dev/go/hegel` in Go
and `@hegeldev/hegel` in the frontend. Keep named examples for regressions of
specific past findings.

## Commits and releases

- Use Conventional Commits with `feat`, `fix`, `refactor`, `perf`, `test`,
  `docs`, `build`, `ci`, `chore`, `revert`, or `style`. Keep commits atomic,
  fold in related fixups, commit unsigned, and push once source checks pass.
- Run release packaging from a successful push CI revision on `gha`. The
  release includes checksummed Linux binaries for `snapforge` and
  `snapforge-dashboard`, plus dashboard and agent images published to GHCR.
- Pin the trusted worker tag, source revision, and binary SHA-256 in
  `.github/worker-release.json`. Workflow jobs verify the downloaded bytes
  before use. The repair job accepts the controller image only at its configured
  digest. Record the release tag, source revision, image digests, and checks in
  the handoff.
- Report source push, workflow publication, and operator-host deployment as
  separate completion checks. Verify a deployed dashboard’s health and served
  bundle at the operator host.

## Dashboard time semantics

**Browser refresh** is the minute poll of `/api/v1/dashboard`. **Observation**
is when the monitor collected data and **Snapshot generated** is when the
publisher built that revision. The Actions schedule is hourly at minute 17 UTC
on a best-effort basis.
