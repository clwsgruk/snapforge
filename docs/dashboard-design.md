# Dashboard design

Use Pragma components and tokens with the compact Canonical application shell.
Keep headings, links and status labels readable against the working surface.
Use locally served Ubuntu Sans and Ubuntu Sans Mono. Show a text label with
status colour, and keep the revision and three separate clocks in the footer.
See [time and health semantics](dashboard.md#time-and-health-semantics).

## Operations and review

Keep the outcome, reason, repository and owning Actions attempt visible above
evidence. Expand the latest repair round and keep earlier diagnostics accessible.
Use the same data in the fly-out and expanded operation. Move keyboard focus into
the detail and restore it on close. Expanded routes omit the index.

Render durable patches and logs as plain text in a bounded scroll area.
Retained Actions artifact links continue to show their expiry. Put the exact
staged comparison and approval together in the review journey. Show the
submitted request ID and update the result from the published snapshot. For the
operator walkthrough, see [dashboard operations](dashboard.md#operations-interface).

## Styling and verification

Follow the [frontend rules](../frontend/AGENTS.md) for CSS ownership and Pragma
composition. The Bun patch for `@canonical/react-ds-app@0.37.0` filters
navigation-only DOM props and removes a React special-key read.

Use the [dashboard review skill](../.agents/skills/review-dashboard-ui/SKILL.md)
to check desktop and mobile history, review and evidence states. File captures
outside version control.
