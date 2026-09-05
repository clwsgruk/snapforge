# Action history

The dashboard Audit Log contains append-only, indefinitely retained events for
completed service actions and authenticated operator interventions:

- GitHub comments, workflow reruns, staging pushes and PR creation;
- operator rerun requests, cancellations, remediation approvals/rejections/revisions
  and finding acknowledgements.

Stable event keys prevent duplicates during durable retries. Routine orchestration,
including scan requests, is excluded. The internal `audit_log` separately retains
attempted, skipped, failed and dry-run records for safety and deduplication.

Each event identifies its execution and actor, with repository, branch, commit and
external URL where applicable. `/api/v1/action-events` supports pagination and
repository/action/actor/UTC-time filters. Selecting a row opens execution details;
external links open GitHub.
