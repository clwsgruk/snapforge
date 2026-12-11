# Failure classifiers

Triage evaluates jobs from the exact failed Actions attempt. Each assessment
records the diagnosis, classifier identity, supporting evidence and any
recovery constraint or required validator. The registry is the source for rule
IDs and the current policy revision is part of each agent reservation.
[Registry](../internal/triage/registry.go) · [Policy contract](../internal/triage/policy.go)

## Read a classification

| Disposition | What the decision can support |
| --- | --- |
| `transient` | A guarded rerun when the failure meets the ordinary retry policy and the failed attempt is still current. |
| `non-transient` | A repair reservation when the assessment is authoritative and the finding and observation are current. |
| `blocked` | Review of an external dependency, runner setting or integration configuration. |
| `unknown` | Review, or agent classification if the complete evidence is inconclusive across all participating jobs. |

Each newly failed target attempt gets a fresh assessment. A transient verdict
can authorize one rerun of the failed jobs on that attempt, even after earlier
retries. If GitHub marks the run `cancelled` or `timed_out`, the monitor
requires an authoritative diagnosis from GitHub’s maximum-execution-time
annotation. All participating jobs must agree on timeout recovery. The worker
rechecks the exact attempt, head and recorded conclusion before requesting
the failed jobs again. Scanning the same attempt again reuses its claim. If a
later attempt reveals a source defect, the monitor reserves a repair.

`ClassifyJobs` evaluates every deterministic rule for each participating job.
Strong matches must agree on disposition and recovery contract. Agreement keeps
all supporting evidence and required validators and uses the minimum confidence.
A weight of at least 0.80 is strong. Confidence expresses policy authority.
Conflicting diagnoses, incomplete evidence, or a mixture of known and unknown
jobs stay available for review. Build diagnostics can warrant agent
classification on their own and require review when they accompany a strong
diagnosis. [Job resolver](../internal/triage/jobs.go) · [Rule resolution](../internal/triage/resolution.go)

## Evidence and rule scope

- Exact, trusted timeout and runner-platform annotations support GitHub
  diagnoses. Similar text in a job log carries a different level of trust.
- The repository-configuration rules recognize retired artifact actions,
  conflicting Snapcraft architecture declarations and duplicate desktop MIME
  entries. Their assessments carry the workflow, architecture or desktop
  validator respectively.
- Snapcraft and Launchpad rules distinguish recognized build-service and
  transport errors from configuration failures and unfamiliar exceptions.
  Generic remote-build errors need evidence of a remote-build command or a
  generated Launchpad repository. Artifact absence alone leaves the cause
  unknown.
- HTTP, Git, proxy and snap download failures require the diagnostic and its
  scoped operation context. In particular, Git pack truncation needs clone
  progress, early EOF and invalid index-pack output in order. Quoted
  documentation supplies no command context.
- `github-release-lookup-403` supports an ordinary failed-jobs rerun of a
  standard version-sync workflow or its filename aliases. The collector retains
  the executed Bash group and binds one read-only curl request to the failed
  exit. It recognizes the public GitHub release list (optionally with a
  literal `per_page` from 1 to 100) and `releases/latest`. The URL can be
  literal or supplied by the immediately preceding assignment. Recognized
  setup includes strict Bash mode and local snapcraft.yaml version checks.
  Filter pipelines require pipefail. A literal `|| exit N` must agree with
  the runner's exit code. An ambiguous request or an explicit access denial
  disqualifies the match. A 403 alone cannot establish rate limiting.
- `github-release-selection` allows one failed-jobs rerun on **attempt 1**
  when the version-sync action fails to select a version from a public GitHub
  release list. It recognizes the Jenkins LTS selector when jq reports that
  `.body` was read from a string, and the OpenTyrian stable-tag selector when
  the pipeline exits 1 silently. These signatures apply across repositories.
  The rule checks the executed Bash pipeline,
  its local recipe update and the runner's failed step conclusion. The HTTP
  response may be unknown. The same evidence on a later attempt requires review.
- A cancelled HTTP/2 stream during the same bound release lookup supports
  `external-transport`. The failed exit may follow jq's truncated-string
  diagnostic. A release lookup returning HTTP 504 retains its command
  context for the existing server-error rule.
- `launchpad-git-clone-proxy-501` supports an ordinary rerun when three
  consecutive log lines in one build operation identify the failed clone.
  Git names the clone destination, the proxy logs a `CONNECT` to
  `git.launchpad.net:443` with status 501, and Git reports
  `CONNECT tunnel failed, response 501` for the generated Launchpad
  remote-build repository with that same name.
- A curl connection timeout to `ftp.gnu.org` on port 443 supports an ordinary
  rerun of the failed job. A Launchpad archive proxy rejection supports the same
  recovery when the APT log shows a successful package download from the internal
  Ubuntu archive, followed by HTTP 407 for the exact package Snapcraft failed to
  fetch. All three lines must belong to one continuous operation.

Collection starts with 80 log lines and 20 annotations per failed or cancelled
job. It expands the retained log excerpt up to 4096 lines when diagnostic
overflow requires it. Missing reads, identities, full annotation pages and
omitted diagnostics can make the evidence incomplete. Successful and skipped
jobs are excluded. Cancelled jobs contribute independent failure annotations.
Dependency cancellations with complete matching evidence are excluded from
consensus.

Versioned evidence retains original log positions and operation segments.
Contextual rules look back up to 50 original lines within one continuous
segment. A gap or successful operation ends that context. Annotations are
separate evidence. Historical flat excerpts can still support same-line
diagnoses and trusted annotations. [Evidence model](../internal/triage/evidence.go)

## Agent fallback

The publisher reserves a finding only when every participating job has complete
and inconclusive evidence. The reservation binds the observation, policy
revision, target workflow path, failed run and attempt, head SHA, and redacted
evidence digest. The classifier reads that exact attempt, checks the digest,
reruns deterministic analysis and rechecks the live run after the model call.
The publisher checks freshness again before accepting the verdict.

The classifier uses the read-only OpenCode profile in the image built from the
controller checkout. OpenRouter serves `z-ai/glm-5.3-flash`. The prompt includes
an offline guide to Snapcraft builds, snapd, interface connections and AppArmor
denials. The classifier can inspect the supplied checkout and failed-job evidence.
A missing final answer, malformed JSON or invalid verdict fields trigger one
tool-free correction within the same eight-minute job deadline. The worker sends
the original task, the validation reason and bounded excerpts of completed
checkout reads to the configured model through OpenRouter. It requires a provider
that accepts the classification JSON Schema as a strict response format. The
correction receives the original disposition and confidence guidance and can
choose confidence in increments of 0.05 from zero to one. The worker validates
the actual answer against the full classification contract. Each invocation records
its own usage. Answers over 64 KiB, detected credentials and provider refusals
end the attempt immediately. If a single OpenCode event exceeds 64 MiB, the
runtime reports a worker error because it cannot reliably identify the final answer.
Raw answers stay private. Network research is disabled. Each job that invokes OpenCode records its prompt
and session evidence alongside the operation’s verdict and confidence. Image and provider failures are recorded as typed
outcomes. Deterministic routes remain available. Equivalent evidence for the
same failed attempt and policy can reuse a prior verdict.
[Runtime and validation](remediators.md) · [Published evidence](classifier-analytics.md)

## Pages state-aware recovery

The `pages-state` constraint calls for reviewing the live deployment state
before retrying. The monitor automatically reserves only ordinary reruns.
The same review principle applies when timeout or Snapcraft BadRequest recovery
contracts differ from ordinary retry. Classification preserves those constraints
and any required validators.

## Change a rule

For diagnosis IDs, recovery contracts, rule tests and collection replays, see
[classifier changes](../internal/triage/.kb/classifier-changes.md). The
[fixture guide](../fixtures/triage/README.md) explains how to run a replay.
