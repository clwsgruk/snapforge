# Failure classifiers

Implementation baseline: source revision `33686a5`, policy `triage-v6`, reviewed
2026-09-05. Source completeness is not deployment completeness. See the
[DBOS pipeline](dbos-pipeline.md) and [remediators](remediators.md).

## Decision contract

The [registry](../internal/features/triage/registry.go) contains five deterministic
rules in the order below. The [service](../internal/features/triage/classifier.go)
returns the first matched, authoritative signal with confidence at least 0.80.
It does not vote across classifiers or combine their confidence scores.

If no rule is authoritative, the optional classification agent runs. Its result
becomes authoritative only when confidence is at least 0.80 and the disposition
is transient, non-transient or blocked. Unknown remains non-authoritative even
at high confidence. Without a usable agent result, the synthetic `unclassified`
result requires human review. A classifier invocation error propagates as a
workflow-step error; it is not a transient GitHub-build classification.

```mermaid
flowchart LR
    Evidence["Failed-job excerpts and annotations"] --> Rules["Five deterministic rules in order"]
    Rules -->|"Strong match"| Result["Persist authoritative disposition"]
    Rules -->|"Abstain or weak match"| Optional{"Agent configured?"}
    Optional -->|Yes| Agent["Classification agent"]
    Optional -->|No| Review["Human classification review"]
    Agent -->|"Known disposition, confidence >= 0.80"| Result
    Agent -->|"Unknown or low confidence"| Review
    Result --> Policy["Recovery / blocked / remediation policy"]
```

## Complete classifier inventory

All five rules lowercase the supplied lines and use literal substring checks,
not regular expressions, structured exception parsing or a model. Unless stated
otherwise, the required substrings may occur on different lines. Confidence
values below are hard-coded policy weights, not measured probabilities.

| Order / classifier ID | Deterministic? | Exact matching condition | Result |
| --- | --- | --- | --- |
| 1. `unsupported-snapcraft-base` | Yes | Contains `is not supported by this version of snapcraft`. | Authoritative **blocked**, confidence 1.0. No rerun or automatic base edit. |
| 2. `codeload-download` | Yes | Contains both `codeload.github.com` and `failed to download archive`. | Authoritative **transient**, confidence 1.0. |
| 3. `snapcraft-service` | Yes | Contains `snapcraft internal error`, plus at least one of: the contiguous phrase `snapcraft internal error: servererror()`, `ssleoferror`, `contentdecodingerror`, `chunkedencodingerror`, `incompleteread`, `connectionreseterror`, `remotedisconnected`. | Authoritative **transient**, confidence 0.95. |
| 3. `snapcraft-service` weak branch | Yes | Contains `snapcraft internal error` but none of the recognized signatures above. | Matched **unknown**, confidence 0.55, non-authoritative; later rules and then the agent may still run. |
| 4. `launchpad-unavailable` | Yes | Contains both `git.launchpad.net` and `requested url returned error: 503`. | Authoritative **transient**, confidence 1.0. |
| 5. `remote-build-artifact` | Yes | Contains `timed out waiting for build`, **or** contains `.snap` together with either `does not exist` or `no snap artifact`. | Authoritative **transient**, confidence 0.95. |
| Fallback: `agent:<profile-name>` | No | Invoked only when deterministic rules produce no authoritative result. No fixed pattern catalogue. | Returns transient, non-transient, blocked or unknown, with model-supplied confidence, summary and evidence. |
| Final fallback: `unclassified` | Deterministic default, not a registered pattern rule | No usable authoritative rule and no matched agent result. | **Unknown**, non-authoritative; needs review. |
| Operator: `human:<actor>` | Human judgment, not a registered classifier | Bound dashboard decision selects transient or non-transient. | New authoritative classification revision; retains original confidence. |

The two `snapcraft-service` rows are branches of **one** implementation, not two
registered classifiers. Source files:
[unsupported base](../internal/features/triage/unsupported_snapcraft_base_classifier.go),
[codeload](../internal/features/triage/codeload_classifier.go),
[Snapcraft service](../internal/features/triage/snapcraft_service_classifier.go),
[Launchpad](../internal/features/triage/launchpad_classifier.go),
[remote artifact](../internal/features/triage/remote_build_classifier.go),
[agent](../internal/features/triage/agent_classifier.go).

### Important non-matches and precedence

- `ServerError()` on its own is not enough: the recognized signature must be the
  Snapcraft internal-error diagnostic. `ValueError()`, `BadRequest()` and generic
  HTTP errors are not automatically covered by that rule.
- `SSLError` is not the same literal signature as `SSLEOFError`.
- The codeload rule is not a general download/network-error classifier.
- The Launchpad rule is not a general HTTP 5xx, Launchpad API or DNS rule.
- `Could not find snap artefact` is not the spelling matched by
  `no snap artifact`. A preceding `ServerError()` still independently matches.
- There is **no deterministic non-transient classifier**. Source defects usually
  reach the agent or operator, rather than a deterministic repository-error rule.
- A strong earlier match suppresses all later classifiers and the agent. Mixed
  failures across two failed matrix jobs are still flattened into one finding's
  evidence; a transient signature in one job can mask a source defect in another.

## Evidence and recovery boundaries

Production collection fetches failed jobs from the exact observed attempt, then
their job-specific logs and annotations. Successful/cancelled/skipped jobs do not
provide failed-job log excerpts. Each excerpt carries job identity; the default
is 80 retained lines per failed job. The current configuration-catalog description
still says “per observation,” an omission to correct separately.

The deterministic rules consume these excerpts plus annotation messages. They
do not inspect the full repository or fetch more logs. Missing/expired logs,
single-page job enumeration and bounded excerpts can therefore cause a non-match
even when the original full log contained a recognizable signature.
Cancelled-job annotations can also contain platform-failure evidence, but are
currently skipped along with their logs; the audit below found concrete examples.

An authoritative transient result requests a guarded failed-job rerun, not a
patch. After the one automatic allowance is exhausted, the classification remains
transient and another rerun needs operator confirmation. Neither classification
nor remediation agents run for a strong deterministic match. Existing proposals
created under older policy are not automatically invalidated.

## Structural omissions

1. **Evidence conflict handling:** there is no per-failed-job disposition
   aggregation or precedence rule for “one transient job plus one source failure.”
2. **Over-broad artifact rule:** `.snap` and `does not exist` can describe a real
   packaging defect or unrelated path. Missing output alone does not establish
   an infrastructure outage; underlying compiler/package errors should take
   precedence over downstream artifact symptoms.
3. **No operational-blocker taxonomy:** expired credentials, missing permissions,
   depleted disk, runner configuration and external-service incompatibility
   have no dedicated deterministic handling beyond the unsupported-base rule.
4. **No coverage instrumentation:** the orchestration discards the returned list
   of classifier signals and persists only the selected classification. There
   is no durable rule-coverage or abstention metric for each observation.
5. **Agent evidence provenance:** classification output directories use finding
   ID, not observation/attempt ID, so successive classifications can reuse paths.
   Persisted classification records are immutable, but raw agent evidence needs
   a clearer attempt-specific retention contract.

The following audit separates observed omissions from these source-level risks.

## 90-day organisational failure audit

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
mutually exclusive causes. Recommendations describe omissions; no new rules are
implemented by this documentation change.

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

### Suggested order of follow-up work

1. Fix the artifact false positives and introduce job-level conflict handling.
2. Add narrowly scoped transport/service rules with negative fixtures, retaining
   the existing no-agent path and bounded rerun policy.
3. Add configuration-blocked and workflow-specific non-transient categories;
   ensure blocked review is actually supported by the decision contract.
4. Expand evidence collection and failure-specific validation before broadening
   agent repair eligibility. Preserve rule signals and coverage metrics so future
   audits can measure correctness, not only substring matches.
