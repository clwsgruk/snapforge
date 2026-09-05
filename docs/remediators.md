# Remediators and recovery actions

Implementation baseline: `33686a5` (2026-09-05). This is an inventory of what
exists, not a catalogue of proposed capabilities. See the [pipeline](dbos-pipeline.md)
and [classifiers](classifiers.md) for the preceding decision stages.

## Registered remediators

There is exactly **one** implementation in the
[remediator registry](../internal/features/remediation/registry.go).

| ID / implementation | Determinism | Eligibility | Result |
| --- | --- | --- | --- |
| `agent` / `AgentRemediator` | Non-deterministic model-generated repair; eligibility is deterministic. | Authoritative **non-transient** classification with confidence `>= 0.80`; runner configured. | Agent edits a checkout and returns a summary, verification claims, log and optional patch. |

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
    Gate -->|Yes| Existing{"Unresolved proposal already exists?"}
    Existing -->|Yes| Hold["Return existing approval/submission state"]
    Existing -->|No| Base["Resolve current upstream default branch and SHA"]
    Base --> Agent["Isolated agent edits exact checkout"]
    Agent --> Patch{"Patch produced?"}
    Patch -->|No| NoChange["Persist log; no-change-required"]
    Patch -->|Yes| Validate["All configured validators must pass"]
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

## Deterministic operations that are not registered remediators

| Operation | Determinism and guards | Limits |
| --- | --- | --- |
| Failed-job rerun (`recovery.Rerunner`) | Rule-driven; rereads repository/run/attempt/head SHA and requires a completed failure. A later attempt means no duplicate request. | One automatic rerun per finding; subsequent transient failures require operator confirmation. External success is not guaranteed. No source edit or agent. |
| Operator full-workflow rerun | Rule-driven, explicitly requested; retains attempt/head guards and allows failed or cancelled workflows. | Separate control attached to failed automatic-rerun executions, not a blanket automatic retry. |
| Unsupported-base acknowledgement | Deterministic routing to an acknowledgement-only action. | No base migration or build-service modification. |
| FYI notification | Deterministic participation/cooldown checks and guarded comment. | Not a repair and not registered as a remediator. |
| LXD device-conflict recovery during validation | On `The device already exists` in the first bounded build-log read, run `snapcraft clean --use-lxd` and retry packing once. | Local validation housekeeping, not a GitHub failure classifier or source change. |
| Fork staging and PR submission | Prescribed Git/`gh` operations and commit checks. | Execution depends on remote state and permissions; it does not determine whether the proposed patch addresses the cause. |

## Validation is narrower than “the failure is fixed”

The only wired validator is
[`snapcraft-native-lxd`](../internal/features/validation/snap_build_validator.go).
It runs `snapcraft pack --use-lxd`, retains the resulting snap, and runs
`snapcraft test` only when the checkout has a root `spread.yaml`. All configured
validators must report `passed`; a failed or unavailable validator stops staging.

Process wiring selects `amd64`. There is no failed-job architecture inference or
matrix validation. `UnvalidatedArchitectures` is currently initialized empty, not
populated from the workflow matrix. An empty list therefore does **not** prove
that all target architectures were tested.

A successful native pack does not validate GitHub workflow syntax, action
permissions, job timeouts, remote Launchpad behaviour, store uploads, publishing,
version-sync scripts or website deployment. The Audacity incident demonstrated
this directly: a passing amd64 build did not justify a timeout edit for an arm64
Snapcraft service failure.

## Omissions and priorities

1. **Failure-specific validation:** choose checks from the changed files and
   actual failure phase. Workflow edits need workflow validation; release errors
   need appropriate non-publishing checks; architecture failures need that
   architecture or an explicit “unvalidated” state.
2. **Causal verification:** there is no general reproduce-before / verify-after
   requirement. Agent verification strings are claims; the harness's build result
   is independent evidence, but not evidence that the original defect was fixed.
3. **No justified repair:** the no-patch path already exists. However, the result
   contract does not provide a rich escalation/reclassification outcome such as
   “still transient,” “credentials required,” or “external service blocked.”
4. **Deterministic repairs:** none are registered. Only add narrow, evidence-backed
   transformations with exact preconditions and validators; do not turn a missing
   artifact, compiler error or external outage into a generic automated edit.
5. **Human-confirmed low confidence:** the classifier-review path preserves
   confidence while setting authority. A human-confirmed non-transient result
   below 0.80 can have no eligible remediator. Authority and model confidence need
   a deliberate operator-override contract.
6. **Lifecycle cleanup:** a new classifier result does not automatically invalidate
   an existing proposal. Fork branch/worktree cleanup and revalidation of old
   proposals are not represented as a complete lifecycle here.
7. **Configuration breadth:** fork owner is currently wired to `clwsgruk`, validation
   architecture to `amd64`, and the remediation loop to three total iterations.
   These are implementation constants, not per-failure adaptive policy.

The [90-day classifier audit](classifiers.md#90-day-organisational-failure-audit)
distinguishes missing recognition of external failures from failures that might
actually justify a repository repair. Its recommendations are not implemented
remediators.

## Source map

- [Agent eligibility and invocation](../internal/features/remediation/agent_remediator.go)
- [Registry and ownership](../internal/features/remediation/remediator.go)
- [Durable remediation lifecycle](../internal/features/maintenance/remediation_workflow.go)
- [Fork staging and approval revalidation](../internal/features/remediation/stager.go)
- [Recovery guards](../internal/features/recovery/rerunner.go)
- [Validator registry](../internal/features/validation/validator.go)
- [Process wiring](../cmd/snapcrafters-monitor/server_commands.go)
