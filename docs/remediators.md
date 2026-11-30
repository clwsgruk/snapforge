# Remediators and recovery actions

## Registered remediators

The [registry](../internal/features/remediation/registry.go) contains one remediator:

| ID | Determinism | Eligibility | Output |
| --- | --- | --- | --- |
| `agent` / `AgentRemediator` | Non-deterministic repair; deterministic admission | Authoritative non-transient classification at confidence `>= 0.80`, writes enabled, runner and required validation available | Edited checkout, summary, verification claims, log and optional patch |

Selection requires exactly one match. Wiring uses the first remediation-capable
profile, independently of classification; models are not chosen by failure type.
No deterministic source-editing remediator exists.

## Agent repair lifecycle

```mermaid
flowchart TD
    Input["Eligible non-transient finding"] --> Tools{"Validator/tool preflight"}
    Tools -->|Unavailable| Block["Notice; no agent"]
    Tools -->|Ready| Existing{"Unresolved proposal?"}
    Existing -->|Yes| Hold["Return existing state"]
    Existing -->|No| Base["Resolve default-branch SHA"]
    Base --> Agent["Agent edits isolated checkout"]
    Agent --> Patch{"Patch produced?"}
    Patch -->|No| Done["No change required; retain log"]
    Patch -->|Yes| Validate["Run all configured validators"]
    Validate -->|"Rejected; attempts remain"| Feedback["Retain logs; previous patch and diagnostics to agent"]
    Feedback --> Agent
    Validate -->|"Worker error or three attempts exhausted"| Stop["Stop; no staging or PR"]
    Validate -->|Pass| Stage["Commit/push fork branch; persist proposal"]
    Stage --> Review["Human review"]
    Review -->|Reject| Done
    Review -->|"Revise; maximum 3 iterations"| Agent
    Review -->|Approve| Check{"Bound commits unchanged?"}
    Check -->|No| Stop
    Check -->|Yes| PR["Reuse or open ready-for-review PR"]
```

Base: default-branch SHA resolved once per workflow, not necessarily the failed
run's head. Fork owner: `clwsgruk`. Limit: three iterations; no automatic rebase/reapproval.

Agent input: finding/classification evidence, observation reference, base SHA and
optional human guidance. Completed validation rejections retain their evidence and
feed bounded failed-command log excerpts and the previous complete patch into the
next repair. Validation and human revision requests share the three-iteration
limit; exhausted checks report `validation-failed` without staging or a PR. Worker,
filesystem and cancellation errors stop execution without requesting a source repair.
An authenticated operator may retry a terminal `validation-failed` remediation
or a retry that failed while invoking the maintenance runner, while its finding
remains open. Each retry is a separate durable parent run,
linked to its predecessor and limited to three new agent/validation iterations.
Repeated requests against one predecessor return the same successor. The first
agent receives the previous complete patch, failed validator diagnostics and
final command-log excerpts, plus up to 4,000 characters of operator guidance.
It resolves the current repository base and must produce a complete new patch;
the normal validation, staging and approval gates still apply. A terminal
retry can itself be retried after inspection. A runner-failed retry inherits
patch and validation evidence from its most recent validation-rejected ancestor;
failures after staging and unrelated application errors are not retryable.
Full failed-job logs and an accessible observation URL
are not guaranteed. The runner derives the patch; the authenticated harness owns
staging and PR submission. Agents have no GitHub credentials.

PR titles summarize the actual repair or the main purpose of the PR using
`<type>(optional-scope): <imperative summary>` Conventional Commit subjects;
failed workflow names and validator categories are not repair summaries. Agents
return `pr_title` and an ordered `commits` plan with `subject`, `body`, and exact
repository-relative `paths` for each logical change. Primary repairs and unrelated
drive-by fixes, including workflow issues caught by actionlint, use separate
commits with their own descriptions explaining what changed and why. Each changed
file belongs to exactly one commit; changes to the same file stay together.
Every commit message line is limited to 99 columns. The harness rejects longer
subjects, wraps body prose at word boundaries while preserving paragraphs and
indentation, and rejects tokens that cannot fit without splitting (such as long
URLs). PR titles have the same 99-column subject limit. Body wrapping happens
before deriving staging branch identity so retries bind the published messages.
The harness validates complete path coverage, creates the commits, and verifies
the final tree matches the validated patch before pushing. Commit plans participate
in staging branch identity, and retries verify the complete sequence of trees and
messages. Older outputs without these fields retain the single-commit staging and
`fix(<repository>): <repair category>` title fallback.

PR descriptions start with the issue and a link to
the original failure or issue when available, followed by the repair agent's short
summary of the root cause and changes. Agents are instructed to reference verified
upstream commits or source changes for dependency regressions, explain how those
changes interact with the build configuration, and distinguish hypotheses from
confirmed causes. A downstream version bump alone is insufficient evidence of
the upstream cause; unavailable introducing commits should be stated explicitly
with a verified upstream source or issue link instead. Older outputs with an empty summary fall back to the classification.

A collapsed **Snapforge Metadata** details box contains finding, proposal and
execution IDs, classification, patch and validation SHA-256 digests, links to the
base and staging commits, and the configured `notification-user` mention. Digests
remain plain identifiers: they are not Git commit hashes or public artifact URLs.

Required validators are unioned across jobs and preserved through human decisions.
Preflight runs at admission and each agent invocation; missing tools/capabilities
produce `validation-unavailable`. See [tools](hermes-runner.md#failure-specific-validation-tools)
and [approval guards](safety-model.md#remediation-and-pull-requests).

## GitHub Actions OpenCode profile

The Actions repair worker uses OpenCode 2 in the digest-pinned image defined by
[`internal/agent/Dockerfile`](../internal/agent/Dockerfile). The image verifies
the OpenCode release archive's SHA-256 and installs the trusted system profile
[`opencode.json`](../internal/agent/opencode.json). Repair and triage have
separately pinned OpenRouter model IDs; changing a model is a profile/image
change, not a Go code change. There is no Z.ai routing or price recording.

Only the repair job's protected `repair-agent` environment supplies
`OPENROUTER_API_KEY`. The rootless provider gateway alone mounts the mode-0600
key file read-only and uses it for HTTPS requests to OpenRouter's models and
chat completions endpoints. The agent uses the gateway over its internal
network. Its workspace and private output are the only host mounts, with
`.git` read-only. It has no provider key, Actions tokens, runner directories,
tool caches or container sockets.

OpenCode writes its raw JSON transcript and provider error output only to the
private attempt directory. They are not uploaded. Public candidate bundles
contain only the derived patch, bounded redacted validator logs and the typed
manifest. The usage adapter records model, input/output tokens, outcome and
host-measured runner seconds, without cost fields.

One repair has at most three candidate iterations, shared with operator revisions;
an operator retry starts a linked repair with a fresh budget. Each rejected patch
and its bounded validator diagnostics are supplied to the next attempt. A third
rejection records `validation-exhausted`; it creates no candidate bundle and cannot
call staging. Before every agent/build phase, Go checks the remaining deadline and
reserves time for validation. A run that cannot fit another attempt records
`time-budget-exhausted` and remains retryable without staging. Provider, validator
and worker failures stay distinct from candidate rejections.

### Worker entrypoints

`snapforge repair --request repair-request.json` consumes strict
`snapforge-repair-request-v1` JSON. The admission step binds operation and run
identity, iteration, lineage and operator request to the signed data snapshot.
It uses the latest classification and exact observed failed attempt. First
repairs and retries resolve default-branch HEAD once and carry the failed
workflow head and path separately. Revisions use the verified predecessor
candidate's base, failed head and workflow path. Flags identify the clean
workspace root, private output root,
digest-pinned agent image, provider gateway URL, restricted network/proxy, deadline or
300-minute Go budget, validation reserve, candidate ZIP, statistics JSON and
envelope output. `snapforge repair --normalize` needs only the request, raw
envelope, candidate path and Actions step outcome; it requires no provider or
agent image and turns missing, malformed, mismatched or unbound output into
`worker-error`.

`snapforge validate --workspace ... --repository owner/name --base-sha ...` runs
the same ordered parity registry without invoking an agent. Its
`snapforge-validation-report-v1` output contains the base, typed outcome and
redacted validator/command results without host log paths. Rejection and
unavailability are reported outcomes rather than unexpected process failures.

Every repair emits `snapforge-repair-stats-v1` with the operation, base, optional failed head, outcome,
iteration and per-attempt model, input/output tokens, runner seconds, patch
digest and redacted validator results. It contains no costs or provider sessions.
A validated repair additionally emits the candidate ZIP specified in
[data-branch](data-branch.md#validated-repair-candidate-bundles).

The terminal repair envelope carries a bounded summary of the iterations
actually run. A rejected iteration keeps its validator and redacted diagnostic
after a later candidate passes. The data branch retains monthly model usage and
outcomes independently of the detailed Actions artifacts' retention.

`.github/workflows/repair.yml` uses the repository variable
`SNAPFORGE_REPAIR_AGENT_DIGEST` to pin `ghcr.io/clwsgruk/snapforge-agent`.
CI builds the same image and checks real rootless mounts and network isolation
with a fixture credential. The repair job runs on `ubuntu-26.04` with a
330-minute job cap, `contents: read`, `actions: read`, `packages: read`, no persisted checkout
credential, and no OIDC permission. A read step confirms the signed data-head
reservation and, for revisions, retrieves the verified predecessor patch at
its recorded base and attempt. Only that job declares `repair-agent`. The internal agent
network reaches the gateway and a separate forwarding proxy for explicitly
listed package mirrors. GHCR authentication lives in a temporary host file
deleted after the digest is pulled. Containers start from the locally verified
image.

Native validation requires hosted KVM, a local LXD daemon and a working Ubuntu
26.04 VM agent. Each attempt clones a stopped validation VM prepared with
Snapcraft, its inner LXD provider and the fixed tools. The candidate is streamed
into the guest. It has independently generated Git metadata and pinned tags
and ancestry for `version: git`. The guest receives no host paths or job
tokens. Its dedicated network reaches public build dependencies and blocks
connections to the runner and the private provider network. The controller
receives the typed report and bounded redacted logs, checks the Git tree and
complete patch digest against the candidate, then deletes the guest. An
unavailable VM stops the repair without invoking validators on the runner.

For `snapcraft-test.yaml` and legacy `spread.yaml`, the worker audits the
candidate configuration and task files before packing. It runs Snapcraft's
bundled Spread against the exact packed snap using a generated LXD backend
and a separate copy of the suites. The VM installs signed Snap Store amd64
revision `19607` (Snapcraft `9.2.2`) and verifies the bundled Spread executable
checksum before use. The runner supplies a fixed archive operand and checks
that candidate exclusions preserve the packed snap. Candidate-defined host substitutions,
allocators, repack directives and project Spread launchers produce a
`validator-unavailable` outcome for manual review. The native CI fixture
checks a nested guest suite, a refused host directive, synthetic credentials,
and a host-only file. [Canonical Spread project loader](https://github.com/canonical/spread/blob/d6447c43754c8ca0741901e9db73d5fdb4d21c93/spread/project.go)
[Craft test backend generator](https://github.com/canonical/craft-application/blob/1ce674ca806ca18282423c76346bde2130f92fca/craft_application/services/testing.py)

After normalization, the workflow uploads only redacted attempt statistics, a
validated candidate when one exists, and the one-file operation envelope. The
existing publisher consumes the envelope through a reusable call with
`secrets: inherit`, so the protected data-publisher environment key is available
only in that trusted workflow. Candidate artifact name, digest and
iteration identify the evidence for the fresh staging job. That job runs in
`target-writes` after the publisher confirms the validation event. It verifies
the bundle and reproduces the Git tree and commit plan. A missing PAT records a
staging skip. Successful staging records the exact fork commit for operator
approval through the separately scoped apply workflow.

For a staging failure, the workflow uploads and publishes the typed stage
result before completing the run. To retry the effect, rerun the **stage** job
in GitHub Actions or run `gh run rerun --job JOB_ID` with its job ID. GitHub
retains the completed repair and validation job outputs and reruns the stage
publisher as a dependent job. The same job-only rerun is available after an
operator installs the target-write PAT following a successful no-credential
skip. Staging rechecks the retained validation evidence, live default base and
current finding before any target write.
[GitHub job rerun documentation](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs)

## Recovery and support operations

These deterministic procedures depend on external state; they are not source remediators.

| Operation | Behaviour / guard |
| --- | --- |
| Failed-job rerun | One automatic rerun per finding for ordinary transient failures; authoritative GitHub job timeouts and exact Snapcraft internal `BadRequest()` service failures always retry. Completed conclusion and attempt/head guards still apply. See [recovery policy](safety-model.md#classification-and-recovery). |
| Operator full rerun | Explicit control on a failed automatic-rerun execution; failed/cancelled runs with attempt/head guards. |
| Pages recovery | Finish, wait, retry or review according to [deployment state](classifiers.md#pages-state-aware-recovery); never cancel or patch. |
| Configuration blocker | Acknowledgement-only notice for unsupported base, LXD permissions or Copilot model; no automatic configuration edit. |
| FYI notification | Participation and cooldown checks before a comment; see [safety](safety-model.md#participation-aware-notifications). |
| LXD device-conflict cleanup | On `The device already exists` in the first bounded validation log, run `snapcraft clean --use-lxd` and retry packing once. |
| Fork staging / PR submission | Apply patch, commit/push and revalidate bound commits; staging alone does not create a PR. |

## Validation

Four deterministic strategies run in order; all must pass. The stateless Actions
repair loop requires all four on every candidate. The legacy runner retains its
conditional architecture-validation admission based on classification requirements;
the other legacy checks apply to every patch.

| Validator | Checks | Limits |
| --- | --- | --- |
| [`github-workflow`](../internal/features/validation/workflow_validator.go) | Parse workflow YAML; reject `actions/upload-artifact@v3`; run actionlint with shellcheck/pyflakes disabled; retain the required failed workflow | Does not execute workflows, verify GitHub permissions or resolve arbitrary action SHAs. Bounded reads; escaping symlinks and YAML aliases fail closed. |
| [`snapcraft-architecture`](../internal/features/validation/architecture_validator.go) | Check project `architectures` against workflow `--build-on` / `build-on` | Not a matrix build. Opaque external CI arguments with a local architecture list fail closed; removing the list or verifiable conflicting flags can pass. |
| [`snapcraft-native-lxd`](../internal/features/validation/snap_build_validator.go) | `snapcraft pack --use-lxd`; run `snapcraft test` when the selected project declares `spread.yaml` | Native amd64 only; workflow-selected literal `snapcraft-project-root` when present; one device-conflict cleanup/retry |
| [`desktop-entry`](../internal/features/validation/desktop_validator.go) | Extract `meta/gui/*.desktop` and `usr/share/applications/*.desktop` from the built snap; reject duplicate keys; run desktop-file-validate | At most 100 bounded regular entries. A required desktop repair must produce an entry. Does not test application launch. |

Built snaps are temporary inputs to validation, including desktop extraction. The
validation suite removes them on success or failure; only command logs and structured
results are retained as artifacts. Snapforge does not archive built snap files.
Desktop extraction uses a worker-created root inside the shared output reservation,
so restoring snap directory permissions does not require ownership of API-created
directories.

## Limits

- No required reproduction of the original failure. Agent verification is a claim;
  a passing native build is not proof of repair.
- No architecture matrix/inference or external CI, store, Pages or version-sync
  execution validation. Empty `UnvalidatedArchitectures` does not mean full coverage.
- No-patch results are `no-change-required`, without structured escalation.
- Proposals survive classification changes. Automatic proposal revalidation and
  branch/worktree cleanup are incomplete.

Source: [agent](../internal/features/remediation/agent_remediator.go),
[workflow](../internal/features/maintenance/remediation_workflow.go),
[staging](../internal/features/remediation/stager.go),
[rerun guards](../internal/features/recovery/rerunner.go),
[process wiring](../cmd/snapforge-legacy/server_commands.go).
