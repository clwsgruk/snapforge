# Action history

The Audit Log retains append-only events indefinitely for completed service actions
and authenticated operator interventions:

- GitHub comments, workflow reruns, staging pushes and PR creation;
- operator rerun requests, cancellations, remediation approvals/rejections/revisions
  and finding acknowledgements.

Stable keys deduplicate retries. Routine orchestration, including scan requests,
is excluded. Internal `audit_log` records attempted, skipped, failed and dry-run actions
separately for safety and deduplication.

Events identify execution, actor and applicable repository/branch/commit/GitHub URL.
`/api/v1/action-events` is paginated with repository/action/actor/UTC-time filters.
Rows open execution details; external links open GitHub.
