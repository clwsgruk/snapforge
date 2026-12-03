# Repository guidance

These instructions apply throughout Snapforge. Follow the more specific
[backend](internal/AGENTS.md) and [frontend](frontend/AGENTS.md) rules
in those trees. Product documentation starts at [docs/index.md](docs/index.md).
Keep task reports, implementation plans, proposal mockups, and review captures
outside the repository.

## Runtime boundaries

- `gha` is the executable source and workflow branch. `data` is a public,
  data-only branch holding immutable audit records and the dashboard snapshot.
  The data branch ruleset gives `snapforge-publisher` exclusive write access.
- `snapforge-operator` reads the snapshot and dispatches dashboard actions.
  Its private key stays on the operator host. The dashboard image serves the
  embedded React bundle from `internal/dashboard/dist/`.
- Keep GitHub Actions secrets in their protected environments. The publisher
  key belongs to `data-publisher` and the provider key belongs to `repair-agent`.
  Reusable calls inherit secrets. Keep repository-level secrets empty so each protected job receives only its environment credentials.
- The operator controls target writes with `SNAPFORGE_TARGET_PAT` in
  `target-writes`. Apply and staging record a typed skip when it is absent.
  Keep provider and target credentials inside their owning execution boundaries.
- Public Actions artifacts, logs, summaries, and data records require
  redaction. Evidence links must point to redacted material. Keep credentials,
  runtime artifacts, generated assets, and local worktrees out of Git.

## Structure

Follow the [architecture guide](docs/architecture.md). Backend packages live in `internal/<capability>` and frontend route features
live in `frontend/src/views/<name>`. Organize code by ownership. Use a shared
package for a capability with a distinct contract and concrete consumers.

## Command-line interfaces

Follow the [Snapforge CLI conventions](docs/cli-guidelines.md) when editing
commands, workflow invocations or runtime launchers. Check command help,
machine-readable outputs and release compatibility as part of the change.
Keep each worker command family in one production file under `cmd/snapforge`
and put implementation in its owning capability. New and substantially
refactored files stay under 750 lines, functions under 75 lines, and control
flow at most two levels deep within each function. The function body is level
zero. Apply stricter limits where present, including the 500-line production
Go cap.

## Development workflow

Use the [Workshop checks](README.md#development) for development and CI. Run the production and visual suites for dashboard changes. In a Workshop shell, use the corresponding Bun commands in `frontend/`. Builds regenerate the embedded bundle. Run `git diff --check` and inspect scoped status before committing.

Go source follows the Google Go style guide. Run `workshop run -- format-go`,
document packages and exported names, handle returned errors deliberately,
prefer keyed non-trivial struct literals, and derive test contexts from
`t.Context()`.

Name the failure Snapforge can cause and test it at the smallest layer that
can observe the outcome. For parsing, decoding, validation and redaction,
use Hegel (`hegel.dev/go/hegel` or `@hegeldev/hegel`). Generate valid and
near-valid inputs, check exact boundaries, and derive the expected result
independently. Enumerate small fixed sets and keep named regressions for past
bugs. Use `hegel` when writing property tests and `hegel-review` when reviewing
them. If the relevant skill is unavailable locally, read its `SKILL.md` and
any referenced technique guides from the
[pinned upstream skills directory](https://github.com/hegeldev/hegel-skill/tree/88dc42e0751539d8c68208a8210f70f34f3e275d/skills).

Give each fixture a current consumer and only the data its contract requires.
Retire it with that consumer. When a stronger check covers an example's input
and outcome through the same boundary, remove the duplicate. Keep another
layer when it can detect a different failure. See the
[testing examples](docs/architecture.md#tests-and-generated-assets).

## Commits and releases

- Use Conventional Commits with `feat`, `fix`, `refactor`, `perf`, `test`,
  `docs`, `build`, `ci`, `chore`, `revert`, or `style`. Keep commits atomic,
  fold in related fixups, commit unsigned, and push once source checks pass.
- Keep `gha` history linear. Rebase team branches onto the latest `origin/gha`
  and integrate with `git merge --ff-only`. If the remote advances, rebase and
  verify the combined revision before pushing.
- Run release packaging from a successful push CI revision on `gha`. The
  release includes checksummed Linux binaries for `snapforge` and
  `snapforge-dashboard`, plus dashboard and agent images published to GHCR.
- Pin the trusted worker tag, source revision, binary SHA-256 and agent image digest in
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
