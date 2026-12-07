# Dashboard design

The compact Pragma shell pairs status colours with text. The expanded sidebar shows the first
eight characters of the application version to the left of its collapse button.

## Operations and review

The Operations page opens with status tabs followed by the filtered table.
Opening an operation shows its outcome, reason, repository and owning Actions
attempt above the latest repair round. The fly-out and expanded route show the
same evidence. Earlier rounds remain available for comparison.

An operator can read a patch and its logs, inspect the exact staged comparison
and approve the proposal. The submitted request ID connects that decision to
the published result. See [dashboard operations](dashboard.md#operations-interface).

## Styling and verification

For Pragma composition, CSS ownership and accessible interaction, see
[dashboard development](../frontend/.kb/dashboard-development.md). The
[dashboard review skill](../.agents/skills/review-dashboard-ui/SKILL.md) walks
through the operator journeys and responsive fixtures.
