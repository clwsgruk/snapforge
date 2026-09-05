# Failure classifiers

Implementation policy: `triage-v7`, reviewed 2026-09-05. The historical audit below
records the older `33686a5` / `triage-v6` baseline, not current coverage counts.
Source completeness is not deployment completeness. See the
[DBOS pipeline](dbos-pipeline.md) and [remediators](remediators.md).

## Decision contract

The [registry](../internal/features/triage/registry.go) contains eleven deterministic
rules. [Job-level triage](../internal/features/triage/jobs.go) evaluates rules for
every failed job **before invoking any classification agent**:

1. Within one job, the first strong rule supplies the identity, but all rules are
   evaluated. Conflicting dispositions/recovery paths require review. A compiler
   or missing-toolchain diagnostic also prevents an unrelated strong rule from
   declaring that job transient.
2. Missing job pages, missing logs, truncated annotations or missing job identity
   make the finding non-authoritative. Successful/skipped jobs never contribute
   evidence. Cancelled jobs contribute annotations, not successful-job log noise.
3. If some jobs have strong results and others do not, or strong results disagree,
   require operator review without either agent running.
4. Only when all jobs remain inconclusive and collection is complete can the
   optional classification agent evaluate each non-cancelled job separately.
   Agent confidence must be at least 0.80 with a transient, non-transient or blocked
   disposition. Unknown is never authoritative. Results must still agree across
   jobs before any automatic run-level action.

`job-consensus` aggregates agreeing decisions, using the minimum confidence and
the union of validation requirements. It does not average conflicting judgments.
`incomplete-evidence`, `mixed-job-evidence` and `conflicting-evidence` are synthetic
review outcomes, not registered pattern rules. Classification-agent workspaces
and outputs are isolated by finding, observation, job and base SHA. The durable
`classification-evidence` document and DBOS step result retain the per-job results
and all matched rule signals. A classifier error is a workflow-step error, not
evidence of a transient GitHub build failure.

```mermaid
flowchart LR
    Evidence["Attempt-bound job evidence"] --> Rules["Evaluate eleven rules per job"]
    Rules --> Safe{"Complete and non-conflicting?"}
    Safe -->|No| Review["Human review; no agents"]
    Safe -->|Yes| Known{"All jobs have strong results?"}
    Known -->|Yes| Result["Persist job consensus and rule signals"]
    Known -->|"Some do"| Review
    Known -->|"None do"| Agent["Optional classification agent per job"]
    Agent --> Agree{"All results authoritative and agree?"}
    Agree -->|Yes| Result
    Agree -->|No| Review
    Result --> Policy["Rerun / Pages state check / blocked / validated repair"]
```

## Complete classifier inventory

All rules are deterministic, using case-insensitive substrings or the specified
regular expressions. They inspect one job at a time. Confidence values are
hard-coded policy weights, not measured probabilities.

| Order / classifier ID | Deterministic? | Exact matching condition | Result |
| --- | --- | --- | --- |
| 1. `unsupported-snapcraft-base` | Yes | Contains `is not supported by this version of snapcraft`. | Authoritative **blocked**, confidence 1.0. No rerun or automatic base edit. |
| 2. `configuration-blocked` | Yes | `lxd requires additional permissions`, or `lxd unix socket` and `not accessible: permission denied` on one line; alternatively `the requested model is not supported` with Copilot in the diagnostic, job name or workflow path. | Authoritative **blocked**, confidence 1.0; actionable runner/integration configuration guidance. |
| 3. `repository-configuration` | Yes | Deprecated-version diagnostic naming `actions/upload-artifact: v3` (with or without backticks); `cannot use --build-on, architecture list is already set in snapcraft.yaml`; or `option 'mimetype'` and `already exists` on one line. | Authoritative **non-transient**, confidence 1.0. Requires respectively `github-workflow`, `snapcraft-architecture`, or `desktop-entry` validation. Multiple matches union the requirements. |
| 4. `github-platform` | Yes | Check-run annotation equals `the job was not acquired by runner of type hosted even after multiple attempts` or `github actions has encountered an internal error when running your job.` after trimming/case folding. The same text in a repository log is insufficient. | Authoritative **transient**, confidence 1.0. |
| 5. `github-pages` | Yes | Pages context: `actions/deploy-pages@` or `github-pages` in job evidence, or `pages` in workflow path. Then `no server is currently available to service your request` or `action failed with error unexpected http response: 503`. | Authoritative **transient**, confidence 0.95; bounded rerun. |
| 5. `github-pages` state branch | Yes | Same Pages context, then `due to in progress deployment` or `deployment failed, try again later`. | Selects **transient/state-check recovery**, confidence 0.95, **not an immediate rerun**. See Pages policy below. |
| 6. `codeload-download` | Yes | `codeload.github.com` and `failed to download archive` on the **same line**. | Authoritative **transient**, confidence 1.0. |
| 7. `snapcraft-service` | Yes | On a line containing `snapcraft internal error`: contiguous `snapcraft internal error: servererror()`, or `ssleoferror`, `contentdecodingerror`, `chunkedencodingerror`, `incompleteread`, `connectionreseterror`, `remotedisconnected`. | Authoritative **transient**, confidence 0.95. |
| 7. `snapcraft-service` weak branch | Yes | Internal-error diagnostic without one of those signatures. | Matched **unknown**, confidence 0.55; no automatic disposition. |
| 8. `launchpad-unavailable` | Yes | `git.launchpad.net` and `requested url returned error: 503` on the **same line**. | Authoritative **transient**, confidence 1.0. |
| 9. `external-transport` | Yes | HTTP `500`, `502`, `503`, `504` after `requested url returned error:` or `http error`, with a failing Git URL or scoped curl diagnostic; Git `proxy connect aborted`; snap-download `(unexpected eof)`; or a proxy upstream-read failure with a 502 HTML response. Exact context constraints below. | Authoritative **transient**, confidence 0.95. |
| 10. `build-diagnostic` | Yes | Case-insensitive regex `\S+\.(c\|cpp\|h\|hpp):[0-9]+:[0-9]+: (fatal )?error:`, or `rustup could not choose a version of rustc`. | Matched **unknown**, confidence 0.60. Conflicts with an otherwise strong diagnosis; on its own permits further classification, not a guessed patch. |
| 11. `remote-build-artifact` | Yes | `timed out waiting for build`, or `.snap` together with `does not exist` / `no snap artifact`. | Matched **unknown**, confidence 0.40, **non-authoritative**. No missing-output or generic-timeout rerun rule. |
| Fallback: `agent:<profile-name>` | No | Complete, wholly inconclusive job set; no fixed pattern catalogue. | Model-supplied disposition, confidence, summary and evidence; subject to job consensus. |
| Final fallback: `unclassified` | Deterministic default, not a registered pattern rule | No usable authoritative rule and no matched agent result. | **Unknown**, non-authoritative; needs review. |
| Operator: `human:<actor>` | Human judgment, not a registered classifier | Bound dashboard decision selects transient or non-transient. | New authoritative revision with confidence 1.0; original classification remains immutable. Validation requirements are preserved. |

The two `snapcraft-service` rows are branches of **one** implementation, not two
registered classifiers. Source files:
[unsupported base](../internal/features/triage/unsupported_snapcraft_base_classifier.go),
[configuration blockers](../internal/features/triage/configuration_classifier.go),
[repository configuration](../internal/features/triage/repository_classifier.go),
[GitHub platform](../internal/features/triage/platform_classifier.go),
[Pages](../internal/features/triage/pages_classifier.go),
[codeload](../internal/features/triage/codeload_classifier.go),
[Snapcraft service](../internal/features/triage/snapcraft_service_classifier.go),
[Launchpad](../internal/features/triage/launchpad_classifier.go),
[remote artifact](../internal/features/triage/remote_build_classifier.go),
[transport](../internal/features/triage/transport_classifier.go),
[build diagnostics](../internal/features/triage/build_diagnostic_classifier.go),
[agent](../internal/features/triage/agent_classifier.go).

Transport HTTP matching uses `(?i)(requested url returned error:|http error)\s*(500|502|503|504)\b`.
The line must also contain `fatal: unable to access 'http`, or contain `curl: (22)`
with `curl ` and `https://` in the bounded operation context. That context includes
up to 50 preceding retained lines and stops at a GitHub group boundary or a
`conclusion=success` marker. Proxy CONNECT requires the same failing Git-URL line.
Snap EOF requires `download snap ` and `(unexpected eof)` on the same line.
HTML proxy matching requires `error reading from remote server` and
`502 proxy error` in the operation context. These are diagnostic heuristics, not
a structured parser of every command execution; if context is absent, abstain.

### Important non-matches and precedence

- `ServerError()` on its own is not enough: the recognized signature must be the
  Snapcraft internal-error diagnostic. `ValueError()`, `BadRequest()` and generic
  HTTP errors are not automatically covered by that rule.
- `SSLError` is not the same literal signature as `SSLEOFError`.
- The codeload rule is not a general download/network-error classifier.
- The Launchpad rule is not a general HTTP 5xx, Launchpad API or DNS rule.
- `Could not find snap artefact` is not the spelling matched by
  `no snap artifact`. A preceding `ServerError()` still independently matches.
- Only the three specific repository-configuration diagnostics above are
  authoritative non-transient rules; arbitrary compiler errors are not.
- `BadRequest()`, `NotFound()`, HTTP 403, arbitrary timeouts and `Instance is not
  running` are not automatically transient. Root-cause and job conflicts require
  review even when one individual rule would otherwise be authoritative.

## Evidence and recovery boundaries

Production collection fetches failed jobs from the exact observed attempt, then
their job-specific logs and annotations. Successful/cancelled/skipped jobs do not
provide log excerpts. Cancelled-job annotations are retained; ordinary cancelled
siblings with no annotations are excluded. The default is 80 retained log lines
per failed job and 20 annotations per failed/cancelled job.

The deterministic rules consume these excerpts plus annotation messages. They
do not inspect the full repository or fetch more logs. Missing/expired logs,
and bounded excerpts can cause a non-match. Attempt jobs are paginated; a failed
page makes the finding incomplete. Missing log/annotation reads make that job
incomplete. A full annotation page conservatively requires review because more
diagnostics may exist. A known platform annotation on a cancelled job does not
require a nonexistent log. Old observations lacking job-scoped evidence require
review/fresh collection; the harness does not reconstruct authority from flattened
legacy evidence.

An authoritative transient result requests a guarded failed-job rerun, not a
patch. After the one automatic allowance is exhausted, the classification remains
transient and another rerun needs operator confirmation. Neither agent runs for
an authoritative transient or blocked result. A deterministic non-transient result
can invoke the remediation agent only after validation capability/tool preflight.
Observe mode returns `recovery-disabled` without a failed write attempt. Existing
proposals created under older policy are not automatically invalidated.

### Pages state-aware recovery

The state branch performs up to **five durable checks, one minute apart**, without
holding a GitHub-mutation queue slot. It revalidates the original workflow attempt
and SHA before reading the exact Pages deployment. A collision message supplies
the blocking deployment ID; otherwise the original head SHA identifies the
deployment. Multiple conflicting IDs fail closed.

- `succeed`: finish without rerun for the requested deployment; if it is the
  different blocking deployment, the original workflow can use the bounded rerun.
- `deployment_queued`, `deployment_in_progress`, `queued`, `in_progress`, or
  `deployment_attempt_error`: wait and recheck. After five checks, notify the operator.
- `deployment_failed`, `deployment_content_failed`, `deployment_cancelled`, or
  `deployment_lost`: a different blocking deployment is terminal, so retry can
  proceed. For the requested deployment, require operator investigation instead.
- Unknown status, missing deployment, API failure or changed/unverifiable identity:
  no speculative rerun; persist a `github-pages-state` blocked classification and
  actionable notification. A newer workflow attempt finishes recovery without a
  duplicate request.

The harness never cancels a deployment and never sends these Pages state failures
to a patch agent. GitHub's [deployment-status API](https://docs.github.com/en/rest/pages/pages#get-the-status-of-a-github-pages-deployment)
accepts a deployment ID or commit SHA. The
[deploy-pages status handling](https://github.com/actions/deploy-pages/blob/main/src/internal/deployment.js)
distinguishes processing, service and content failures; a generic failure message
alone does not establish a source defect or a service outage.

## Structural omissions

1. **Bounded evidence:** excerpt selection can omit operation context; full
   annotation pages require review rather than further annotation pagination.
2. **Remaining taxonomy:** authentication/quota distinctions, disk exhaustion,
   OOM and ambiguous Snapcraft internal errors still need evidence-backed rules.
3. **Coverage reporting:** job/rule signals are durable, but there is no aggregate
   coverage dashboard or correctness metric. Pattern matches are not ground truth.
4. **Repair breadth:** workflow, architecture-conflict and desktop checks are
   narrower than full GitHub execution or an architecture matrix. See remediators.
5. **Review choices:** operators can confirm transient/non-transient, not blocked;
   deterministic blocked findings already receive acknowledgement-only notices.

The following audit separates observed omissions from these source-level risks.

## 90-day organisational failure audit

**Historical baseline:** every “current” result and omission in this audit refers
to revision `33686a5` / `triage-v6` as measured on 2026-09-05. The policy above
implements the follow-up changes; the counts below have not been relabelled as
new-policy results. Counts describe the original evidence, not an accuracy claim.

### Scope and method

Audit window: **2026-06-07 12:30:29 UTC through 2026-09-05 12:30:29 UTC**.
This is a cohort of workflow runs **created** in that interval, including every
available attempt of those runs. It is not a claim to cover older runs rerun
during the interval, deleted runs, or repositories inaccessible to the audit
identity. All workflow names, events and branches were included, not just the
monitor's recognized build workflows.

The read-only GitHub audit:

1. Enumerated all 118 visible organisation repositories, including 31 archived
   repositories; 34 had runs in the window.
2. Paginated run listings at 100 per page and recursively divided creation-time
   windows that reached GitHub's 1,000-result search limit. See the
   [workflow-run API contract](https://docs.github.com/en/rest/actions/workflow-runs#list-workflow-runs-for-a-repository).
3. Fetched all earlier attempt records for the 113 runs with `run_attempt > 1`.
   Filtering only the latest conclusion would hide failures subsequently rerun.
4. Selected attempts concluded `failure`, `timed_out`, `startup_failure`,
   `action_required` or `stale`, then paginated their
   [attempt-specific jobs](https://docs.github.com/en/rest/actions/workflow-jobs#list-jobs-for-a-workflow-run-attempt).
   In this cohort only `failure` and `action_required` occurred in that set.
5. Downloaded available failed-job logs and check-run annotations by immutable
   job ID. Replayed the actual Go registry at `33686a5`, without an agent, using
   the actual 80-line excerpt function plus annotations. No job had more than
   six annotations, below production's default limit of 20.
6. Compared each job's result with classification of its full available log,
   grouped evidence by run attempt, and inspected recurring diagnostic families
   and counterexamples. These are rule-coverage measurements, not a labelled
   accuracy benchmark or a reconstruction of historical deployed decisions.

No reruns, patches, approvals or other GitHub writes were performed. Raw downloaded
logs and the temporary replay harness are not committed with these documents.

### Coverage

| Measure | Count |
| --- | ---: |
| Distinct runs created in the window | 7,444 |
| Attempts, including 381 earlier attempts | 7,825 |
| Attempts concluded `failure` | 314 |
| Attempts concluded `action_required` | 3 |
| Distinct runs with at least one of those failed/approval-required attempts | 191 |
| Failed/approval-required attempts with a failed job available | 310 |
| Unique failed jobs inspected | 359 |
| Failed-job logs downloaded | 356 |
| Failed-job annotations retrieved | 415 across the 359 jobs |
| Ordinary cancelled attempts, counted but not included in failure-log replay | 1,233 |

Of the 191 affected runs, the latest inventory showed **62 successful**, 117
failed, ten cancelled and two in progress. This is why attempt enumeration matters;
latest-failure-only reporting would miss a substantial part of the evidence.

All repository, run, attempt, job and annotation queries completed without errors.
Three failed-job log downloads returned HTTP 404:
[Terragrunt](https://github.com/snapcrafters/terragrunt/actions/runs/32757648609/job/97528782148),
[Terraform](https://github.com/snapcrafters/terraform/actions/runs/32358964950/job/96578280808),
and [FFmpeg 24.04 SDK](https://github.com/snapcrafters/ffmpeg-2404-sdk/actions/runs/29411473520/job/87339343768).
Their replay therefore used annotations only. Seven attempts had no failed job:
three `action_required` attempts had no jobs, and four `failure` attempts exposed
only cancelled/successful jobs. They are counted in the inventory but not assigned
a deterministic classifier result below. Ordinary cancellations are not assumed
to be defects or transient failures.

Supplementary inspection of the four failure-concluded attempts with only
cancelled/successful jobs found actionable platform evidence in the cancelled
jobs' annotations:

- Three say the hosted runner could not acquire the job after multiple attempts:
  [website](https://github.com/snapcrafters/snapcrafters.org/actions/runs/29957743970/job/89050956432),
  [Cumulonimbus](https://github.com/snapcrafters/cumulonimbus/actions/runs/29018414588/job/86118972744),
  and [get-iplayer](https://github.com/snapcrafters/get-iplayer/actions/runs/29018562449/job/86119391484).
  None had downloadable logs (three additional 404s, outside the 359-job replay).
- [FFmpeg's riscv64 job](https://github.com/snapcrafters/ffmpeg-2404-sdk/actions/runs/32958248855/job/100702532123)
  has an annotation reporting an internal GitHub Actions error; its log is
  available. This should be distinguished from ordinary operator cancellation.

These are candidates for deterministic platform-failure classification, but need
**evidence-collection changes first**: production currently skips cancelled jobs'
annotations even when the enclosing workflow failed. The four annotations and
one log are supplementary evidence, not part of the replay counts below.

Failure-concluded attempts by repository (314 total; repeated attempts count):

| Repository | Attempts | Repository | Attempts | Repository | Attempts |
| --- | ---: | --- | ---: | --- | ---: |
| snapcrafters.org | 59 | signal-desktop | 39 | ruff | 37 |
| ffmpeg-2404-sdk | 25 | ffmpeg-2204-sdk | 19 | webkitgtk-sdk | 18 |
| terragrunt | 17 | sublime-text | 16 | jenkins | 11 |
| android-studio | 11 | terraform | 8 | mutt | 7 |
| discord | 6 | audacity | 6 | cumulonimbus | 5 |
| android-studio-canary | 5 | helm | 4 | nano | 3 |
| sublime-merge | 3 | ghvmctl | 3 | simplenote | 3 |
| mattermost-desktop | 2 | obs-studio | 2 | codespell | 2 |
| luanti | 1 | get-iplayer | 1 | alacritty | 1 |

### Current deterministic-rule replay

| Winning classifier | Per failed job | Per attempt, combining failed-job evidence |
| --- | ---: | ---: |
| `remote-build-artifact` | 195 | 154 |
| `snapcraft-service` | 37 | 32 |
| `unsupported-snapcraft-base` | 15 | 15 |
| `codeload-download` | 1 | 1 |
| `launchpad-unavailable` | 0 | 0 |
| `unclassified` | 111 | 108 |
| Total | 359 | 310 |

**A match is not proof of a correct disposition.** The largest rule has important
false positives, detailed below. The `unclassified` rows would be eligible for
classification-agent fallback when configured; no agent was invoked in this audit.
Full-log versus bounded-excerpt replay selected the same winning classifier for
all 359 jobs. That establishes no observed truncation-induced winner change in
this sample, not that bounded collection is generally lossless. Seven attempts
had different winning classifiers across their failed jobs, reinforcing the need
to preserve job-level decisions before choosing a run-level action.

The service rule covered all four observed Snapcraft `ServerError()` jobs,
including the reported
[Audacity attempt-2 arm64 failure](https://github.com/snapcrafters/audacity/actions/runs/33958786670/job/101288812850).
The other 33 service matches contained recognized SSL/stream/connection exceptions.
This supports the narrow ServerError fix; it does not justify treating every
Snapcraft internal exception as transient.

### Highest-priority correction: missing artifact is not a root cause

The artifact rule classifies these actual build diagnostics as transient because
the expected snap is absent afterward:

| Observed diagnostic family | Jobs containing it | Jobs won by artifact rule | Evidence |
| --- | ---: | ---: | --- |
| C/C++ compiler diagnostics with file/line/column and `error:` | 7 | 6 | [FFmpeg ppc64el compile failure](https://github.com/snapcrafters/ffmpeg-2404-sdk/actions/runs/27153862419/job/80151629752); [WebKit byte-order compilation error](https://github.com/snapcrafters/webkitgtk-sdk/actions/runs/27210396966/job/80337556398) |
| `rustup could not choose a version of rustc` | 6 | 4 | [FFmpeg missing Rust toolchain](https://github.com/snapcrafters/ffmpeg-2404-sdk/actions/runs/27098737096/job/79975516281) |

A [Discord duplicate desktop-file key](https://github.com/snapcrafters/discord/actions/runs/28026149315/job/82954355661)
also falls into the artifact rule. These source/toolchain diagnostics undermine
“missing output means retry,” even though they do not by themselves prescribe a
safe patch. The recommended correction is to make missing-artifact-only evidence
**non-authoritative**, retain the preceding failed build phase, and resolve
conflicting job evidence before deciding on a rerun. Add positive and negative
regression fixtures from these cases; simply adding more transient signatures
will not address this false-positive class.

### Observed missing recognition

Counts below are **jobs containing a diagnostic**, not independent incidents or
mutually exclusive causes. This table records the audit's original recommendations;
the current implementation and its remaining limits are described above.

| Family and observed count | Current result | Recommended deterministic handling / evidence |
| --- | --- | --- |
| Explicit HTTP 500/503/504 diagnostics: 8 jobs | 7 unclassified, 1 artifact | Recognize server-side responses in the failing download/Git/Pages operation; keep host, status and phase. Examples: [Helm download 504](https://github.com/snapcrafters/helm/actions/runs/32566971399/job/97016904943), [VideoLAN Git 500](https://github.com/snapcrafters/ffmpeg-2404-sdk/actions/runs/27416709341/job/81039664158), [Launchpad Git 504](https://github.com/snapcrafters/simplenote/actions/runs/28517922789/job/84551268171). The existing Launchpad rule only recognizes 503. |
| `Proxy CONNECT aborted`: 8 jobs | All artifact | Narrow transport-failure classification instead of depending on missing output. [Jenkins example](https://github.com/snapcrafters/jenkins/actions/runs/31590010424/job/94092591198). |
| Snap download `unexpected EOF`: 2 jobs | Both unclassified | Retry interrupted snap downloads, scoped to the download diagnostic rather than generic `cannot perform tasks`. [Terraform](https://github.com/snapcrafters/terraform/actions/runs/33765038614/job/100954643350), [Ruff](https://github.com/snapcrafters/ruff/actions/runs/33880665007/job/101048361895). |
| HTML proxy upstream-read failure: 1 job | Unclassified | Recognize the proxy's 502 response in the failing fetch. [Mattermost example](https://github.com/snapcrafters/mattermost-desktop/actions/runs/31693385195/job/94425586474). |
| Pages: `No server is currently available to service your request`: 6 jobs | All unclassified | Service-availability failure, not a snap-source repair. [Example](https://github.com/snapcrafters/snapcrafters.org/actions/runs/29710407156/job/88253419032). |
| Pages: `Deployment failed, try again later`: 34 jobs | All unclassified | Add a Pages-specific category; fetch deployment status before making this generic message authoritative transient evidence. [Example](https://github.com/snapcrafters/snapcrafters.org/actions/runs/28801835978/job/85407008392). |
| Pages: conflicting in-progress deployment: 7 jobs | All unclassified | Wait/recheck deployment state; do not generate a snap patch or blindly cancel another deployment. [Example](https://github.com/snapcrafters/snapcrafters.org/actions/runs/28381834293/job/84086224564). |
| LXD additional permissions / inaccessible Unix socket: 8 jobs | All unclassified | Configuration/runner blocker, not automatic transient. [Terragrunt](https://github.com/snapcrafters/terragrunt/actions/runs/28182970562/job/83477296447), [ghvmctl](https://github.com/snapcrafters/ghvmctl/actions/runs/33863087346/job/100991741093). |
| Deprecated `actions/upload-artifact: v3`: 1 job | Unclassified | Non-transient workflow-maintenance category; any action-version edit needs workflow-specific validation. [ghvmctl](https://github.com/snapcrafters/ghvmctl/actions/runs/33861897539/job/100988006094). |
| Unsupported Copilot model: 2 jobs | Both unclassified | Agent-integration configuration blocker, not a snap build repair. [Example](https://github.com/snapcrafters/ffmpeg-2404-sdk/actions/runs/28124222033/job/83283745585). |
| `--build-on` conflicts with architectures in `snapcraft.yaml`: 1 job | Unclassified | Non-transient workflow/configuration incompatibility. [Sublime Merge](https://github.com/snapcrafters/sublime-merge/actions/runs/33851174684/job/100954122778). |

Website deployment, upstream-version synchronization and agent-integration failures
are real parts of the organisation's failure surface, even though a native snap
build is not an appropriate validator for them. The classifier and remediator
contracts need an explicit workflow/failure-phase boundary before supporting
automated repairs across that whole surface.

### Ambiguous signals: collect context instead of broadening blindly

- Snapcraft `BadRequest()` appeared in **56 jobs**, `NotFound()` in **13**, and
  `MissingSchema()` in **six**. All currently ended at the artifact rule after
  the service rule's weak match. HTTP response context and the failed operation
  are needed: invalid input or `Invalid URL 'None'` is not proven transient.
- Remote Git ref-lock conflicts appeared in **21 jobs**, also all artifact
  matches. [One WebKit example](https://github.com/snapcrafters/webkitgtk-sdk/actions/runs/27187774646/job/80260518796)
  shows an expected/current reference mismatch. Recheck the remote operation and
  ownership; do not infer permission to force-push.
- Two jobs had curl HTTP 403 responses. These need response headers/context to
  distinguish authentication, authorization, quota and upstream policy, rather
  than an unconditional rerun. [Helm example](https://github.com/snapcrafters/helm/actions/runs/28442733515/job/84284391156).
- Several version-sync jobs expose only a shell exit status or parser failure.
  [Terragrunt's `tag_name` parsing failure](https://github.com/snapcrafters/terragrunt/actions/runs/32718025367/job/97403322548)
  could reflect an unexpected API response; exit code 1 alone does not establish
  a source defect. Improve HTTP/command diagnostics before adding a rule.
- `Instance is not running` is not sufficient transient evidence: it can be
  cleanup output, including after other failures. Do not treat incidental log
  vocabulary as a causal diagnosis.

Disk exhaustion and OOM remain sensible taxonomy candidates, but the explicit
diagnostic patterns searched here produced no matches. They are **unverified
coverage risks**, not demonstrated recurring causes in this audit.

### Follow-up implemented in triage-v7

1. Missing-artifact/timeout evidence is non-authoritative, with compiler/toolchain
   conflict guards and per-job consensus before automatic decisions.
2. Scoped transport, GitHub-platform and Pages rules have positive/negative
   regression tests. Pages state checks preserve the bounded rerun policy and do
   not cancel deployments. Cancelled-job platform annotations are collected.
3. LXD/model blockers receive actionable notices; three specific repository
   defects require matching validation capabilities before remediation admission.
4. Attempt-job pagination, completeness flags, durable rule signals and isolated
   classification-agent output improve evidence handling. Workflow, architecture
   conflict and built-desktop validators are wired behind runner-tool preflight.

Remaining work is not hidden by these additions: annotation/observation coverage
is still bounded, arbitrary credentials/quotas/internal exceptions are ambiguous,
and full workflow execution, matrix builds and correctness metrics are not provided.
