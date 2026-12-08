---
name: trace-snapforge-operation
description: Investigate why Snapforge classified, retried, repaired or skipped a finding. Trace a GitHub run URL, dashboard finding, operation ID or request ID through worker execution, publication and the dashboard using read-only evidence.
---

# Trace a Snapforge operation

Pin the investigation to one signed `data` commit. For a monitor run, use **Verified data revision** from its report. For a dashboard report, use the displayed revision or the `data_sha` from `GET /api/v1/dashboard` and record its `trusted` and `stale` flags. If a later checkpoint is the only one available, identify it as such. For direct GitHub reads, resolve the SHA once and check its signature and publisher identity. Cite any trust or access gap. [Publisher identity checks](../../../docs/data-branch.md#atomic-git-data-api-writes)

## Find the operation

- **Controller run URL.** Open the specific Snapforge run and attempt. For a monitor, the report and archived scan explain the finding's classification. Look for its reservation in `runs/<run>/plan.json`. Attribute a deferral to the finding only if a record names it. The plan also reports aggregate counts.
- **Upstream run URL or dashboard finding.** Match the target repository, run ID, attempt and head SHA where recorded against the assessment and archived observation. Follow its finding ID to the related operations. Label a legacy assessment's historical attempt unknown when only the latest observation survives. Count distinct upstream attempts separately from repeated scans and agent format retries. [Classifier evidence](../../../docs/classifier-analytics.md)
- **Operation or request ID.** Read the operation record. With the pinned commit available locally, `git show "$data_sha:operations/$operation_id/state.json" | jq '.operation | {owner, subject, phases, receipts}'` locates the controller and any effects. For a request, find its `request_id` in the pinned dashboard operations or audit entries, then follow the recorded operation and any reserved child. [Action history](../../../docs/action-history.md)

To read an archived observation, open `runs/<run>/attempts/<n>/scan/envelope.json` at the pinned SHA and find the repository in `scan_result.repositories`. Hash its exact `repository` string with SHA-256, without a trailing newline. The adjacent `observations.zip` stores the member at `repositories/<lowercase hex hash>.json`. Check the member bytes against the envelope entry's `digest` and inspect its coverage.

## Follow the outcome

1. Use the recorded assessment, diagnosis and plan to explain the route. Inspect the owning Actions attempt and relevant job for what the worker actually ran. For example, `gh run view "$run_id" --repo "$repository" --attempt "$attempt"` selects the recorded attempt.
2. At the pinned SHA, follow the operation's phases, event IDs and effect receipts. For a published worker result, read the result receipt under the **producing** run and attempt, then open its `events/<event_id>.json`. Check acceptance, outcome and reason. For an agent invocation, follow its event and public evidence member to the recorded result or format retry. [Record paths](../../../docs/data-branch.md#records)
3. For a target action, identify the effect confirmed by its receipt and any subsequent observation. A successful rerun request confirms that GitHub accepted the request. The next attempt has its own status. For a dashboard discrepancy, compare the reported screen with `GET /api/v1/dashboard?revision=<sha>` and identify the source of each status label.

Answer with the cause and a short chronological trace. Link the exact Actions attempts and SHA-pinned records supporting each conclusion. Say what the operator saw only when the view or supplied capture establishes it. Mark missing receipts, provisional outcomes and unavailable evidence explicitly. Use published, redacted evidence and keep the investigation read-only.
