# Remediators and recovery actions

Implementation policy: `triage-v7` (2026-09-05). This is an inventory of what
exists, not a catalogue of proposed capabilities. See the [pipeline](dbos-pipeline.md)
and [classifiers](classifiers.md) for the preceding decision stages.

## Registered remediators

There is exactly **one** implementation in the
[remediator registry](../internal/features/remediation/registry.go).

| ID / implementation | Determinism | Eligibility | Result |
| --- | --- | --- | --- |
| `agent` / `AgentRemediator` | Non-deterministic model-generated repair; eligibility is deterministic. | Authoritative **non-transient** classification with confidence `>= 0.80`; runner configured; orchestrator verifies required validation capabilities and host tools before admission. | Agent edits a checkout and returns a summary, verification claims, log and optional patch. |

There are **no deterministic source-editing remediators** for dependency bumps,
workflow changes, Snapcraft-base migrations, token repair or any specific compiler
error. A deterministic classifier does not imply a deterministic patch generator.

[Selection](../internal/features/remediation/remediator.go) requires exactly one
matching owner: zero matches and multiple matches are errors. Registry order is
not “first matching remediator wins.” Process wiring currently selects the first
configured agent profile with remediation capability; the first classification
profile is selected separately. It does not dynamically choose between multiple
models based on failure type.

## Agent repair lifecycle

```mermaid
flowchart TD
    Start["Authoritative non-transient classification"] --> Gate{"Writes and required dependencies available?"}
    Gate -->|No| Disabled["Disabled / unavailable outcome"]
    Gate -->|Yes| Tools{"Required validators and host tools available?"}
    Tools -->|No| Blocked["Actionable notice; no remediation agent"]
    Tools -->|Yes| Existing{"Unresolved proposal already exists?"}
    Existing -->|Yes| Hold["Return existing approval/submission state"]
    Existing -->|No| Base["Resolve current upstream default branch and SHA"]
    Base --> Agent["Isolated agent edits exact checkout"]
    Agent --> Patch{"Patch produced?"}
    Patch -->|No| NoChange["Persist log; no-change-required"]
    Patch -->|Yes| Validate["Workflow / required architecture check / pack / desktop checks"]
    Validate -->|Failure or unavailable| Fail["Stop; no staging or PR"]
    Validate -->|Pass| Stage["Apply patch in staging checkout; commit and push fork branch"]
    Stage --> Review["Persist bound proposal and approval action"]
    Review -->|Reject| Reject["Record rejection; retain evidence"]
    Review -->|Revision requested| Limit{"Fewer than 3 total iterations?"}
    Limit -->|Yes| Agent
    Limit -->|No| Exhausted["revision-limit-reached"]
    Review -->|Approve| Check["Recheck upstream base and fork commit"]
    Check -->|Changed| Fail
    Check -->|Unchanged| PR["Reuse existing open PR or create ready-for-review PR"]
```

The agent gets the finding summary, classification summary/evidence, an immutable
observation reference, base SHA and optional human revision guidance. The prompt's
inline context is not the full original failed-job log. The observation reference
is provenance, not necessarily an agent-accessible document URL.

The dedicated runner provides process isolation and host-owned profiles; agent
containers do not receive GitHub credentials. Authenticated fork creation, commit
staging and PR submission belong to the harness. See the
[runner contract](hermes-runner.md) and [safety model](safety-model.md).

The remediation base is the **current default-branch SHA**, not necessarily the
failed workflow's head SHA or a PR head. The base is resolved once before the
three-iteration loop. A changed upstream branch at approval time fails closed;
there is no automatic rebase-and-reapprove path.

The classification carries failure-specific requirements through human decisions,
the remediation workflow and the validation child. Requirements from multiple
failed jobs are unioned. An unsupported validator or missing host executable causes
`validation-unavailable` and an actionable notice **before** the agent runs. Tool
preflight repeats immediately before each agent invocation. A later validation
failure still stops staging and PR creation.

## Deterministic operations that are not registered remediators

| Operation | Determinism and guards | Limits |
| --- | --- | --- |
| Failed-job rerun (`recovery.Rerunner`) | Rule-driven; rereads repository/run/attempt/head SHA and requires a completed failure. A later attempt means no duplicate request. | One automatic rerun per finding; subsequent transient failures require operator confirmation. External success is not guaranteed. No source edit or agent. |
| Operator full-workflow rerun | Rule-driven, explicitly requested; retains attempt/head guards and allows failed or cancelled workflows. | Separate control attached to failed automatic-rerun executions, not a blanket automatic retry. |
| Pages state recovery | Deterministic, read-only checks of the observed workflow and named deployment; up to five durable polls one minute apart. | Wait while active; finish if already successful; bounded retry after a different blocking deployment terminates; otherwise actionable review. Never cancels another deployment or invokes a patch agent. |
| Configuration-blocked acknowledgement | Deterministic routing to an actionable acknowledgement-only notice for unsupported base, LXD permissions or unsupported Copilot model. | No speculative base migration, permission change, model change or repeated rerun. |
| FYI notification | Deterministic participation/cooldown checks and guarded comment. | Not a repair and not registered as a remediator. |
| LXD device-conflict recovery during validation | On `The device already exists` in the first bounded build-log read, run `snapcraft clean --use-lxd` and retry packing once. | Local validation housekeeping, not a GitHub failure classifier or source change. |
| Fork staging and PR submission | Prescribed Git/`gh` operations and commit checks. | Execution depends on remote state and permissions; it does not determine whether the proposed patch addresses the cause. |

## Validation registry and limits

The process wires these four deterministic validation strategies in order.
Checks depend on local tools/input/environment; “deterministic” does not mean
remote builds always succeed. All configured validators must report `passed`;
failure or unavailable evidence stops staging.

| Validator | Checks | Limits |
| --- | --- | --- |
| [`github-workflow`](../internal/features/validation/workflow_validator.go) | Parse all repository workflow YAML; reject remaining `actions/upload-artifact@v3`; run actionlint for syntax/expressions with external shellcheck/pyflakes execution disabled. Required failed workflow must remain present. | Does not run workflows, publish artifacts, verify permissions against GitHub, or resolve the versions behind arbitrary action commit SHAs. Files/reads are bounded; unsafe symlinks and YAML aliases fail closed. |
| [`snapcraft-architecture`](../internal/features/validation/architecture_validator.go) | When classification requires it, verify the specific project `architectures` versus workflow `--build-on` / `build-on` conflict. | A local architecture list plus opaque Snapcrafters CI build arguments cannot be certified. Removing the conflicting project list, or removing verifiable local flags, can satisfy the check. This is not a matrix build. When not required, no architecture-conflict check is claimed. |
| [`snapcraft-native-lxd`](../internal/features/validation/snap_build_validator.go) | `snapcraft pack --use-lxd`, retain resulting snap, and `snapcraft test` when root `spread.yaml` exists. | Native amd64 only; existing one-time LXD device-conflict cleanup/retry remains. |
| [`desktop-entry`](../internal/features/validation/desktop_validator.go) | Extract `meta/gui/*.desktop` and `usr/share/applications/*.desktop` from the **built snap**, reject duplicate keys, then run desktop-file-validate. | A classifier-required desktop repair must produce an entry to validate. At most 100 bounded regular entries are accepted; generated entries are checked, not just repository templates. This does not test application launch behaviour. |

Workflow and desktop checks run for every proposed patch; the architecture-conflict
check is required only for that diagnosed failure. This also catches an agent
introducing an invalid workflow or desktop file while fixing another problem.
The [runner tool contract](hermes-runner.md#failure-specific-validation-tools)
requires actionlint, squashfs-tools and desktop-file-utils in addition to Snapcraft.
An older runner or missing tools fails preflight rather than silently using native
packing as a substitute. No tools are auto-installed by the harness.

Process wiring selects `amd64`. There is no failed-job architecture inference or
matrix validation. `UnvalidatedArchitectures` is currently initialized empty, not
populated from the workflow matrix. An empty list therefore does **not** prove
that all target architectures were tested.

A successful native pack alone does not validate GitHub workflow syntax, action
permissions, job timeouts, remote Launchpad behaviour, store uploads, publishing,
version-sync scripts or website deployment. Workflow syntax now has its own check;
the other execution-level limits remain. The Audacity incident demonstrated
this directly: a passing amd64 build did not justify a timeout edit for an arm64
Snapcraft service failure.

## Omissions and priorities

1. **Remaining failure-specific validation:** full architecture matrix testing,
   release/store checks, website deployment and version-sync behaviour are still
   not reproduced. Current workflow/static/desktop checks do not certify these.
2. **Causal verification:** there is no general reproduce-before / verify-after
   requirement. Agent verification strings are claims; the harness's build result
   is independent evidence, but not evidence that the original defect was fixed.
3. **No justified repair:** the no-patch path already exists. However, the result
   contract does not provide a rich escalation/reclassification outcome such as
   “still transient,” “credentials required,” or “external service blocked.”
4. **Deterministic repairs:** none are registered. Only add narrow, evidence-backed
   transformations with exact preconditions and validators; do not turn a missing
   artifact, compiler error or external outage into a generic automated edit.
5. **External CI:** workflow validation does not execute a referenced composite
   action/reusable workflow. Unverifiable external architecture arguments fail
   closed; they are not labelled repaired by a successful local pack.
6. **Lifecycle cleanup:** a new classifier result does not automatically invalidate
   an existing proposal. Fork branch/worktree cleanup and revalidation of old
   proposals are not represented as a complete lifecycle here.
7. **Configuration breadth:** fork owner is currently wired to `clwsgruk`, validation
   architecture to `amd64`, and the remediation loop to three total iterations.
   These are implementation constants, not per-failure adaptive policy.

The [90-day classifier audit](classifiers.md#90-day-organisational-failure-audit)
records the older `triage-v6` gaps that motivated these classifiers and validation
gates. There are still no deterministic source-editing remediators.

## Source map

- [Agent eligibility and invocation](../internal/features/remediation/agent_remediator.go)
- [Registry and ownership](../internal/features/remediation/remediator.go)
- [Durable remediation lifecycle](../internal/features/maintenance/remediation_workflow.go)
- [Fork staging and approval revalidation](../internal/features/remediation/stager.go)
- [Recovery guards](../internal/features/recovery/rerunner.go)
- [Validator registry](../internal/features/validation/validator.go)
- [Process wiring](../cmd/snapcrafters-monitor/server_commands.go)
