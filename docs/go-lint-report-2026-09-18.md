# Go lint report — 18 September 2026

## Scope and execution

- Source revision: `f4236b57ea717d9b583edb1e7bd9317838f43cb5` on `codex/golangci-autofix`.
- Worktree: `/home/jon/snapforge-golangci-lint`; clean before and after the linter run.
- Tool: golangci-lint 2.13.2, built with Go 1.27.0; repository Go toolchain 1.26.7.
- Configuration: [`.golangci.yml`](../.golangci.yml), with 33 non-deprecated autofix-capable linters plus three additional standard linters (36 total).
- Scope: `./...`, including tests. Uncommitted analytics work in the separate primary worktree was not included.
- Exit status: **1**, because diagnostics were found. Analysis completed without a tool or package-loading error.
- Autofix was explicitly disabled. No Go source, configuration, or remediation changes were made for this report.

```bash
mise exec -- golangci-lint run --fix=false --uniq-by-line=false \
  --output.json.path /tmp/snapforge-lint-report-2026-09-18.json \
  --output.text.path /tmp/snapforge-lint-report-2026-09-18.txt ./...
```

The configuration removes per-linter and repeated-message caps. This run also disables
per-line deduplication, retaining overlapping diagnostics. Normal configured exclusions
and linter defaults remain in effect; this is not an audit of every optional rule.

## Results

**4,422 diagnostics across 172 files and 3,692 distinct source lines.** Of those,
1,668 diagnostics occur in test files and 2,754 in other Go source files.

The earlier 3,692-finding result used the default one-diagnostic-per-line output.
This run exposes 730 additional diagnostics on those same lines, rather than a
growth in the underlying source backlog. Counts are rule reports, not distinct bugs.

| Linter | Diagnostics | Files | What it reports |
| --- | ---: | ---: | --- |
| `wsl_v5` | 2,981 | 170 | Blank-line placement between statements. |
| `nlreturn` | 589 | 116 | Blank lines before return (564), continue (18), and break (7). |
| `noinlineerr` | 538 | 112 | Inline error declarations in if statements. |
| `err113` | 235 | 72 | Errors constructed dynamically instead of using wrapped sentinel errors. |
| `modernize` | 26 | 17 | Modern Go idioms and four ineffective omitempty tags. |
| `sloglint` | 17 | 8 | Discard logging implemented with a handler instead of slog.DiscardHandler. |
| `perfsprint` | 10 | 10 | Formatting calls with simpler alternatives; no performance measurement performed. |
| `intrange` | 9 | 5 | Counted loops eligible for integer range syntax. |
| `canonicalheader` | 7 | 4 | Noncanonical capitalization of X-CSRF-Token. |
| `tagalign` | 5 | 1 | Struct-tag column alignment. |
| `gocritic` | 3 | 3 | Two if/else chains and one append assignment. |
| `errorlint` | 1 | 1 | An error formatted with %v rather than wrapped. |
| `usestdlibvars` | 1 | 1 | Literal GET instead of http.MethodGet. |

Whitespace, branch spacing, inline error style, and tag alignment account for
**4,113 diagnostics (93.0%)**. These counts chiefly describe disagreement with the
new style policy; they are not evidence of 4,113 behavioral defects.

No diagnostics were emitted by 23 enabled linters, including `errcheck`, `govet`,
`ineffassign`, `revive`, `staticcheck`, and `unused`. This does not establish that the
code is defect-free. Linters such as `goheader` and `importas` also depend on project
policy settings; no header template or alias policy was added.

## Findings that merit semantic attention

### Error identity during validation cleanup

At [`internal/features/validation/validator.go:67`](../internal/features/validation/validator.go#L67),
`errorlint` flags the validation error formatted with `%v`. The same expression wraps
the cleanup error with `%w`. When both failures occur, the validation error is present
in the message but is not retained in the error chain for `errors.Is` or `errors.As`.
The adjacent comment explicitly says cleanup failure is operational, even after a
validation failure. That makes the intended error contract relevant; the diagnostic
alone does not establish that the current choice is a bug.

### Four ineffective JSON omission tags

`modernize` flags `omitempty` on four `time.Time` fields:

- [`internal/artifact/store.go:36`](../internal/artifact/store.go#L36): `Record.ExpiresAt`.
- [`internal/harness/model.go:33`](../internal/harness/model.go#L33): `Finding.ResolvedAt`.
- [`internal/harness/model.go:97`](../internal/harness/model.go#L97): `ActionItem.ExpiresAt`.
- [`internal/harness/model.go:98`](../internal/harness/model.go#L98): `ActionItem.DecidedAt`.

The tags do not omit zero-valued struct fields under the current JSON encoding behavior.
This is a potential mismatch between apparent intent and serialized output. Changing
which fields are emitted would be an API behavior change; no change was made or tested.

### Append assignment

At [`internal/httpserver/execution_artifacts.go:114`](../internal/httpserver/execution_artifacts.go#L114),
`gocritic` reports an append of `direct` whose result is assigned to `response.Artifacts`.
Inspection shows that `direct` is a local slice assembled immediately beforehand.
The lint report identifies a potentially confusing slice pattern; it does not
demonstrate lost data or an aliasing defect.

### Error construction policy

All 235 `err113` findings concern dynamic error construction across 72 files.
For example, [`cmd/snapforge/agent_configuration.go:23`](../cmd/snapforge/agent_configuration.go#L23)
constructs an error containing the missing profile name, and
[`cmd/snapforge/config.go:203`](../cmd/snapforge/config.go#L203) constructs a validation error.
These findings express a sentinel-error policy; they are not unchecked-error findings.

## Style and modernization detail

- `wsl_v5` dominates with 2,981 reports across 170 files. Common cases include spacing before assignments (961), invalid adjacent statements before `if` (707), and spacing before returns after multiple lines (449).
- `noinlineerr` flags 538 uses of inline error declarations across 112 files, including common `if err := ...; err != nil` patterns. This is an opinionated style policy.
- Nine counted loops are reported by both `intrange` and `modernize`; they are the same nine locations.
- The other `modernize` reports concern sequence iteration (four), typed error matching (four), map copying (one), string splitting (one), maximum selection (one), backward slice iteration (one), and wait-group goroutine creation (one), plus the four JSON fields above.
- All 17 `sloglint` reports suggest `slog.DiscardHandler` in eight files.
- All seven `canonicalheader` reports concern the spelling `X-CSRF-Token` in four HTTP server files. The suggested canonical form is `X-Csrf-Token`; these are not seven demonstrated CSRF vulnerabilities.
- All five `tagalign` reports are in `internal/features/collection/inventory.go`.
- Ten `perfsprint` reports concern error construction (four), string concatenation (three), integer conversion (two), and hexadecimal formatting (one). Their runtime impact has not been measured.

## Where findings are concentrated

Counts include test files and overlapping diagnostics; larger areas naturally have more
opportunities for findings. These are absolute counts, not defect-density rankings.

| Area | Diagnostics |
| --- | ---: |
| `internal/features/maintenance` | 821 |
| `internal/state` | 565 |
| `internal/httpserver` | 425 |
| `internal/runner` | 338 |
| `internal/features/validation` | 303 |
| `internal/features/collection` | 302 |
| `internal/agent` | 269 |
| `cmd/snapforge` | 251 |
| `internal/execution` | 221 |
| `internal/features/remediation` | 207 |
| `internal/features/configuration` | 160 |
| `internal/artifact` | 142 |
| `internal/features/dashboard` | 93 |
| `internal/features/triage` | 73 |
| `internal/features/notification` | 70 |
| `internal/architecture` | 55 |
| `internal/github` | 54 |
| `internal/features/recovery` | 52 |
| `internal/telemetry` | 16 |
| `internal/harness` | 3 |
| `internal/snapshot` | 2 |

| File | Diagnostics |
| --- | ---: |
| [`internal/httpserver/execution_artifacts.go`](../internal/httpserver/execution_artifacts.go) | 124 |
| [`internal/runner/server.go`](../internal/runner/server.go) | 122 |
| [`internal/features/maintenance/workflows.go`](../internal/features/maintenance/workflows.go) | 115 |
| [`internal/features/maintenance/remediation_workflow.go`](../internal/features/maintenance/remediation_workflow.go) | 113 |
| [`internal/httpserver/server.go`](../internal/httpserver/server.go) | 106 |
| [`internal/httpserver/server_test.go`](../internal/httpserver/server_test.go) | 93 |
| [`internal/features/maintenance/service.go`](../internal/features/maintenance/service.go) | 92 |
| [`internal/state/store.go`](../internal/state/store.go) | 92 |
| [`internal/state/action_items.go`](../internal/state/action_items.go) | 89 |
| [`internal/features/remediation/stager.go`](../internal/features/remediation/stager.go) | 88 |

## Evidence and verification

The full JSON and text diagnostics were written to the `/tmp` paths in the command
above and are deliberately outside Git. Those local files are temporary artifacts;
the command reproduces the report against the recorded source revision and toolchain.

The per-linter and area totals both sum to 4,422. Git status remained clean after the
linter run. Only this report and its documentation index entry were subsequently added.
No fixes, suppressions, linter setting changes, or remediation tasks were applied.
Tests and builds were not rerun for this documentation-only report; the preceding
configuration change had passed its build and test checks.
