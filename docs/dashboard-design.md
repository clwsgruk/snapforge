# Dashboard design

The compact Pragma shell pairs status colours with text. The footer shows the application
version. **Operations → Collection status** shows the observation and snapshot generation
times. See [time and health semantics](dashboard.md#time-and-health-semantics).

## Operations and review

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
