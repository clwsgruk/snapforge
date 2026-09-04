---
name: inspect-staging-execution
description: Diagnose a Snapforge staging execution from its dashboard URL or DBOS execution ID by collecting the API-visible execution graph, artifacts, runtime identity, and optional matching service logs. Use for confusing statuses, timestamps, parent-child relationships, missing actions or artifacts, apparent concurrency, rerun behavior, and distinguishing application errors from expected workflow outcomes. Do not use to mutate, rerun, cancel, approve, or deploy.
---

# Inspect Staging Execution

Start with the read-only collector from the repository root:

```bash
./.agents/skills/inspect-staging-execution/scripts/collect.py '<execution URL or ID>'
```

The JSON report includes the target, its reachable parent/child graph, status and kind counts, artifact metadata, GitHub run metadata, parent-binding mismatches, health, and the running image revision. Add `--include-logs` only when the API evidence does not explain the behavior; this adds at most 200 service-log lines matching an execution ID in the collected graph. Run `--help` for bounds and connection overrides.

Interpret the evidence in this order:

1. Establish the target's own `created_at`, `started_at`, `completed_at`, `updated_at`, status, outcome, and error. Do not infer concurrency from a relative “Updated” label.
2. Follow persisted `parent_id` values and step `child_execution_id` values. A reused stable DBOS ID may be returned to a newer caller while retaining its original parent. Treat a reported parent-binding mismatch as reuse/deduplication evidence, not as proof that the child belongs to both trees.
3. Separate orchestration failures from domain outcomes. GitHub job failures, blocked classifications, exhausted rerun policy, and deliberately suppressed FYI comments can be successful application behavior. Panics, persistence failures, missing projections, broken invariants, and unexplained internal errors are application failures.
4. Correlate artifact metadata and agent disposition before concluding that a patch disappeared. A generated patch, a staged branch, an approval item, and a submitted PR are distinct states.
5. Use the embedded `github_run` record and source URL first. Query GitHub read-only only when current external run state is needed to resolve a contradiction.

If a dashboard claim and API evidence disagree, inspect the projection code and focused tests before proposing a fix. Use remote SQLite or filesystem inspection only as a last resort, keep it read-only, and never copy `monitor.db` into the repository. Never call POST endpoints, modify the database, approve an action, or run Docker mutation commands under this skill.

Report a concise timeline, the causal explanation, whether the behavior is an application defect, a UI/projection defect, an expected domain outcome, or still unproven, and the evidence supporting that classification. State any missing evidence explicitly.
