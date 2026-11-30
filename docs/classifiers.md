# Failure classifiers

Policy `triage-v15` assigns `transient`, `non-transient`, `blocked` or `unknown` to
attempt-bound jobs. The [registry](../internal/features/triage/registry.go) contains
22 deterministic rules and a separately configured optional classification agent.
The policy revision is owned by [triage](../internal/features/triage/policy.go).

## Ownership and contracts

Collection acquires bounded evidence with provenance. Triage rules report `Match`
values: a diagnosis, stable rule ID, family, evidence references, policy weight,
recovery contract and required validators. Rules never authorize actions themselves.
The resolver produces a `Signal` decision; this historical name and its JSON fields
remain compatible with persisted assessments and durable workflow step results.
Maintenance coordinates review and recovery. Recovery executes guarded actions.

`ClassifyJobs` is the production entry point. `Classify` evaluates one job-local
input without run completeness checks and is used for isolated rule evaluation.
Families organize diagnoses; they do not grant recovery permissions.

To follow a decision through the code, start with
[`ClassifyJobs`](../internal/features/triage/jobs.go). It evaluates deterministic
rules for each job, checks whether the participating jobs permit agent fallback,
and finally requires consensus. Each job keeps its selected `Signal` and all
`Matches` (stored under the historical JSON key `signals`).

[`resolution.go`](../internal/features/triage/resolution.go) resolves rule matches;
[`classifier.go`](../internal/features/triage/classifier.go) validates agent output.
[`evidence.go`](../internal/features/triage/evidence.go) owns log continuity and
evidence references, while [`policy.go`](../internal/features/triage/policy.go)
defines recovery contracts. Individual rules report diagnoses; the service supplies
their registered identity and audit metadata. Related Snapcraft rules share only
their exception parsing and evidence collection in
[`snapcraft_errors.go`](../internal/features/triage/snapcraft_errors.go).

## Decision contract

1. Evaluate every rule for each participating job, retaining all matches. The first
   strong match supplies representative identity, not exclusive precedence.
2. Strong matches must agree on disposition and recovery policy. Agreement unions
   evidence and validators and takes minimum confidence. Disagreement requires
   human review, retaining every recovery constraint and required validator.
3. Compiler/toolchain diagnostics alone permit agent analysis. Alongside a strong
   diagnosis they require review. This conditional veto is distinct from a rule's
   unconditional `HumanReview` requirement.
4. Require complete, agreeing job evidence for a run-level decision. Known plus
   unknown jobs, conflicting diagnoses, missing identity, uncertain acquisition,
   unsupported evidence versions or omitted diagnostics require review without agents.
5. Only a complete, wholly inconclusive job set permits per-job agent fallback.
   Cancelled jobs never invoke the agent. Agent decisions must agree across jobs.
6. An agent must return a valid disposition, finite confidence in [0,1], and supporting
   evidence for an actionable result. It cannot introduce recovery exceptions or
   validators. Invalid output and evaluation errors fail the classification step.

Strong confidence is `>= 0.80`, a policy weight rather than measured probability.
Unknown is never authoritative. Both rule agreement and `job-consensus` use minimum
confidence. Agent calls remain eligible in observe mode when evidence permits them.

Recovery policies are named contracts: ordinary retry (the historical empty string),
`github-timeout`, `snapcraft-bad-request`, and `pages-state`. Different contracts require
review; this policy does not automatically combine exceptions. Review decisions retain
all encountered contracts. Pages restrictions and required validators survive human
reclassification. Unknown stored policies require investigation and cannot become an
ordinary rerun through an operator's disposition override.

## Rule catalog

Matching is case-insensitive. Except where operation context is specified, all
conjoined fragments must occur on the same diagnostic line. Standalone diagnostics
may originate in logs or annotations; trusted platform rules inspect annotations only.

| Rule ID | Family / evidence contract | Result / confidence |
| --- | --- | --- |
| `unsupported-snapcraft-base` | Snapcraft remote build: `is not supported by this version of snapcraft` | Blocked / 1.0 |
| `runner-lxd-access` | Runner configuration: `lxd requires additional permissions`, or `lxd unix socket` plus `not accessible: permission denied` | Blocked / 1.0 |
| `copilot-model-configuration` | Integration configuration: unsupported model diagnostic, with Copilot in the line, job name or workflow path | Blocked / 1.0 |
| `retired-upload-artifact` | Repository configuration: deprecated `actions/upload-artifact: v3` diagnostic, with optional backticks | Non-transient / 1.0; `github-workflow` validator |
| `snapcraft-architecture-conflict` | Repository configuration: `cannot use --build-on, architecture list is already set in snapcraft.yaml` | Non-transient / 1.0; `snapcraft-architecture` validator |
| `desktop-duplicate-mimetype` | Repository configuration: `option 'mimetype'` plus `already exists` | Non-transient / 1.0; `desktop-entry` validator |
| `github-job-timeout` | GitHub execution: trusted annotation exactly matching GitHub's maximum execution time message with an hours/minutes/seconds duration | Transient / 1.0; timeout recovery |
| `github-platform` | GitHub execution: trusted runner allocation or internal Actions error annotation, exactly matched after trimming | Transient / 1.0 |
| `github-pages-unavailable` | Pages operation: service-unavailable or unexpected HTTP 503 diagnostic | Transient / 0.95; ordinary recovery |
| `github-pages-state` | Pages operation: in-progress deployment collision or `deployment failed, try again later` | Transient / 0.95; Pages state verification |
| `codeload-download` | External service: `codeload.github.com` plus `failed to download archive` | Transient / 1.0 |
| `snapcraft-service` | Snapcraft remote build: normalized diagnostic starts with `snapcraft internal error:` and recognized ServerError/transport exception | Transient / 0.95; ordinary recovery |
| `snapcraft-bad-request` | Snapcraft remote build: exact normalized `snapcraft internal error: badrequest()` | Transient / 0.95; BadRequest recovery |
| `snapcraft-internal-unknown` | Snapcraft remote build: diagnostic-shaped unrecognized internal exception | Unknown / 0.55 |
| `launchpad-git-unavailable` | External service: failing Git HTTP URL naming `git.launchpad.net`, plus HTTP 503 | Transient / 1.0 |
| `launchpad-archive-unavailable` | External service: apt `E: Failed to fetch http://ftpmaster.internal/ubuntu/` plus connection failure to that host | Transient / 1.0 |
| `external-transport` | External service: scoped HTTP 500/502/503/504, Git proxy/TLS termination, snap EOF, proxy upstream-read failure | Transient / 0.95 |
| `build-diagnostic` | Diagnostic symptom: C/C++ error with file/line/column, or rustup unable to choose rustc | Unknown / 0.60; conditional automatic-diagnosis veto |
| `remote-build-request` | Snapcraft remote build: exact normalized `build request failed` in proven remote-build context, or diagnostic beginning with a missing generated Launchpad repository path | Transient / 0.95 |
| `remote-build-push` | Snapcraft remote build: diagnostic-shaped failed HEAD push to a generated Launchpad `-craft-remote-build/+git/snapcraft-` repository from Snapcraft's remote-build cache | Transient / 0.95; ordinary recovery |
| `git-fetch-eof` | External service: clone progress followed by exact `fatal: early EOF` and `fatal: fetch-pack: invalid index-pack output` in continuous operation context | Transient / 0.95; ordinary recovery |
| `remote-build-artifact` | Diagnostic symptom: remote wait timeout, or missing `.snap` output in the job | Unknown / 0.40; cannot justify rerun alone |

A job containing both Pages rules or both ordinary Snapcraft service failure and
BadRequest requires review in either diagnostic order. A Launchpad Git outage may
also match general transport; compatible matches are retained together.

Recognized ordinary Snapcraft exceptions are exact `ServerError()` or an exception
beginning `SSLEOFError(`, `ContentDecodingError(`, `ChunkedEncodingError(`,
`IncompleteRead(`, `ConnectionResetError(` or `RemoteDisconnected(`. Timestamp and
GitHub error-marker prefixes are normalized. Quoted application exceptions abstain.

### Context and provenance

New job evidence has `evidence_version: 1` and a parallel `line_sources` array of
original one-based log positions and operation segment IDs. Collection identifies
new GitHub groups and successful-operation boundaries before excerpt selection.
Missing original lines (including omitted blank lines) break contextual inference.
Annotations remain separate and cannot supply neighboring log command context.

Contextual rules inspect at most 50 preceding original lines in one continuous
segment. They cannot cross omitted ranges, group changes or `conclusion=success`.
Agents receive labeled log positions, gap/operation markers, and separate annotations.
Persisted matches retain supporting log/annotation references as well as display text.

- Curl HTTP errors need a failing `curl: (22)` line and curl/HTTPS command context.
  Git HTTP errors need `fatal: unable to access 'http` on the diagnostic line.
- Git TLS termination requires the exact GnuTLS -110 premature-termination message
  on the failing URL line. Certificate errors and other TLS variants abstain.
- Snap EOF requires `download snap ` and `(unexpected eof)` on the same line.
  Proxy upstream-read failure requires `502 proxy error` in continuous context.
- Custom Pages workflows require a `Run actions/deploy-pages@...` operation.
  The exact generated path `dynamic/pages/pages-build-deployment` is also recognized.
  An arbitrary path containing `pages` is insufficient.
- Generic remote submission failure requires a `snapcraft remote-build` command
  (optional Run/group/sudo prefix) in continuous context. A documentation URL alone
  is insufficient. The specific missing-repository diagnostic must start with
  `could not find repository at path ~` and name `-craft-remote-build/+git/snapcraft-`.
- Generated-repository push failures must identify both the Launchpad destination
  and a source checkout beneath `.cache/snapcraft/remote-build/snapcraft-.../repo`.
  HTTPS and GitHub-masked destination URLs are recognized. Ordinary repository
  pushes and quoted error messages abstain. The diagnosis does not bypass retry limits.
- Git pack truncation requires clone progress, early EOF, and invalid index-pack
  output in that order within proven continuous context. Either fatal message alone
  is insufficient; an earlier successful operation cannot supply clone context.

Historical unversioned flat excerpts remain readable but cannot establish multi-line
context. Same-line signatures and trusted annotations remain usable. Future evidence
versions and malformed provenance require review rather than permissive defaults.

### Job participation and limits

Collection uses the observed attempt. Successful/skipped jobs do not participate.
Cancelled jobs supply annotations only; ordinary unannotated cancellations are omitted
by collection. A matrix cancellation is excluded only when its identity and evidence
are complete and every annotation establishes dependency or recognized cancellation
boilerplate. Independent timeout/platform annotations keep the job in consensus.
Recognized boilerplate includes the generic exit-code-1 wrapper and GitHub's
Ubuntu runner-image migration notice. Other failure annotations remain participating.
Excluded jobs remain in the assessment with an explicit reason.

Defaults start at 80 retained log lines and 20 annotations per failed/cancelled job.
Startup/terminal context and actionable diagnostics are prioritized. If diagnostics
were omitted, collection doubles the excerpt budget until no diagnostic overflow
remains or it reaches 4096 lines (or the configured initial budget, if larger).
`omitted_diagnostics` records remaining overflow; triage treats it as insufficient
evidence. The known empty `Command errors (if any): b''` wrapper is not diagnostic overflow. A bounded excerpt
alone is not incomplete: missing reads, identities, full annotation pages, or lost
potential diagnostic evidence are the relevant preconditions.

Acquisition completeness is distinct from bounded extraction and continuity. A missing
log cannot be replaced with successful-sibling output. Unknown/no-result, incomplete,
conflicting and mixed-job decisions remain reviewable with the underlying evidence.
No dedicated auth/quota, disk-full or OOM classifiers or production accuracy metric
are introduced by this policy.

## Pages state-aware recovery

After triage establishes the Pages context described above, recovery revalidates
the run and checks a collision's blocking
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

## Compatibility and tests

Evidence format version and policy revision are independent. Maintenance includes
`triage.PolicyRevision` in finding execution and new classification identities; existing
retry history, exact attempt/head guards and mutation dedupe remain in force. Historical
assessments and recovery strings decode without rewriting their documents. New family,
constraint, provenance and exclusion metadata is additive.

Historical rule IDs remain in stored records. Newly classified evidence uses these
more specific identities; other rule IDs are unchanged:

| Previous ID | Current diagnosis IDs |
| --- | --- |
| `configuration-blocked` | `runner-lxd-access`, `copilot-model-configuration` |
| `repository-configuration` | `retired-upload-artifact`, `snapcraft-architecture-conflict`, `desktop-duplicate-mimetype` |
| `github-pages` | `github-pages-unavailable`, `github-pages-state` |
| `snapcraft-service` | `snapcraft-service`, `snapcraft-bad-request`, `snapcraft-internal-unknown` |
| `launchpad-unavailable` | `launchpad-git-unavailable`, `launchpad-archive-unavailable` |

[Executable replay cases](../fixtures/triage/README.md) collect raw evidence, redact
the observation and classify the bound job evidence with the current resolver.
Unit tests cover negative scope, confidence and conflicts; job tests cover agent agreement,
cancellation and completeness. Bounded fuzz targets cover gaps, excerpt positions and
repeated/conflicting diagnoses. Fixture coverage is not measured production accuracy.

When adding or changing a rule:

1. Choose a cohesive diagnosis ID and family; split distinct recovery contracts.
2. Document source trust, exact scope, operation context and abstention cases.
3. Add positive and near-miss tests, overlap/conflict cases and a raw-log replay.
4. Assert evidence, recovery constraints and exact required validators.
5. Check extraction retention, historical decoding and policy revision impact.
6. Run the focused package tests and repository validation gates.

## Sandboxed classification of ambiguous Actions failures

A complete repository scan can reserve agent triage only when the current
deterministic policy requests it. The data-branch publisher binds the
reservation to the finding, observation, policy revision, failed Actions run
and attempt, workflow path, head SHA and a digest of its redacted job evidence.
At publication, a verdict for a superseded reservation becomes
`stale-binding` and cannot change the finding.

The classifier publishes the typed disposition and confidence. The public data
branch and result artifact contain no classifier prose, job logs or provider
transcripts. An authoritative source defect uses the ordinary repair
reservation. An authoritative transient uses the ordinary guarded rerun
contract. A weak, inconclusive or blocked verdict creates neither effect.
Success on identical evidence for the same failed attempt and policy is reused
during later scans.

The monitor enables classifier reservations when
`SNAPFORGE_REPAIR_AGENT_DIGEST` is a full SHA-256 image digest. Set it to the
released agent image that supports classification alongside the worker
release. The classifier re-fetches the reserved attempt's evidence with
Actions read access, compares the redacted digest, re-runs deterministic
triage and checks the live attempt again after model work. When all
participating failed jobs are inconclusive, each job must independently
produce an authoritative diagnosis and agree with its peers before the
agent can authorize downstream work.

The `classify.yml` job uses the `repair-agent` environment's OpenRouter secret
and the existing rootless Podman gateway. Its source checkout is pinned and
mounted read-only. Model text and raw transcripts stay in a private runner
directory that is removed after the job. The publisher-confirmed verdict is
the only handoff to repair or ordinary failed-attempt rerun dispatch.
