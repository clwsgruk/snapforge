# Repository guidance

These instructions apply throughout Snapforge. More specific
instructions are inherited from `internal/features/AGENTS.md` and
`frontend/AGENTS.md` when working in those trees. Product documentation starts
at [docs/index.md](docs/index.md); keep durable explanation there instead of
expanding agent instructions with background material.

Keep task reports, implementation plans, and proposal mockups outside the repository.
Do not commit them unless explicitly requested; committed documentation should
describe the product, its architecture, or operational procedures.

## Boundaries

- The release is a Go binary with the production React bundle embedded from
  `internal/httpserver/dist/`. Frontend source is not read at runtime.
- This repository owns application source, tests, and the image build. The
  private `clwsgruk/workspace` repository owns the live Hermes deployment,
  credentials, Compose configuration, and operational runbook.
- Runtime state belongs in the `snapforge-state` volume. Never add
  `monitor.db`, its WAL/SHM files, credentials, remediation worktrees, or logs
  to git.
- Keep `SNAPFORGE_WRITE_ACTIONS=false` unless writes were separately
  and explicitly authorized. See [the safety model](docs/safety-model.md).

## Structure

Follow [the architecture guide](docs/architecture.md). In summary:

- backend capabilities live in `internal/features/<name>`;
- frontend route features live in `frontend/src/views/<name>`;
- shared Go packages at `internal/<capability>` require a concrete second
  consumer; and
- horizontal layers and catch-all `common`, `util`, or `helpers` packages are
  not valid ownership boundaries.

## Development workflow

Use Canonical Workshop for the development and CI toolchain. Launch it from
the checkout as described in [README.md](README.md), then run:

```bash
workshop run -- install
workshop run -- generate
workshop run -- check
workshop run -- test
workshop run -- test-production
```

For a frontend-only iteration, run the focused checks inside `workshop shell`:

```bash
cd frontend
bun run check
bun run test
bun run build
bun run test:production
```

Run `git diff --check` and inspect scoped `git status` before committing. Do not
commit generated files under `internal/httpserver/dist/`; builds regenerate
them.

Go source follows the Google Go style guide and is formatted with
`workshop run -- format-go`. Document packages and exported names, handle returned
errors deliberately, prefer keyed non-trivial struct literals, and derive test
contexts from `t.Context()`.

Test parsing, decoding, validation, redaction and other input handling with
[Hegel](https://hegel.dev/) property tests (`hegel.dev/go/hegel` in Go,
`@hegeldev/hegel` in the frontend) rather than one-off examples. Keep named
examples only as regressions for specific past findings.

## Commits

- Use Conventional Commits: `<type>(optional-scope): <imperative summary>`.
- Allowed types are `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `build`,
  `ci`, `chore`, `revert`, and `style`.
- Keep commits logically atomic. Inspect adjacent local commits and fold in
  fixups that belong to the same change; never leave `WIP`, `fixup!`, or
  bare-prose subjects in shared history.
- Commit without signing and push the completed branch autonomously. Do not
  wait for a separate request to push source-complete work.

## Source and deployment completion

A commit, push, local frontend build, or browser refresh does not deploy the
embedded UI.

- **Source complete** means checks pass and the requested commit/push is done;
  the live service remains unchanged.
- **Deployment complete** additionally means a new image was built, Compose
  recreated the service, health checks passed, and the tailnet endpoint served
  the new bundle.

Do not imply a live UI change from source work alone. When deployment is
requested, follow the external Hermes runbook and report image/container
recreation, health, and served-asset evidence.

Before handoff, report checks and commit/push status and confirm scoped
`git status` contains no runtime state, generated assets, credentials, or logs.

## Dashboard time semantics

The browser polls `/api/v1/dashboard` every minute, so “Last refresh” and “Next
refresh” describe client polling. `collected_at` and snapshot age describe the
latest monitor observation. The backend scheduler normally runs hourly; do not
present the browser countdown as its next collection time.
