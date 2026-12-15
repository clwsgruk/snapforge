---
name: trace-snapforge-operation
description: Investigate why Snapforge classified, retried, repaired or skipped a finding. Trace a GitHub run, dashboard finding, operation or request through execution and publication using read-only evidence.
---

# Trace a Snapforge operation

Use published, redacted evidence only. Keep the investigation read-only.
[Pin one revision](../../../docs/action-history.md) and record trust and freshness.
For direct GitHub reads, resolve the SHA once and verify the [publisher and signature](../../../docs/data-branch.md#atomic-git-data-api-writes).
Identify later checkpoints and any trust or access gaps.

## Find the operation

| Starting point | Match |
| --- | --- |
| Controller run | Exact run and attempt, report, archived scan and `runs/<run>/plan.json`. Attribute a deferral only if a record names the finding. |
| Upstream run or finding | Repository, run ID, attempt and head SHA against the archived assessment. Follow the finding ID. Mark missing historical attempts unknown. Count distinct attempts separately from scans and format retries. |
| Request ID | Match `request_id` in dashboard operations or audit entries. Follow the accepted intent to its child. |

With the pinned commit available locally, inspect the operation and owning attempt.

```sh
git show "$data_sha:operations/$operation_id/state.json" | jq '.operation | {owner, subject, phases, receipts}'
gh run view "$run_id" --repo "$repository" --attempt "$attempt"
```

For archived evidence, [verify the repository member](../../../docs/data-branch.md#records)
and check coverage before interpreting [classifier evidence](../../../docs/classifier-analytics.md).

## Follow the outcome

1. Compare assessment, diagnosis and plan with the owning Actions job.
2. Follow phase and event IDs to the receipt under the **producing** run and attempt.
   Check `events/<event_id>.json` for acceptance and reason. Match agent invocations
   by event and evidence member, including retries.
3. Identify the exact effect from the receipt and any later observation.
   For a dashboard discrepancy, compare each label with `GET /api/v1/dashboard?revision=<sha>`.

Give the cause and a short chronology. Link exact attempts and SHA-pinned records.
Flag missing receipts, provisional outcomes and unavailable evidence.
Describe what the operator saw only when the view or capture establishes it.
