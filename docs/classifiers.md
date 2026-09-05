# Failure classifiers

Classifiers assign `transient`, `non-transient`, `blocked` or `unknown` to
attempt-bound job evidence. Policy ID: `triage-v7`. The
[registry](../internal/features/triage/registry.go) contains eleven deterministic
rules and an optional agent fallback.

## Decision contract

1. Evaluate every deterministic rule for every failed job. The first strong match
   supplies the identity; conflicting dispositions or recovery paths require review.
2. Require complete evidence and agreement across jobs before taking a run-level
   action. Mixed known/unknown jobs, conflicting build diagnostics and incomplete
   evidence go to human review without either agent.
3. Only a complete, wholly inconclusive job set may invoke the classification
   agent, separately for each non-cancelled job. Its results must also agree.

```mermaid
flowchart LR
    Evidence["Job evidence"] --> Rules["Deterministic rules per job"]
    Rules --> Gate{"Complete and consistent?"}
    Gate -->|No| Review["Human review; no agents"]
    Gate -->|Yes| Known{"Strong results?"}
    Known -->|"All jobs"| Result["Run-level decision"]
    Known -->|"Some jobs"| Review
    Known -->|None| Agent["Optional classification agent"]
    Agent --> Agree{"Authoritative and agreeing?"}
    Agree -->|Yes| Result
    Agree -->|No| Review
```

Strong results require confidence `>= 0.80`. Confidence is a policy weight, not a
measured probability. `job-consensus` uses the minimum confidence and union of
required validators. The immutable classification evidence retains job identities,
selected results and all matched signals. Classifier errors fail the workflow step;
they do not classify the GitHub failure.

## Deterministic rules

Matching is case-insensitive. Conditions joined by “and” apply to the same line
unless stated otherwise. All transient, blocked and non-transient results below
are authoritative; unknown results are not.

| Order / ID | Pattern | Result / confidence |
| --- | --- | --- |
| 1. `unsupported-snapcraft-base` | `is not supported by this version of snapcraft` | Blocked / 1.0 |
| 2. `configuration-blocked` | `lxd requires additional permissions`; or `lxd unix socket` and `not accessible: permission denied` | Blocked / 1.0 |
| 2. `configuration-blocked` | `the requested model is not supported`, with Copilot in the diagnostic, job name or workflow path | Blocked / 1.0 |
| 3. `repository-configuration` | Deprecated-version diagnostic naming `actions/upload-artifact: v3`, with or without backticks | Non-transient / 1.0; requires `github-workflow` validation |
| 3. `repository-configuration` | `cannot use --build-on, architecture list is already set in snapcraft.yaml` | Non-transient / 1.0; requires `snapcraft-architecture` validation |
| 3. `repository-configuration` | `option 'mimetype'` and `already exists` | Non-transient / 1.0; requires `desktop-entry` validation |
| 4. `github-platform` | Annotation equals `the job was not acquired by runner of type hosted even after multiple attempts` or `github actions has encountered an internal error when running your job.`, after trimming | Transient / 1.0; repository log text alone is insufficient |
| 5. `github-pages` | Pages context plus `no server is currently available to service your request` or `action failed with error unexpected http response: 503` | Transient / 0.95 |
| 5. `github-pages` | Pages context plus `due to in progress deployment` or `deployment failed, try again later` | Transient / 0.95; state check, not immediate rerun |
| 6. `codeload-download` | `codeload.github.com` and `failed to download archive` | Transient / 1.0 |
| 7. `snapcraft-service` | `snapcraft internal error: servererror()`; or a line containing `snapcraft internal error` and `ssleoferror`, `contentdecodingerror`, `chunkedencodingerror`, `incompleteread`, `connectionreseterror` or `remotedisconnected` | Transient / 0.95 |
| 7. `snapcraft-service` | Other `snapcraft internal error` | Unknown / 0.55 |
| 8. `launchpad-unavailable` | `git.launchpad.net` and `requested url returned error: 503` | Transient / 1.0 |
| 9. `external-transport` | Scoped HTTP 500/502/503/504, Git `proxy connect aborted`, snap download `(unexpected eof)`, or proxy upstream-read failure; constraints below | Transient / 0.95 |
| 10. `build-diagnostic` | Regex `\S+\.(c\|cpp\|h\|hpp):[0-9]+:[0-9]+: (fatal )?error:`, or `rustup could not choose a version of rustc` | Unknown / 0.60; conflicts with an otherwise strong diagnosis |
| 11. `remote-build-artifact` | `timed out waiting for build`; or `.snap` and `does not exist` / `no snap artifact` anywhere in the job | Unknown / 0.40; missing output alone cannot justify a rerun |

Repeated IDs are branches of one rule. Multiple repository-defect matches retain
all required validators. A build diagnostic alone permits further classification,
not an automatic patch.

### Transport scope

- HTTP regex: `(?i)(requested url returned error:|http error)\s*(500|502|503|504)\b`.
  The line must also contain `fatal: unable to access 'http`, or `curl: (22)` with
  `curl ` and `https://` in the operation context.
- Proxy CONNECT requires the failing Git-URL line. Snap EOF requires `download snap `
  and `(unexpected eof)` on one line.
- Proxy upstream-read failures require `error reading from remote server` with
  `502 proxy error` in the operation context.
- Context includes at most 50 preceding retained lines, stopping at a GitHub group
  boundary or `conclusion=success`. Missing context means abstention.

### Fallback and review

| ID | Determinism | Decision |
| --- | --- | --- |
| `agent:<profile>` | Non-deterministic | Model-supplied disposition, confidence and evidence; authoritative only at `>= 0.80` for transient, non-transient or blocked |
| `unclassified` | Deterministic default | Unknown when no usable result exists |
| `incomplete-evidence`, `mixed-job-evidence`, `conflicting-evidence` | Deterministic guards | Human review; no agent fallback |
| `human:<actor>` | Human judgment | Transient or non-transient, authoritative at 1.0; preserves the original record and required validators |

Transient results use [guarded recovery](remediators.md#recovery-and-support-operations),
blocked results produce acknowledgement-only notices, and non-transient results
require validation preflight before remediation. GitHub writes being disabled does
not disable classification-agent use for eligible evidence.

## Pages state-aware recovery

Pages context is `actions/deploy-pages@` or `github-pages` in job evidence, or
`pages` in the workflow path. State recovery performs at most five durable checks,
one minute apart, without holding a mutation queue slot. It revalidates the original
run and checks the blocking deployment ID from a collision message, otherwise the
original head SHA. Conflicting IDs require review.

| Deployment status | Requested deployment | Different blocking deployment |
| --- | --- | --- |
| `succeed` | Finish without rerun | Allow guarded rerun |
| `deployment_queued`, `deployment_in_progress`, `queued`, `in_progress`, `deployment_attempt_error` | Wait/recheck | Wait/recheck |
| `deployment_failed`, `deployment_content_failed`, `deployment_cancelled`, `deployment_lost` | Operator review | Allow guarded rerun |
| Unknown, unreadable or still busy after five checks | Operator review | Operator review |

A newer workflow attempt ends recovery without a duplicate request. Unverifiable
identity requires review. The harness never cancels deployments or invokes a patch
agent for Pages-state failures. See the
[status API](https://docs.github.com/en/rest/pages/pages#get-the-status-of-a-github-pages-deployment)
and [recovery implementation](../internal/features/recovery/pages.go).

## Evidence and limits

Collection uses the exact observed attempt. Successful/skipped jobs are excluded;
cancelled jobs contribute annotations, not logs. Ordinary cancellations without
annotations are ignored. Defaults are 80 retained log lines per failed job and
20 annotations per failed/cancelled job.

Missing job identity, failed reads, missing logs or full annotation pages require
review. A known platform annotation on a cancelled job needs no log. Attempt jobs
are paginated; excerpts and annotations remain bounded. Observations without
job-scoped evidence cannot support automatic action.

`ServerError()` alone, `BadRequest()`, `NotFound()`, `MissingSchema()`, HTTP 403,
generic timeouts, remote ref-lock conflicts and `Instance is not running` do not
establish a transient cause. There are no dedicated authentication/quota, disk-full
or OOM rules, nor aggregate classifier accuracy metrics. Native validation does not
prove every failure repaired; see [validation limits](remediators.md#validation).
