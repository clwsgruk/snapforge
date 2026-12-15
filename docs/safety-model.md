# Safety model

| Authority | Credential location | Permitted work |
| --- | --- | --- |
| Publisher App | `data-publisher` environment, `SNAPFORGE_PUBLISHER_PRIVATE_KEY` | [Verify results and advance data](data-branch.md#atomic-git-data-api-writes) |
| Operator App | Operator host only | Read state, dispatch and resume workflows on `main` |
| OpenRouter | `repair-agent` environment, `OPENROUTER_API_KEY` | Classification, repair and historical replay |
| Target accounts | `target-writes` environment | [Separate workflow, contribution and fork tokens](target-credentials.md) |

Keep repository secrets empty. [Runtime change rules](../.kb/runtime-boundaries.md)

## Target-write admission

Before a write, the worker rechecks the signed reservation, binding and live target.
A missing token records `skipped-no-write-credential`.

| Action | Required check |
| --- | --- |
| Rerun failed jobs | [Current transient assessment](classifiers.md#read-a-classification), exact run, attempt and head. Cancelled or timed-out runs also need a trusted timeout diagnosis and matching conclusion. |
| Enable workflow | Match workflow ID and inactivity reason. An active workflow already satisfies the request. |
| Post FYI | Repeat [participation checks](#participation-aware-notifications) on the open item. |
| Cancel run | Require operator authorization and re-read the exact in-progress run immediately before submission. |
| Stage repair | Verify the [candidate](data-branch.md#validated-repair-candidate-bundles), base and exact tree before writing to the fork. |
| Open or reuse PR | Require unexpired operator approval, current finding and matching base and staged commits. |

The monitor can reserve reruns, enables and FYIs automatically.
Only the reserving attempt can execute an [apply operation](../internal/action/apply.go).
Later attempts can look for an exact effect after an uncertain response.
[Recover staging separately](remediators.md#recovery-and-support-operations).

## Participation-aware notifications

An open testing issue or PR must be at least 24 hours old. The [participation check](../internal/notification/participation.go)
covers authorship, assignment, mentions, comments, review requests, reviews and
inline comments. Participation by `jnsgruk` or `clwsgruk`, a prior recipient mention,
a pending team review request or unavailable history suppresses the FYI.

On Snapcrafters repositories, `clwsgruk` posts `FYI @snapcrafters/reviewers`.
Elsewhere the recipient is `@jnsgruk`.

## Dashboard authorization

The operator App needs Contents read and Actions read/write. Startup verifies
the App, installation and repository. Installation tokens refresh in memory.

Use [loopback and exact hosts](dashboard.md#configuration-and-startup). Mutations
require the configured origin, strict CSRF cookie and request token, and a fresh
verified snapshot with the matching control and binding. Stale, historical and
untrusted views are read-only.

The configured operator supplies the human audit identity
([allowlist](../internal/operation/decision.go)). The decision workflow and publisher
verify the operator App independently. A stable request ID connects the intent
to its child and deduplicates resubmissions.

## Evidence

Treat Actions logs, summaries, uploads and `data` records as public. Bound and
redact diagnostics. Publish only [verified evidence](data-branch.md#agent-prompts-and-activity).
Keep raw provider sessions, reasoning, rejected answers, raw tool inputs and
outputs, and provider stderr private.

The [agent container](../internal/agent/container_arguments.go) runs the local
image by ID with `--pull=never`, a non-root user, read-only root and `.git`,
no capabilities and no-new-privileges. **The agent can access the provider key
and outbound HTTPS.** Its mode-0600 key file is mounted read-only. Keep controller,
publisher and target credentials and the host Docker socket outside the container.

Classification uses a read-only checkout. Repair edits the workspace.
[Native validation](remediators.md#runner-prerequisites) runs separately in a
disposable LXD VM without provider or target credentials.
