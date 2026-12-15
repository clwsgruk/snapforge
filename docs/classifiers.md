# Failure classifiers

[Read an assessment](classifier-analytics.md) · [Rule registry](../internal/triage/registry.go) · [Policy version](../internal/operation/classification.go) · [Change a rule](#change-a-rule)

## Read a classification

Triage evaluates the exact failed Actions attempt. The [resolver](../internal/triage/resolution.go)
runs every rule for each participating job. A weight of at least 0.80 makes a
match strong. This threshold determines policy authority.

| Disposition | Possible next step |
| --- | --- |
| `transient` | Rerun failed jobs when authorized. [Pages conflicts](#pages-state-aware-recovery) require review. |
| `non-transient` | Reserve a [repair](remediators.md) for a current, authoritative source defect. |
| `blocked` | Review the external service, runner or integration. |
| `unknown` | Review, or [agent fallback](#agent-fallback) for complete, inconclusive evidence. |

Strong diagnoses and [participating jobs](../internal/triage/jobs.go) must agree
on disposition and recovery. Agreement retains supporting evidence and validators
and takes the lowest confidence. Incomplete evidence, conflicts, review-only
signals or a mix of known and unknown jobs require review. A build diagnostic
alone can allow fallback but can block automatic action alongside a strong match.

The [rerun check](../internal/databranch/automatic_effect.go) binds an authoritative
transient verdict to the run, attempt and head. A repeat scan reuses that claim.
A new failure needs a fresh assessment and claim. For `cancelled` or `timed_out`,
all participating jobs must agree on GitHub timeout recovery. The worker also
rechecks the recorded conclusion.

## Evidence and rule scope

The collector starts with 80 log lines and 20 annotations per failed or cancelled
job. Diagnostic overflow can expand the [excerpt](../internal/scan/log_excerpt.go)
to 4,096 lines. Missing reads or identities, full annotation pages and omitted
diagnostics can leave evidence incomplete. Triage ignores successful and skipped jobs.
It excludes confirmed dependent matrix cancellations and keeps independent failures.

[Contextual rules](../internal/triage/evidence.go) look back up to 50 original lines
within one operation. Gaps and successful operations break context. Older flat
excerpts can support same-line signatures and trusted annotations.

| Rule or family | Decisive evidence |
| --- | --- |
| [GitHub timeout](../internal/triage/github_timeout_classifier.go) and [platform](../internal/triage/platform_classifier.go) | Trusted GitHub annotation. Quoted log text is insufficient. |
| [Retired actions](../internal/triage/retired_action_classifier.go), [architecture](../internal/triage/architecture_classifier.go), [desktop](../internal/triage/desktop_classifier.go) | Rules identify the relevant validator. Every repair still needs [all four checks](remediators.md#validation). |
| [Snapcraft](../internal/triage/snapcraft_service_classifier.go) and [remote build](../internal/triage/remote_build_classifier.go) | Distinguish service failures from [unsupported bases](../internal/triage/unsupported_snapcraft_base_classifier.go). Generic errors need command or generated repository context. A missing artifact alone is inconclusive. |
| [Git fetch](../internal/triage/git_fetch_eof_classifier.go) | Ordered clone progress, early EOF and invalid index-pack output. |
| [Launchpad clone proxy](../internal/triage/launchpad_clone_proxy_classifier.go) | Consecutive clone destination, CONNECT 501 and Git tunnel failure for the same generated repository. |
| [Archive proxy](../internal/triage/launchpad_archive_classifier.go) | Successful internal download, HTTP 407 for the exact package and failed fetch in one operation. |
| [Transport](../internal/triage/transport_classifier.go) | Scoped failures include a curl connection timeout to `ftp.gnu.org:443` and a cancelled HTTP/2 stream during a bound release lookup. |

### Version sync

- [Release lookup 403](../internal/triage/github_release_lookup_classifier.go) requires a single
  read-only curl request for a public release list or latest release tied to the
  executed Bash group and failed exit. The [script parser](../internal/triage/github_release_script.go)
  checks assignments, pagination, pipefail and exit codes. Ambiguity or explicit
  access denial disqualifies the match. A 403 alone cannot establish rate limiting.
- [Release selection](../internal/triage/release_selection_classifier.go) recognizes the
  Jenkins LTS jq string error and the OpenTyrian stable-tag pipeline’s silent exit 1
  across repositories. Only attempt 1 qualifies for a rerun. Later matches require review.

## Agent fallback

Only complete, inconclusive jobs qualify. Cancelled jobs never invoke the agent.
The [classifier worker](../internal/scan/classification_job.go) checks the reserved
observation, policy revision, workflow, attempt, head and evidence digest, reruns
deterministic analysis and rechecks the live run after classification. The publisher
checks freshness before acceptance. Equivalent evidence on the same attempt and
policy can reuse a verdict.

The [triage profile](../internal/agent/container/opencode.json) uses OpenRouter
`z-ai/glm-5.3-flash`, a read-only checkout and offline guidance. Web tools are disabled.
Missing, malformed or invalid answers allow one [tool-free correction](../internal/agentruntime/correction.go)
within the shared eight-minute deadline. It receives the task, validation reason
and bounded checkout reads. The provider must accept strict structured output.
The worker validates the [answer](../internal/operation/schemas/classify.json) locally.

Answers over 64 KiB, credentials and provider refusals end the attempt. An event over
64 MiB prevents reliable answer extraction. Failures and [session evidence](data-branch.md#agent-prompts-and-activity)
are recorded separately from deterministic routes.

## Pages state-aware recovery

The `github-pages-state` diagnosis sets the `pages-state` recovery policy.
**Check the live deployment before retrying.**
The assessment preserves the transient diagnosis and evidence but withholds rerun
authority, even when all jobs agree. It does not request an agent verdict.
A Pages service outage can still qualify for an ordinary rerun.

Policy `triage-v23` also protects outstanding claims. Earlier Pages state
diagnoses and ambiguous multi-job verdicts cannot authorize a new write.
A fresh scan can clarify the diagnosis. If an earlier scan already reserved
the attempt, that claim still counts toward the one-rerun limit even when
it goes stale. Review the attempt manually in that case.

A recorded GitHub timeout remains subject to its exact attempt checks.
A Snapcraft BadRequest still permits one rerun per failed attempt when all
participating jobs agree on that recovery. A mix of BadRequest and ordinary
transient diagnoses requires review.

## Change a rule

Follow the [classifier rules](../internal/triage/.kb/classifier-changes.md).
Use [collection fixtures](../fixtures/triage/README.md) for acquisition changes
and [historical replay](classifier-analytics.md#replay-historical-classifier-inputs)
for agent changes.
