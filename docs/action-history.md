# Action history

The Audit Log is an operator-facing history of completed, meaningful actions.
It is distinct from the internal `audit_log`, which retains attempted, skipped,
failed, and dry-run records for safety checks and deduplication.

Action history starts when the `action_events` table is introduced; legacy
audit records are not projected into it. Events are append-only, retained
indefinitely, and use a stable event key so durable workflow retries do not
produce duplicate rows.

The history includes successful GitHub effects performed by Snapforge:

- comments;
- GitHub workflow reruns;
- staging branch pushes; and
- pull-request creation.

It also includes authenticated operator interventions:

- rerun requests and run cancellations;
- remediation approvals, rejections, and revision requests; and
- finding acknowledgements.

Routine orchestration, including scan requests, is intentionally excluded.
Every event identifies its durable execution and actor. Repository, branch,
commit, and external URL fields are included when the action provides them.
The dashboard reads the stream through the paginated `/api/v1/action-events`
endpoint and filters by repository, action, actor, or UTC time range. Selecting
a row opens the associated execution detail; explicit external links navigate
to GitHub without opening the execution.
