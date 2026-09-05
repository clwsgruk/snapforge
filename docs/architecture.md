# Architecture

Backend capabilities are Go packages under `internal/features/`; frontend pages
are React/TypeScript features under `frontend/src/views/`. Transport, persistence
and framework code support those boundaries rather than defining horizontal layers.

## Layout

```text
cmd/snapcrafters-monitor/   process wiring and Cobra commands
internal/
  features/
    collection/            inventory and GitHub observations
    configuration/         settings baseline, overrides and policy
    dashboard/             dashboard read model
    maintenance/           DBOS scheduling and orchestration
    notification/          participation-aware FYI comments
    recovery/              guarded reruns and Pages checks
    remediation/           agent repair, staging and PR submission
    triage/                deterministic and agent classification
    validation/            workflow, architecture, build and desktop checks
  <capability>/            shared models/adapters with concrete consumers
  httpserver/              HTTP routes, middleware and embedded UI
frontend/src/
  app/                     shell, routing and shared polling
  components/              shared shell components
  lib/                     API models used by multiple views
  views/<feature>/         page, tests, styles and feature-local components
  visual/                  Playwright design review
  main.tsx                 application composition
  styles.css               shared shell and Pragma styles
```

Go packages are the encapsulation boundary; files divide cohesive responsibilities.
Classifiers, remediators and validators have narrow interfaces, one implementation
per file, and explicit registries. Subpackages require a separately imported domain
boundary, not just a long file. No forwarding files or re-export aliases are needed.

## Ownership and dependencies

- Start code in its feature. Extract `internal/<capability>` or frontend `src/lib/`
  only when a concrete second consumer needs it; process-level adapters are explicit.
- Interfaces belong to the consumer and describe only the behaviour it needs.
- `maintenance` orchestrates collection, triage, recovery, notification, remediation
  and validation. `httpserver` adapts dashboard reads and maintenance controls.
- Shared capabilities do not import features, except explicit process adapters.
  Cross-feature edges are acyclic and declared in
  [architecture tests](../internal/architecture/dependencies_test.go).
- Avoid horizontal `domain`, `application`, `infrastructure`, `api`, `types`,
  `common`, `util` or `helpers` packages. Ownership should be clear from the name.

## Go conventions

- Short lowercase package names; lowercase filenames with underscores where useful.
  Let the package supply context: `github.Client`, not `github.GitHubClient`.
- Keep `main.go` to process entry; command families are sibling files.
- Use consistent one- or two-letter receiver names. Document packages and exported
  identifiers, including interface behaviour, edge cases and errors.
- Follow the Google Go style guide. Handle every returned error; explain deliberate
  best-effort handling next to the call. Prefer early returns and useful error context.
- Use keyed non-trivial struct literals and named inputs for long parameter lists.
- Production files are at most 500 lines. Split by responsibility within the package;
  do not introduce artificial `service`, `repository` or `handler` subpackages.

## Frontend conventions

- Kebab-case filenames; colocated `*.test.ts` / `*.test.tsx`, not `__tests__/`.
- Keep components, hooks, styles and logic in the owning view. Use feature-local
  `components/`, `hooks/` and `lib/` only where needed.
- Use `@monitor/*` across parent-directory boundaries. Relative sibling imports are
  allowed; relative parent imports and convenience barrel files are not.
- The shell selects pages through the History API; business logic stays in features.
- Use Pragma components/tokens directly, without a local compatibility layer.
- Target roughly 500 lines per file. Oxlint enforces 1,000 per file and 400 per
  function; formatting and lint rules come from the repository's Prism configuration.

## Tests and generated assets

Go tests are colocated as `*_test.go`, normally in the same package. Use
`t.Context()` and failure messages that identify the operation and relevant
input/expected/actual values. Prefer typed equality such as `slices.Equal`;
do not use `reflect.DeepEqual`. Shared JSON fixtures belong in `fixtures/`;
cross-package checks belong in `internal/architecture/`.

The release binary embeds `internal/httpserver/dist/`; it does not serve frontend
source. Builds generate those assets, which remain untracked. See the
[development commands](../README.md#development) and [dashboard design](dashboard-design.md).

Go references: [module layout](https://go.dev/doc/modules/layout),
[package names](https://go.dev/blog/package-names),
[consumer-owned interfaces](https://go.dev/wiki/CodeReviewComments#interfaces).
