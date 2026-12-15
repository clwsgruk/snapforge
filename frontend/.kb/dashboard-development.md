# Preface

Use the [view map](../../docs/dashboard-design.md) to locate dashboard code and shared components.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Feature ownership

Start in `src/views/<feature>/` with local components, hooks and helpers. Share
after a second feature consumes them. Use kebab-case, colocated `*.test.ts` or `*.test.tsx`,
`@monitor/*` across parents and direct imports. Avoid barrels and `__tests__/`.

Aim for 500 lines per file. Follow [shared limits](../../.kb/contributor-workflow.md)
and pass `vp check` without warnings. Keep lint and format settings in
[vite.config.ts](../vite.config.ts), including ai-deslop recommendations and
the Tailwind filename opt-in. Restrict runtime `typeof` to guards in
[json.ts](../src/lib/json.ts). Match `@oxlint/plugins` to Oxlint on Vite+ upgrades.

## §2 - Pragma composition and assets

Use [Pragma](https://github.com/canonical/pragma-web) structured APIs, tokens
and plain CSS. Check official docs and component types before additions or upgrades,
using configured MCP tools when available. Use semantic HTML for gaps. Exclude
Vanilla Framework, Sass, `@canonical/react-components` and compatibility wrappers.

Import `@canonical/styles` once in `src/main.tsx`. Serve Ubuntu Sans and Ubuntu
Sans Mono locally. Use icon props only for `@canonical/ds-assets` SVGs served
under `/icons` and covered by the [production check](../scripts/smoke-production.ts).

## §3 - CSS ownership

Colocate CSS with markup. Reserve `src/styles.css` for layout, shell and shared
styles. Check Pragma variants, composition and tokens first. Scope overrides
under app classes. Avoid global Pragma overrides. For unavoidable internal
selectors or `!important`, document the upstream reason and removal condition.

Keep overview column widths aligned, status last and final dividers on the
accordion. Keep headings close to content and larger gaps after sections.
Count displayed rows and group empty sections. Follow the [view contracts](../../docs/dashboard-design.md#overview).

## §4 - Operation details and navigation

Pair colour with text. Show `Version: ` and eight revision characters in the
expanded sidebar footer. Keep revision notices full width. Show the live
`scan-now` request ID briefly and retain the link to the published scan.

Use the [shared history components](../../docs/dashboard-design.md#history).
Open linked details in a fly-out first. Focus its heading, contain Tab and
restore the exact opener on dismissal, falling back to the results region.
Keep the header fixed, body scrollable and mobile panel full width.
Preserve list, filters, page, revision, row and selected card through Back,
Forward and linked details. Hide the index in full screen. Keep evidence
mounted across modes so expanded tools, prompts and diagnostics stay open.

## §5 - Repair evidence and approval

Lead with outcome, validation and usage. Attribute summaries to rounds.
Expand the latest attempt first. End with one Actions timeline, newest run first.
Compare attempts only within a run and group job links by attempt.

Load evidence on demand by operation, digest and revision. Retry in place.
Group files by iteration and validator logs by command order. Follow copied
rounds through parents, stopping at a fresh retry. Keep unmatched files at
operation level. Link transcripts to the matching session and return focus to
the attempt. Escape and bound logs and patches. Share `PatchDiff` across views
and show expiry on artifact links.

Place the exact staged diff beside approval. Show the submitted request ID
and use the published result for updates. [Operator review](../../docs/dashboard.md#review-or-approve-a-repair)

## §6 - Tests and visual verification

Test view state in components, trust at the Go handler and focus, overflow
and submissions in a browser. Use minimal current HTTP fixtures and follow
[test design](../../.kb/test-design.md).

Run the [UI review skill](../../.agents/skills/review-dashboard-ui/SKILL.md)
for visual journeys, responsive captures and production assets. Compare
deterministic fixtures at affected widths for CSS refactors.
