# Preface

Use these rules when changing Actions workflows, worker effects, publication or the dashboard’s
authority to dispatch a request.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Publication authority

Run source and workflows from `main`. The public `data` branch holds immutable audit records and
the dashboard snapshot. Its ruleset gives `snapforge-publisher` exclusive write access. Verify
the trusted producer, artifact, digest and current claim before accepting a result. Commit its
receipt, audit entry and projection together against the observed head. Bind new work to the
original Actions run creation time and the signed checkpoint’s initialization time.
Publish monitor candidates for automatic work immediately. Withhold new operator controls
until the owning monitor finishes and re-evaluate them against the current signed head.
[Trusted result handoff](../docs/data-branch.md#trusted-result-handoff) ·
[Atomic publication](../docs/data-branch.md#atomic-git-data-api-writes)

## §2 - Credential ownership

Keep Actions credentials in their protected environments. The publisher key belongs to
`data-publisher` and the provider key to `repair-agent`. The `target-writes`
environment owns `SNAPFORGE_WORKFLOW_PAT` for enable, rerun and approved cancel,
`SNAPFORGE_CONTRIBUTION_PAT` for upstream FYIs and approved PRs, and
`SNAPFORGE_TARGET_PAT` for personal fork staging. Select the credential by signed
operation and expose it only to the step that uses it. Keep repository-level secrets empty.
Confine each credential to its owning job, step or private mount. The native validation guest
receives neither provider nor target credentials.
[Target credential setup and verification](../docs/target-credentials.md) ·
[Runner boundaries](../docs/remediators.md#runner-prerequisites)

## §3 - Target writes

Apply and staging record a typed skip when the target credential is absent. Before a write,
recheck the committed reservation, its binding and the live target. Bind a rerun to the
exact failed target run, attempt and head. Rerunning a cancelled or timed-out attempt also
requires the current authoritative GitHub job timeout diagnosis and the bound live conclusion.
Each newly failed attempt needs its own assessment and claim. Stage the exact validated tree.
Opening or reusing a PR needs an authenticated approval bound to the staged commit and target base. Check for the exact effect before repeating an ambiguous write.
Use the verified candidate manifest for reviewer text. Keep the team mention and
collapsed metadata in the host template. A successful approval decision alone
does not establish that a PR exists. [Repair lifecycle](../docs/remediators.md#agent-repair-lifecycle)
[Target-write admission](../docs/safety-model.md#target-write-admission) ·
[Rejected-write test](../internal/.kb/backend-development.md) ·
[Candidate bundles](../docs/data-branch.md#validated-repair-candidate-bundles)

## §4 - Operator authority

Keep the `snapforge-operator` private key on the operator host. The operator App reads the
verified snapshot and dispatches dashboard requests. Bind mutations to the allowed host, exact
origin, CSRF checks and a fresh verified snapshot with the matching control. Stale or untrusted
state is read-only. Dismissing a failed repair records the decision without reserving a child.
Check published dismissals, active repairs and open repair PRs for the same repository and
finding during planning, plan replay and automatic worker admission. Exclude the pending
claim itself when rechecking eligibility.
[Monitor reservations](../docs/data-branch.md#scan-coverage-and-claims) ·
[Dashboard authorization](../docs/safety-model.md#dashboard-authorization)

## §5 - Public evidence

Redact public Actions logs, summaries, artifacts and data records. Link only to redacted
evidence. Withhold an unsafe exact patch. Record the host-rendered prompt and a digest-bound record for each classification or repair session, including classifier format retries and repair retries for missing or malformed results. Redact assistant text and results and allowlist tool names, statuses and bounded input summaries. For completed workspace file edits, project only bounded public-safe unified diff hunks and bind them to the recorded call. Omit raw shell payloads, other tool output and URL credentials. Render classifier rejections from bounded parser positions, fixed reasons and recognized schema fields and types. Keep raw model transcripts and provider sessions private. [Public evidence](../docs/safety-model.md#evidence)

## §6 - Revision provenance

Build each worker from the `main` commit that started its run. Report the full commit SHA in
`snapforge version` and in the publisher’s `application_version`. Classifier and repair jobs
build the agent image from the same controller checkout and launch the local image by its full
ID. [Worker revisions](../docs/actions-pipeline.md#worker-revisions)
