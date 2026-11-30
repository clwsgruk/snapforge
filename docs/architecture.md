# Architecture

Go capabilities live under `internal/features/`; React/TypeScript pages under
`frontend/src/views/`. Transport and persistence support these feature boundaries.

## Layout

```text
cmd/
  snapforge-legacy/        temporary DBOS serve/runner binary, installed as
                           `snapforge` in the Hermes image until DBOS is removed
internal/
  features/
    analytics/             classifier history and coverage reads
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
  ledger/                  data-branch records and publisher (skeleton)
  httpserver/              HTTP routes, middleware and embedded UI
frontend/src/
  app/                     shell, routing and shared polling
  components/              shared shell and presentation components
  lib/                     API models used by multiple views
  views/<feature>/         page, tests, styles and feature-local components
  main.tsx                 application composition
  styles.css               document/application layout and shared additions
frontend/visual/           Playwright design review fixtures
```

Packages encapsulate capabilities; files divide responsibilities. Classifiers,
remediators and validators use narrow interfaces, explicit registries and one
implementation per file. Triage rules report matches; its resolver owns authority,
review and recovery agreement. Collection preserves evidence provenance, with maintenance
adapting observations into triage inputs. Subpackages require a separately imported domain boundary.

## Ownership and dependencies

- Keep code feature-local until a concrete second consumer needs a shared package.
  Process-level adapters are explicit exceptions.
- Interfaces belong to the consumer and describe only the behaviour it needs.
- `maintenance` orchestrates collection, triage, recovery, notification, remediation
  and validation. `httpserver` adapts dashboard reads and maintenance controls.
- Shared capabilities do not import features; the HTTP adapter is the explicit
  exception. GitHub, HTTP, runner and data-branch ledger adapters are exempt
  from consumer counts. Cross-feature edges are acyclic and declared in
  [architecture tests](../internal/architecture/dependencies_test.go).
- GitHub Actions pipeline packages must not link `internal/execution`,
  `internal/state`, `internal/runner`, `internal/features/maintenance`, DBOS or
  SQLite, including from their tests. The architecture tests check their
  `go list -deps -test` closure.
- No horizontal `domain`, `application`, `infrastructure`, `api`, `types`, `common`,
  `util`, `utils`, `platform`, `presentation` or `helpers` packages, forwarding files
  or re-export aliases.

## Go conventions

- Follow the Google Go style guide: lowercase package/file names, consistent short
  receivers, documented exports and contextual errors. Explain ignored errors inline.
- Avoid redundant names: `github.Client`, not `github.GitHubClient`.
- Keep `main.go` to process entry; command families are sibling files.
- Use keyed non-trivial struct literals and named inputs for long parameter lists.
- Production files are at most 500 lines; split by responsibility within the package.
  Tests have no enforced line limit; organize them around readable cases and
  lifecycle stories.

## Frontend conventions

- Kebab-case filenames; colocated `*.test.ts` / `*.test.tsx`, not `__tests__/`.
- Keep components, hooks, styles and logic in the owning view.
- Use `@monitor/*` across parent-directory boundaries. Relative sibling imports are
  allowed; relative parent imports and convenience barrel files are not.
- History API routing belongs to the shell; business logic belongs to features.
- Use Pragma components/tokens directly, without a local compatibility layer.
- Target roughly 500 lines per file. Oxlint enforces 1,000 per file and 400 per
  function; formatting and lint rules come from the repository's Prism configuration.
- Separate declaration groups, control-flow blocks, and returns with blank lines.
  Consecutive single-line variable declarations can stay together; multiline
  declarations get breathing room. `frontend/vite.config.ts` enforces this with
  ESLint Stylistic's `padding-line-between-statements` rule loaded through Oxlint.
  From `frontend/` in `workshop shell`, run `bunx vp lint --fix` and `bunx vp fmt`;
  `bun run check` verifies it.

### Frontend style ownership

Styles belong to the component or view that owns their markup. Global styles
provide document/application layout and intentionally shared additions; shell
styles do not select feature internals. Shared presentation components require
two concrete consumers, while specialized charts, timelines, evidence rendering,
and table column layouts remain feature-local.

Use Pragma composition, variants, and tokens before adding custom rules. Passive
status indicators and other presentations without a matching Pragma surface use
semantic HTML and application-owned classes. Avoid blanket component restyling,
selectors coupled to upstream markup, and `!important`. An unavoidable upstream
override is narrowly scoped, owned alongside its consumer, and documents both
the limitation and the condition for removal.

CSS refactors use deterministic fixtures in `frontend/visual/` to compare affected
desktop and mobile layouts, with keyboard focus and overflow checks. Screenshot
capture alone does not prove visual equivalence. Keep review captures and reports
outside git.

## Tests and generated assets

Colocate `*_test.go`, normally in the same package. Use `t.Context()`, descriptive
failures and typed equality, not `reflect.DeepEqual`. Prefer named table cases for
similar inputs and explicit expected results. Keep ordered lifecycle tests as stories.
Use scoped error checks when the error is needed only within that check.
Test parsing, decoding, validation, redaction and other input handling with
[Hegel](https://hegel.dev/) property tests (`hegel.dev/go/hegel`), keeping named
examples only as regressions for specific past findings; Hegel's local example
database (`.hegel/`) is not committed.

Architecture style checks are lexical guardrails: selector spelling is checked
without resolving import aliases or local shadowing. They do not prove full
Google Go style conformance. Shared fixtures belong in
`fixtures/`; cross-package checks in `internal/architecture/`.

The binary embeds untracked build output from `internal/httpserver/dist/`, not
frontend source. See [development commands](../README.md#development).

Go references: [module layout](https://go.dev/doc/modules/layout),
[package names](https://go.dev/blog/package-names),
[consumer-owned interfaces](https://go.dev/wiki/CodeReviewComments#interfaces).
