# Preface

Check these boundaries when changing Actions, publication, target writes or dashboard dispatch.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Publication authority

Run trusted source on `main`. Only `snapforge-publisher` advances public `data`.
Check the original run creation time against signed `initialized_at`. Verify the
[producer, artifact, digest and claim](../docs/data-branch.md#trusted-result-handoff).
Commit receipt, audit and projection [atomically](../docs/data-branch.md#atomic-git-data-api-writes).

Publish automatic candidates immediately. Hold new operator controls until the
owning monitor finishes, then recheck them against the current signed head.

## §2 - Credential ownership

Keep repository secrets empty. Isolate keys in their [protected environments](../docs/safety-model.md)
and expose them only to the consuming step or private mount. Select the
[target token](../docs/target-credentials.md) from the signed operation.
Keep provider and target secrets out of the native validation guest.

## §3 - Target writes

Before writing, recheck the committed reservation, binding and live target.
Record a typed skip for absent credentials. Reconcile ambiguous effects before
retrying. [Admission rules](../docs/safety-model.md#target-write-admission)

- Bind reruns to the exact attempt and head. Require a new assessment and claim
  per failed attempt. For cancelled or timed-out runs, also verify the authoritative
  GitHub job timeout and live conclusion.
- Stage only the [validated tree](../docs/data-branch.md#validated-repair-candidate-bundles).
  Require authenticated approval for the exact base and staged commit to open
  or reuse a PR. Derive reviewer text from the verified manifest and keep the
  mention and collapsed metadata in the host template. Require a receipt to confirm the PR.

## §4 - Operator authority

Keep the operator App key on the host. Enforce [host, origin, CSRF, snapshot and control checks](../docs/safety-model.md#dashboard-authorization).

Dismissal reserves no child. During planning, replay and automatic repair admission,
check dismissals, active repairs and open repair PRs for the same repository and
finding. Exclude the pending claim itself. [Claim rules](../docs/data-branch.md#scan-coverage-and-claims)

## §5 - Public evidence

Redact all public logs, summaries, artifacts, links and records. Withhold unsafe
patches in full. Keep raw transcripts, provider sessions, shell payloads, tool
output and URL credentials private.

Save the host prompt and digest-bound [invocation records](../docs/data-branch.md#agent-prompts-and-activity),
including format retries. Bound and redact text, allowlist tool names, statuses
and input summaries, and bind safe diff hunks to completed workspace edits.
Report classifier errors with fixed reasons, bounded positions and known schema
fields and types.

## §6 - Revision provenance

Build workers and agent images from the event commit. Report its full SHA in
`snapforge version` and publisher `application_version`. Verify the agent version
and launch by full local image ID. [Revision checks](../docs/actions-pipeline.md#worker-revisions)
