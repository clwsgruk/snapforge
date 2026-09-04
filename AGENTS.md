# AGENTS.md - Snapcrafters Monitor

These instructions apply to this repository.

## Runtime architecture

- The service is a Go binary with the React production bundle embedded at build
  time from `internal/httpserver/dist/`.
- The Dockerfile builds the frontend, copies its output into the Go build
  context, and then compiles the binary. Frontend source is not read at runtime.
- The live service runs separately from this source checkout. The deployment
  configuration and operational runbook live in the private Hermes workspace.
- Runtime state is stored in `monitor.db` in the `snapcrafters-monitor-state`
  named volume and must remain outside git.

## Code structure

- Follow [CODE-STRUCTURE.md](CODE-STRUCTURE.md): Go capabilities live in
  `internal/features/<name>`, and frontend features in `frontend/src/views/<name>`.
- Shared Go packages at `internal/<capability>` require a concrete second
  consumer. Do not recreate horizontal layer or junk-drawer directories.
- Nested guidance in `internal/features/AGENTS.md` and `frontend/AGENTS.md`
  applies when editing those trees.

## Frontend changes are not deployed by git

A commit, push, local `bun run build`, or browser refresh does not update the
live dashboard. The running image and container must be rebuilt and recreated
before the embedded frontend changes are visible.

For any frontend change, distinguish these outcomes explicitly:

1. **Source complete:** checks pass and the change is committed/pushed, but the
   live service is unchanged.
2. **Deployment complete:** a new image was built, Compose recreated the
   service, health checks pass, and the tailnet endpoint serves the new bundle.

Never report a frontend change as complete if deployment was part of the
request or clearly expected but only the source was updated. If deployment is
not approved or this is not the intended host, say that the live UI remains on
the previous image.

## Development checks

Use the repository toolchains:

```bash
mise run install
mise run generate
mise run check
mise run test
```

For a frontend-only iteration, the equivalent focused commands are:

```bash
cd frontend
bun run check
bun run test
bun run build
bun run test:production
```

Run `git diff --check` and inspect scoped `git status` before committing. Do not
commit generated `dist` assets; the Docker build regenerates them.

## Commit history

- Every commit subject MUST use Conventional Commits syntax:
  `<type>(optional-scope): <imperative summary>`.
- Allowed types are `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `build`,
  `ci`, `chore`, `revert`, and `style`.
- Use a scope when it materially identifies the affected capability, such as
  `dashboard`, `maintenance`, or `execution`.
- Keep commits logically atomic. Before committing, inspect adjacent local
  commits and squash fixups or iterative follow-ups that belong to one change.
- Never leave bare-prose, `WIP`, `fixup!`, or temporary commit subjects in
  shared history.

## Go style

- Format Go source with `mise run format:go`; `mise run check` enforces gofumpt.
- Follow the [Google Go style guide](https://google.github.io/styleguide/go/),
  including its normative style decisions, unless repository-specific guidance
  is more restrictive.
- Give every package one package comment and every top-level exported name a
  complete doc comment. The standard Go check enables `revive` to enforce these
  contracts.
- Use short, consistent receiver names, normally one or two letters derived from
  the receiver type.
- Handle returned errors explicitly. Discard an error only when failure cannot
  affect behavior, and add an adjacent comment explaining why that is safe.
- Prefer keyed fields for non-trivial struct literals and an options or input
  struct when a helper would otherwise need a long positional parameter list.
- In tests, derive contexts from `t.Context()`, make failures identify the
  operation, input, actual value, and expected value as applicable, and use
  type-appropriate comparisons instead of `reflect.DeepEqual`.

## Deployment boundary

This repository owns application source, tests, and the image build. It does
not own a live deployment. On the Hermes host, deployment is driven by the
Compose configuration and runbook in the `clwsgruk/workspace` repository.

Do not add host credentials, runtime state, TSDProxy configuration, or a
host-specific Compose file here. Build the image locally with:

```bash
docker build -t snapcrafters-monitor:local .
```

Keep `SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=false` unless write actions were
separately and explicitly approved.

## Refresh semantics

- The dashboard browser polls `/api/v1/dashboard` every minute. UI labels such
  as “Last refresh” and “Next refresh” refer to that client polling cycle.
- `collected_at` and the status-bar snapshot age refer to the latest monitor
  observation.
- The backend scheduler normally runs hourly. Do not present the browser poll
  countdown as the next backend collection time.

## Completion evidence

Before a source handoff, report the checks, commit, and push result. If a live
deployment was also requested, follow the external Hermes runbook and report
image/container recreation, health, and evidence that the new asset is served.
Inspect scoped `git status` and confirm no runtime state, generated artifacts,
credentials, or logs were added.
