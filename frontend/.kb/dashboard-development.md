# Preface

Use these rules when changing dashboard views, Pragma components, repair evidence or operator
interactions under `frontend/`.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Feature ownership

Start each feature in `src/views/<feature>/`, with local `components/`, `hooks/` and `lib/` as
needed. Promote code to `src/components/`, `src/hooks/` or `src/lib/` when a second feature
consumes it. Use kebab-case filenames. Colocate `*.test.ts` and `*.test.tsx` with their source
and keep `__tests__/` directories out of the tree. Use explicit `@monitor/*` imports across
parent directories. Avoid barrel files for shortening import paths.

Aim for 500 lines per source file and stay within the configured oxlint limits. `vp check` must
pass without warnings. The Vite config owns the Prism-derived oxfmt and oxlint settings.
It enables the rules exported by `ai-deslop` and keeps the recommended preset's native rules
and options. Files named `*.tailwind.{js,jsx,ts,tsx}` opt in to class-name linting with the
default Tailwind theme. Pragma components use plain CSS. Runtime `typeof` checks belong in
the type guards in `src/lib/json.ts`. When upgrading Vite+, align the `@oxlint/plugins`
override with its Oxlint version.
[Lint configuration](../vite.config.ts) ·
[Repository structural limits](../../.kb/contributor-workflow.md)

## §2 - Pragma composition and assets

Use Pragma (`@canonical/react-ds-*` and `@canonical/styles`) for the compact application shell,
components and tokens. Exclude Vanilla Framework and `@canonical/react-components` classes, Sass
imports and compatibility wrappers. Use structured APIs such as `ApplicationLayout`,
`SideNavigation` and `Card.Header`/`Card.Content`. Use semantic HTML for surfaces Pragma does
not provide. Before adding or upgrading a component, check the current official Pragma
documentation and component types, using the configured MCP tooling when available.
[Canonical Pragma](https://github.com/canonical/pragma)

Import `@canonical/styles` once in `src/main.tsx`. Serve Ubuntu Sans and Ubuntu Sans Mono
locally. Pragma `Icon` and icon-bearing props load SVGs from `/icons`. Use them only when the
build serves the required `@canonical/ds-assets` files and production verification covers those
requests. [Asset copy configuration](../vite.config.ts) ·
[Production smoke test](../scripts/smoke-production.ts)

## §3 - CSS ownership

Colocate styles with the markup they own. Reserve `src/styles.css` for document layout, the
application shell and intentionally shared additions. Keep feature-internal selectors local.
Before adding CSS, check existing patterns, Pragma props, variants, composition and tokens.
Prefer token colours and spacing. Share a coherent component when two concrete consumers need
it.

Scope custom styles under application-owned classes. Avoid global overrides of Pragma classes,
dependencies on internal markup and `!important`. If an upstream limitation requires an internal
selector or `!important`, colocate and narrowly scope the override, and comment its reason and
removal condition. Resolve application-owned cascade conflicts through ownership and
composition.

Use `DashboardTable` and `DashboardTableRow` for tables on the Dashboard overview. They share
column widths and put the status indicator in the final column. Let the section accordion draw
the divider below the final row. Keep headings close to their content and put the larger gap
after each expanded section's divider. Group empty sections in one disclosure.
Use the displayed queue, repair and table rows for counts so a published dismissal or re-enable
can move its section into the group.
The dashboard API projects rerun requests and recorded comment times from successful apply
receipts in the verified revision. Use the confirmed rerun receipt for the historical operation
outcome as well. Keep requested reruns distinct from observed attempts.
Match comments to the exact issue or pull request. [Operator guide](../../docs/dashboard.md#follow-a-workflow-rerun)

Use the shared GitHub link component for GitHub destinations that open a new tab. Validate receipt, repository
and attempt identity when deriving the destination. Keep unavailable destinations as text.

Show a repair once on the overview. Give a visible proposal or retry card precedence over Repair status.
Use the request ID to attach a resumable child to that card and the recorded parent or retry lineage
to retire earlier repairs. Keep unrelated repairs for the same repository separate.

Retire a repair from overview cards when the dashboard API supplies its confirmed
`pull_request_url`. Match the exact PR URL for the evidence link. Use the server's PR
rows so the next observation of the repository can supersede the receipt.

Use the published dismissal’s repair operation ID to clear its cards from Pending decisions and Repair status. Keep the operation accessible in history and show later repairs for the same finding.

Use the same [HistoryTable, HistoryRow and HistoryCell](../src/components/history-table.tsx)
for every history list. Agent Runs, Operations and Audit Log are the reference implementations.
Give each row one named detail button and a muted second line identifying the job, round,
scope or owning operation. Use the shared padding, focus ring, selection, chevron, timestamp
and narrow layout. Use `HistoryToolbar` to keep primary tabs and the collapsible filters
above scrolling history results. Preserve secondary filters across tabs and reset pagination
when a tab or filter changes. Keep secondary links
independently operable. Pass the event ID as the audit row identity and the execution ID as
its detail target.

Use `TablePagination` below paginated lists, including populated lists that fit on one page.
It aligns controls at the bottom right. Use the shared 25-row page size for local lists and API requests.
For server-paged results, supply the available previous and next URLs. For a known result set,
paginate after sorting and filtering, and supply its page count for direct selection.

Agent Runs lists each published session, including classifier format retries. Use the event and member to distinguish invocations with identical content, and fetch session details at the displayed revision. Keep transcript roles and line breaks in order, including quoted role labels in multiline assistant messages. Group adjacent calls by tool and status, and expand their recorded summaries in invocation order.
Expand related sessions and audit events inside their cards. Group job log links by workflow attempt.
Show model, provider and USD cost together, preserving unknown cost on incomplete sessions.
Render structured prompts from their recorded task and schema delimiters. Reserve the validation label for a worker-checked result of the matching purpose.

Analytics counts retained assessments per classifier. Prefer the assessment’s recorded target run.
Label a legacy finding’s latest observed run when it comes from a later observation. Link failed
classifier jobs to their controller runs. [Classifier evidence](../../docs/classifier-analytics.md)

## §4 - Operation details and navigation

Keep headings, links and status labels readable. Pair status colour with text. Show `Version: `
and the first eight version characters in muted text at the lower left of the expanded sidebar.
Lead repair details with the recorded outcome and validation progress. Attribute the saved
agent summary to its round. Show usage and the expanded latest round before earlier rounds.
End the repair overview with one Actions timeline, newest run first. Compare attempt numbers
only within a run. Let historical revision notices span the full content grid.
Use the same data in the fly-out and expanded operation. Omit the index on expanded
routes. Open linked operations in a fly-out first and offer full screen within the detail.
Use [HistoryDetail](../src/components/history-detail.tsx) for history fly-outs. Open its modal
from the row or its primary button, focus the heading, and contain Tab in the panel.
Close, Escape and backdrop dismissal return to the exact opener, with the results region as
fallback. Use the top row for the source and icon controls, put status beside the title, and keep repository and job identifiers on the context line. Align tabs, usage cards and evidence to the same gutter.
Keep a fixed header over a scrollable body and use the full width on phones.
Carry the source list, filters, page, revision and row identity through linked details and
full-screen mode. Keep the same mounted evidence when expanding or collapsing so open tool
calls, prompts and diagnostics retain their state. In transcripts, distinguish recorded messages, tool calls and session results. Show available arguments inline and open call-specific file diffs in place. Preserve browser Back and Forward. Dashboard overview links use the same detail history helpers so closing a fly-out returns focus to its opener and preserves the selected decision card.
The live page header dispatches `scan-now` through the operator API. Show the request ID in a
timed confirmation and keep the matching published scan accessible from the header after it expires.
[Time and health semantics](../../docs/dashboard.md#time-and-health-semantics)

## §5 - Repair evidence and approval

Fetch patches, logs and prompts on demand through the shared evidence reader, keyed by operation,
digest and revision. Offer a retry in place when loading fails. Group published repair files
by the recorded iteration inside its attempt. Resolve copied rounds through the revision's
parent chain and stop at a fresh retry. Open each transcript in the operation's Agent runs tab.
Keep its session identity across display modes and return focus to the originating attempt on
Back. Group each validator's summary and numbered command logs under its result.
Keep unmatched files accessible at operation level. Render logs and patches as escaped text in a bounded scroll area.
Use the shared PatchDiff for unified diff highlighting in attempts and agent transcripts. Show expiry on retained Actions artifact links.
Place the exact staged comparison beside approval. Show the submitted request ID and update the
result from the published snapshot.
[Operator review](../../docs/dashboard.md#review-or-approve-a-repair)

## §6 - Tests and visual verification

Test view state in components and trust decisions at the Go handler. Exercise keyboard focus,
responsive overflow and representative operator submissions in a browser. Use the current HTTP
projection for client fixtures, with just the fields the scenario reads. Retire exclusive
fixtures and mocks with their routes. Apply the shared property-testing rules to parsing,
validation and link handling. [Test design](../../.kb/test-design.md)

From `frontend/`, run `bun run test:visual` for operator journeys and `bun run test:production`
after a build for shipped assets. For layout changes, use `bun run test:design` and inspect the
desktop, tablet and mobile captures. For CSS refactors, compare deterministic `frontend/visual/`
fixtures at the affected widths and check keyboard focus and overflow. Run the shared
[history row journey](../visual/history-detail-journey.ts) on all three lists. Compare the
list, fly-out and expanded detail at 1440, 864 and 390 px. Include a classifier retry, an
expanded tool group and separate events for one operation on a filtered audit page. Keep captures outside the
checkout. [Dashboard review skill](../../.agents/skills/review-dashboard-ui/SKILL.md) ·
[Frontend scripts](../package.json)
