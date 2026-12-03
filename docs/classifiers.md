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
controller checkout and the `repair-agent` environment's OpenRouter key. Public output contains a typed
verdict and confidence. Raw transcripts and provider sessions stay in the
private job directory. Image and provider failures are recorded as typed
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

Choose a stable diagnosis ID and document the trust boundary, exact match scope
and recovery contract. Test the signature, near misses and competing diagnoses in `internal/triage`.
Check the selected disposition, fallback, supporting matches, recovery constraints
and validators where they determine the decision. Add a collection replay when
the result depends on fetching, redacting, excerpting or binding evidence to the
right run or job. Check whether the policy revision should change independently
of the evidence format.
[Executable regression fixtures](../fixtures/triage/README.md)
