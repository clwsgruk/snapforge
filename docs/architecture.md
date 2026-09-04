# Architecture

Snapcrafters Monitor is organised feature-first and layer-second. The backend is Go and the frontend is TypeScript/React, so each side expresses the same boundaries with its native module system.

## Guiding principle

Couple along the axis of change. A collection change should be concentrated in the collection package; a dashboard change should be concentrated in the dashboard view. Transport, persistence, and framework concepts are supporting details, not the top-level map of the product.

Feature colocation also makes the relevant context discoverable from one directory listing. A feature should be understandable and mostly deletable from its directory.

## Go translation

Go packages—not individual files—are the encapsulation boundary. There is no `mod.rs` or barrel-file equivalent. Every exported identifier in a package is already part of that package's surface, while lowercase identifiers remain private across all files in the directory.

The service follows the Go project's recommended command layout:

```text
cmd/snapcrafters-monitor/     executable wiring and Cobra commands
internal/
  features/                   user-visible and operational capabilities
  <capability>/               shared adapters and models with 2+ consumers
  httpserver/                 cross-cutting HTTP transport and embedded UI
```

Keeping implementation packages below `internal/` prevents other Go modules from depending on APIs that belong only to this service.

### Feature packages

Backend behaviour lives in `internal/features/<name>/`:

```text
internal/features/
  collection/      Tokenator inventory and GitHub observation collection
  dashboard/       dashboard read model
  maintenance/     DBOS scheduling and repository-scoped orchestration
  notification/    participation-aware GitHub FYI notifications
  recovery/        guarded failed-job reruns
  remediation/     agent changes, fork staging, and approved PR submission
  triage/          per-file deterministic and agent classifiers
  validation/      per-file build and test validators
```

Files divide a package by cohesive responsibility. They do not create artificial `service`, `repository`, or `handler` subpackages. Classifiers, remediators, and validators each implement a narrow interface, live one implementation per file, and are assembled by an explicit registry.

Use a subpackage only when it represents a real, separately imported boundary. Do not create a directory merely to reduce a file's line count.

### Shared packages

Start code in its feature. Lift it to `internal/<capability>/` only after a concrete second feature needs it.

Current shared packages have multiple consumers or are process-level adapters:

- `harness`: findings, immutable classifications, proposals, and dashboard decisions;
- `execution`: the embedded DBOS SQLite runtime and dashboard projection;
- `agent`: provider-neutral agent profiles and the rootless Podman adapter;
- `artifact`: bounded content-addressed storage outside the workflow journal;
- `command`: cancellable subprocess execution shared by host-side adapters;
- `diagnostic`: bounded diagnostic output shared across process boundaries;
- `failure`: normalized execution failures used by the runtime and dashboard;
- `workflow`: canonical workflow roles shared by collection and triage;
- `runner`: the local Unix-socket isolation boundary used by agent and validation clients;
- `snapshot`: legacy observation compatibility used by collection, dashboard, and state;
- `github`: the GitHub client used by collection, notification, and recovery;
- `state`: transactional SQLite persistence for application records and the decision outbox;
- `telemetry`: process metrics shared by the GitHub and HTTP adapters and the command wiring;
- `httpserver`: route registration, HTTP middleware, and embedded frontend delivery;
- `jsonfile`: strict, atomic JSON persistence used by isolated process adapters;
- `codex`: the Codex-specific agent adapter.

Do not introduce `domain`, `application`, `infrastructure`, `platform`, `api`, `types`, `common`, `util`, or `helpers` buckets. Those names hide ownership and recreate a horizontal architecture.

### Dependencies

Dependencies normally point from features toward shared capabilities. The
explicit orchestration and process-edge exceptions are:

- `maintenance` orchestrates collection, triage, recovery, notification, remediation, and validation;
- `httpserver` adapts dashboard reads and authenticated maintenance controls to HTTP.

The architecture test records these cross-feature edges. Add a new edge deliberately, and prefer extracting a narrow shared capability if dependencies become bidirectional. Go's compiler rejects import cycles, but an acyclic graph can still contain the wrong ownership.

Interfaces belong in the consuming package and describe only the behaviour it needs. Concrete adapters satisfy them implicitly. This keeps features independent of adapter types and follows Go's small-interface convention.

### Go naming

- Package names are short, lowercase, single words without underscores or mixed capitals.
- The package name supplies context: use `github.Client`, not `github.GitHubClient`, and `snapshot.Action`, not `snapshot.SnapshotAction`.
- Filenames are lowercase and may use underscores for multiword test or concern names, such as `service_test.go` and `inventory_state.go`.
- Avoid package names that collide with commonly imported standard packages. The HTTP adapter is `httpserver`, not `http`.
- Keep the command's `main.go` limited to process entry. Cobra construction and command families live in sibling files in the same `main` package.
- Use short, consistent method receiver names, normally one or two letters derived from the receiver type.
- Give every package one package comment and every top-level exported identifier a complete doc comment. Interface documentation must describe behavior, edge cases, and expected errors.

### Go readability and errors

- Follow the Google Go style guide and its normative style decisions for matters not made more restrictive here.
- Handle returned errors deliberately. An ignored error requires an adjacent explanation showing why it cannot affect behavior or persisted results.
- Use keyed fields for non-trivial struct literals. Replace long, homogeneous positional parameter lists with a named input or options struct.
- Keep the normal path visible with early error returns, and add context only when it tells the caller which operation failed.

## Frontend translation

Frontend route/page features live under `frontend/src/views/<feature>/`. Application composition, shared polling, and the small History API adapter live at the application boundary:

```text
frontend/src/
  app/                 shell, routing, and shared dashboard polling
  components/          shell components used by every route
  lib/                 dashboard/execution API models used by 2+ views
  views/dashboard/
    dashboard-page.tsx
    dashboard-page.test.tsx
    dashboard.css
    components/
  views/workflows/     DBOS execution list and safe step drill-down
  views/configuration/ effective harness, agent, and Tokenator settings
  visual/              Playwright-backed design review of key routes
  main.tsx            application composition only
  styles.css          shared shell and Pragma token-based application styles
```

All TypeScript filenames use kebab-case. Tests are colocated as `*.test.ts` or `*.test.tsx`; do not create `__tests__/`. Components, hooks, styles, and non-UI feature logic stay with their owning feature and use `components/`, `hooks/`, and `lib/` only when those concerns exist.

Feature code uses the `@monitor/*` alias. Relative sibling imports are allowed by the Prism-derived lint policy; relative parent imports are not. Prefer explicit module imports and do not add barrel `index.ts` files merely to shorten paths.

Move frontend code to `src/lib/` only when a concrete second feature needs it. Use Pragma packages directly rather than adding a local design-system compatibility layer.

## Size tiers

Structure follows actual complexity:

1. Small: one file or a few colocated files, usually below 150 lines.
2. Medium: several responsibilities or roughly 150–500 lines; split into named files in one package/feature directory.
3. Large: several surfaces or more than 500 lines; use cohesive files and, only for a real import boundary, a subpackage or nested high-cohesion frontend module.

Production Go files are guarded at 500 lines. The frontend inherits Prism's oxlint limits of 1,000 lines per file and 400 lines per function, while this repository's structural convention remains the tighter approximately-500-line target.

## Entry points and exports

Go does not need forwarding files. Importers use exported names directly from a feature package, and internal implementation stays lowercase. Avoid re-export aliases whose only purpose is shortening an import path.

The frontend's `main.tsx` mounts the application shell. The shell selects a page from the current History API location; business logic remains in pages, hooks, and feature libraries. Do not add one-export barrels.

## Tests

- Go tests live beside the source as `*_test.go` in the same package unless an external-package test is specifically needed to validate the public API.
- TypeScript tests live beside the source as `*.test.ts` or `*.test.tsx`.
- Fixture suites may use the repository-level `fixtures/` directory when several feature tests share durable JSON examples.
- Architecture tests live in `internal/architecture/` because they inspect package relationships across the service.
- Go tests use `t.Context()` as their base context. Failure messages identify the operation and include inputs, actual values, and expected values when those details aid diagnosis.
- Prefer type-specific equality such as `slices.Equal`, or a deliberately chosen comparison package for complex values; do not use `reflect.DeepEqual`.

## Invariants

- A feature change normally touches its feature directory plus at most one shared capability.
- Removing a feature directory removes most of that feature's behaviour.
- Shared capabilities do not import feature packages; explicit process adapters may compose them.
- Cross-feature imports are explicit, acyclic, and checked against the declared dependency map.
- There are no horizontal layer buckets or junk-drawer packages.
- Production Go files stay at or below 500 lines.
- Frontend files follow the Prism oxlint/oxfmt configuration and use the `@monitor/*` alias across parent-directory boundaries.
- Generated frontend assets remain untracked under `internal/httpserver/dist/`.
- Frontend UI uses Pragma components and design tokens; Vanilla Framework and legacy Canonical React Components are not dependencies.

## References

- [Organizing a Go module](https://go.dev/doc/modules/layout) documents `cmd/`, `internal/`, and server-project conventions.
- [Package names](https://go.dev/blog/package-names) explains short package names, non-repetitive exports, and why `util`, `common`, and catch-all API packages are poor boundaries.
- [Effective Go](https://go.dev/doc/effective_go#names) covers package and identifier naming and small interfaces.
- [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments#interfaces) recommends defining interfaces in the package that consumes them.
- [Vertical Slice Architecture](https://www.jimmybogard.com/vertical-slice-architecture/) is the source of the axis-of-change framing.
