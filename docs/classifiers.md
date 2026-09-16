# Failure classifiers

Policy `triage-v13` assigns `transient`, `non-transient`, `blocked` or `unknown` to
attempt-bound jobs. The [registry](../internal/features/triage/registry.go) contains
thirteen deterministic rules and an optional agent fallback.

## Decision contract

1. Run every deterministic rule per failed job. The first strong match supplies
   identity; conflicting dispositions or recovery paths require review.
2. Require complete, agreeing job evidence for run-level action. Mixed known/unknown
   jobs, conflicting build diagnostics or incomplete evidence require review, without agents.
3. Only a complete, wholly inconclusive job set permits classification-agent fallback,
   per non-cancelled job. Agent results must also agree.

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

Strong confidence is `>= 0.80`, a policy weight rather than measured probability.
`job-consensus` takes minimum confidence and unions required validators. Evidence
retains job identities, results and every matched signal. Classifier errors fail
the step; they are not diagnoses.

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
| 4. `github-job-timeout` | Check-run annotation equals GitHub's `the job has exceeded the maximum execution time of <duration>` message | Transient / 1.0; retry even when GitHub concludes the run was cancelled; timeout retries do not exhaust |
| 5. `github-platform` | Annotation equals `the job was not acquired by runner of type hosted even after multiple attempts` or `github actions has encountered an internal error when running your job.`, after trimming | Transient / 1.0; repository log text alone is insufficient |
| 6. `github-pages` | Pages context plus `no server is currently available to service your request` or `action failed with error unexpected http response: 503` | Transient / 0.95 |
| 6. `github-pages` | Pages context plus `due to in progress deployment` or `deployment failed, try again later` | Transient / 0.95; state check, not immediate rerun |
| 7. `codeload-download` | `codeload.github.com` and `failed to download archive` | Transient / 1.0 |
| 8. `snapcraft-service` | `snapcraft internal error: servererror()` or `snapcraft internal error: badrequest()`; or a line containing `snapcraft internal error` and `ssleoferror`, `contentdecodingerror`, `chunkedencodingerror`, `incompleteread`, `connectionreseterror` or `remotedisconnected` | Transient / 0.95; exact `badrequest()` retries do not exhaust |
| 8. `snapcraft-service` | Other `snapcraft internal error` | Unknown / 0.55 |
| 9. `launchpad-unavailable` | `git.launchpad.net` and `requested url returned error: 503`; or an apt `Failed to fetch` from `ftpmaster.internal/ubuntu` with `Could not connect` / `Unable to connect` to that host | Transient / 1.0 |
| 10. `external-transport` | Scoped HTTP 500/502/503/504, Git `proxy connect aborted` or exact GnuTLS premature TLS termination, snap download `(unexpected eof)`, or proxy upstream-read failure; constraints below | Transient / 0.95 |
| 11. `build-diagnostic` | Regex `\S+\.(c\|cpp\|h\|hpp):[0-9]+:[0-9]+: (fatal )?error:`, or `rustup could not choose a version of rustc` | Unknown / 0.60; conflicts with an otherwise strong diagnosis |
| 12. `remote-build-request` | `build request failed`, or `could not find repository at path ~` naming the generated `-craft-remote-build/+git/snapcraft-` repository | Transient / 0.95; retry source submission failures without a source patch |
| 13. `remote-build-artifact` | `timed out waiting for build`; or `.snap` and `does not exist` / `no snap artifact` anywhere in the job | Unknown / 0.40; missing output alone cannot justify a rerun |

Repeated IDs are branches of one rule. Defect matches retain all required validators;
a build diagnostic alone cannot authorize repair.

### Transport scope

- HTTP regex: `(?i)(requested url returned error:|http error)\s*(500|502|503|504)\b`.
  The line must also contain `fatal: unable to access 'http`, or `curl: (22)` with
  `curl ` and `https://` in the operation context.
- Git TLS termination requires `fatal: unable to access 'http` and
  `GnuTLS recv error (-110): The TLS connection was non-properly terminated.`
  on the same line. Other TLS errors, including certificate failures, abstain.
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
| `unclassified`, `unclassified-job` | Deterministic defaults | Unknown when no usable result exists; the job form produces a singular review message |
| `incomplete-evidence`, `mixed-job-evidence`, `conflicting-evidence` | Deterministic guards | Human review; no agent fallback |
| `human:<actor>` | Human judgment | Transient or non-transient, authoritative at 1.0; preserves the original record and required validators |

Transient → [recovery](remediators.md#recovery-and-support-operations); blocked →
acknowledgement; non-transient → validation preflight and repair. Disabling GitHub
writes does not disable eligible classification-agent use.

## Pages state-aware recovery

Pages context: `actions/deploy-pages@` or `github-pages` in job evidence, or `pages`
in the workflow path. Recovery revalidates the run and checks a collision's blocking
deployment ID, otherwise the original head SHA. Conflicting IDs require review.
Checks are durable: maximum five, one minute apart, without holding a mutation slot.

| Deployment status | Requested deployment | Different blocking deployment |
| --- | --- | --- |
| `succeed` | Finish without rerun | Allow guarded rerun |
| `deployment_queued`, `deployment_in_progress`, `queued`, `in_progress`, `deployment_attempt_error` | Wait/recheck | Wait/recheck |
| `deployment_failed`, `deployment_content_failed`, `deployment_cancelled`, `deployment_lost` | Operator review | Allow guarded rerun |
| Unknown, unreadable or still busy after five checks | Operator review | Operator review |

A newer attempt ends recovery; unverifiable identity requires review. Pages-state
failures never trigger deployment cancellation or agent repair. See the
[status API](https://docs.github.com/en/rest/pages/pages#get-the-status-of-a-github-pages-deployment)
and [recovery implementation](../internal/features/recovery/pages.go).

## Evidence and limits

Evidence uses the observed attempt: successful/skipped jobs and unannotated
cancellations are excluded. Cancelled jobs supply annotations only. Defaults:
80 retained log lines per failed job; 20 annotations per failed/cancelled job.
Log excerpts reserve startup and terminal context, prioritize actionable diagnostics
such as missing files, permission failures, compiler errors and fatal process errors,
and retain adjacent command context before filling the remaining budget with generic
failure lines.

Missing identity/logs, failed reads or full annotation pages require review.
Known platform annotations on cancelled jobs need no log. Job-scoped evidence is
required for automatic action; pagination does not remove excerpt/annotation bounds.
Matrix jobs explicitly annotated by GitHub as cancelled because another matrix job
failed are dependent symptoms and do not participate in failed-job consensus. Manual
cancellations and cancellations with independent platform diagnostics retain their
existing classification requirements.

`ServerError()` alone, `NotFound()`, `MissingSchema()`, HTTP 403,
generic log timeouts, remote ref-lock conflicts and `Instance is not running` do not
establish a transient cause. GitHub's bounded job-timeout annotation is the explicit
exception. No dedicated authentication/quota, disk-full or OOM
rules or aggregate accuracy metrics exist. See also [validation limits](remediators.md#limits).
