# Remediators and recovery actions

## Registered remediators

The [registry](../internal/features/remediation/registry.go) contains one remediator:

| ID | Determinism | Eligibility | Output |
| --- | --- | --- | --- |
| `agent` / `AgentRemediator` | Non-deterministic repair; deterministic admission | Authoritative non-transient classification at confidence `>= 0.80`, writes enabled, runner and required validation available | Edited checkout, summary, verification claims, log and optional patch |

There are no deterministic source-editing remediators. Selection requires exactly
one match; zero or multiple matches fail. Process wiring uses the first profile
with remediation capability, independently of classification-profile selection.
Models are not selected by failure type.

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
    Validate -->|Fail| Stop["Stop; no staging or PR"]
    Validate -->|Pass| Stage["Commit/push fork branch; persist proposal"]
    Stage --> Review["Human review"]
    Review -->|Reject| Done
    Review -->|"Revise; maximum 3 iterations"| Agent
    Review -->|Approve| Check{"Bound commits unchanged?"}
    Check -->|No| Stop
    Check -->|Yes| PR["Reuse or open ready-for-review PR"]
```

The base is the current default-branch SHA, resolved once per remediation workflow;
it need not equal the failed run's head. Fork owner is `clwsgruk`; the loop permits
three total iterations. There is no automatic rebase/reapproval.

The agent receives finding and classification summaries/evidence, an observation
reference, base SHA and optional human guidance—not necessarily full failed-job
logs or an accessible observation URL. The runner derives the patch from the
worktree. Agent containers have no GitHub credentials; staging and PR operations
belong to the authenticated harness.

Required validators are unioned across jobs and preserved through human decisions.
Missing capabilities/tools produce `validation-unavailable` before admission;
preflight repeats before each agent invocation. See the
[runner contract](hermes-runner.md#failure-specific-validation-tools) and
[approval guards](safety-model.md#remediation-and-pull-requests).

## Recovery and support operations

These operations are deterministic procedures, not registered source remediators.
Their success depends on external state.

| Operation | Behaviour / guard |
| --- | --- |
| Failed-job rerun | One automatic rerun per finding; reread exact attempt/head and require completed failure. Further reruns require confirmation; a later attempt prevents duplicates. |
| Operator full rerun | Explicit control on a failed automatic-rerun execution; permits failed/cancelled runs with attempt/head guards. |
| Pages recovery | Up to five read-only status checks, one minute apart; finish, retry or review according to [deployment state](classifiers.md#pages-state-aware-recovery). Never cancel or patch. |
| Configuration blocker | Acknowledgement-only notice for unsupported base, LXD permissions or Copilot model; no automatic configuration edit. |
| FYI notification | Participation and cooldown checks before a comment; see [safety](safety-model.md#participation-aware-notifications). |
| LXD device-conflict cleanup | On `The device already exists` in the first bounded validation log, run `snapcraft clean --use-lxd` and retry packing once. |
| Fork staging / PR submission | Apply patch, commit/push and revalidate bound commits; staging alone does not create a PR. |

## Validation

Four deterministic strategies run in order. All must report `passed`; failure or
unavailable evidence stops staging. The architecture check runs only when required;
workflow, native build and desktop checks apply to every patch.

| Validator | Checks | Limits |
| --- | --- | --- |
| [`github-workflow`](../internal/features/validation/workflow_validator.go) | Parse workflow YAML; reject `actions/upload-artifact@v3`; run actionlint with shellcheck/pyflakes disabled; retain the required failed workflow | Does not execute workflows, verify GitHub permissions or resolve arbitrary action SHAs. Bounded reads; escaping symlinks and YAML aliases fail closed. |
| [`snapcraft-architecture`](../internal/features/validation/architecture_validator.go) | Check project `architectures` against workflow `--build-on` / `build-on` | Not a matrix build. Opaque external CI arguments with a local architecture list fail closed; removing the list or verifiable conflicting flags can pass. |
| [`snapcraft-native-lxd`](../internal/features/validation/snap_build_validator.go) | `snapcraft pack --use-lxd`; retain snap; run `snapcraft test` when root `spread.yaml` exists | Native amd64 only; one device-conflict cleanup/retry |
| [`desktop-entry`](../internal/features/validation/desktop_validator.go) | Extract `meta/gui/*.desktop` and `usr/share/applications/*.desktop` from the built snap; reject duplicate keys; run desktop-file-validate | At most 100 bounded regular entries. A required desktop repair must produce an entry. Does not test application launch. |

## Limits

- No general reproduce-before/verify-after requirement. Agent verification text
  is a claim; a passing native build alone does not prove the original cause fixed.
- No full architecture matrix, failed-job architecture inference, external CI,
  store/publishing, Pages or version-sync execution validation.
  Empty `UnvalidatedArchitectures` does not prove all targets were tested.
- No structured no-patch escalation such as “still transient” or “credentials
  required”; the no-patch result is `no-change-required`.
- Classification changes do not invalidate proposals. Branch/worktree cleanup
  and automatic proposal revalidation are not a complete lifecycle.

Source: [agent](../internal/features/remediation/agent_remediator.go),
[workflow](../internal/features/maintenance/remediation_workflow.go),
[staging](../internal/features/remediation/stager.go),
[rerun guards](../internal/features/recovery/rerunner.go),
[process wiring](../cmd/snapcrafters-monitor/server_commands.go).
