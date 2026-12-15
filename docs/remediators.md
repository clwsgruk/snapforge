# Repair and validation

An authoritative source defect can trigger [automatic repair](data-branch.md#scan-coverage-and-claims).
The monitor or operator decision calls [repair.yml](../.github/workflows/repair.yml)
with the committed operation ID. [Admission](../internal/repair/worker_admission.go)
checks the owner, finding, observation, classification and any decision.

## Agent repair lifecycle

```mermaid
flowchart TD
    Claim[Admit repair] --> Agent[Run OpenCode]
    Agent -->|Safe patch| Validate[Validate exact tree]
    Agent -->|No change or no usable patch| Report[Record outcome]
    Validate -->|Rejected with rounds left| Agent
    Validate -->|Exhausted or unavailable| Report
    Validate -->|Passed| Publish[Publish validated candidate]
    Publish --> Stage[Stage on fork]
    Stage -->|Skipped or failed| Report
    Stage -->|Confirmed commit| Review[Review staged diff]
    Review -->|Approve| PR[Open or reuse PR]
    Review -->|Revise| Claim
    Review -->|Decline| Report
```

- **Initial repair** pins the default branch base separately from the failed
  workflow head. For agent diagnoses, the prompt includes digest-verified
  classifier evidence. The worker has 300 minutes from setup and reserves
  45 for validation.
- **Validation rejection** feeds the complete patch and bounded diagnostics
  into the next round. Three rounds cover the repair and its revisions.
  A revision restores the predecessor’s base, workflow and patch with operator guidance.
- **Format correction** gets one fresh session for a missing or malformed result.
  The checkout becomes read-only. Both sessions share the round deadline.
- **No change needed** requires an explicit `no-change` and an unchanged checkout.
  It ends the repair without staging or retry. Later CI determines resolution.
- **Operator retry** creates a linked repair with a fresh budget.
  [Review or retry a repair](dashboard.md#review-or-approve-a-repair)

The host derives the patch including new files. The [result](../internal/operation/schemas/remediate.json)
supplies the summary, Conventional Commit PR title and ordered commit plan.
Each changed path belongs to exactly one commit. The worker wraps messages
to 99 columns before deriving the branch identity.

[Staging](../internal/repair/stager.go) verifies the published tree, base and
commit plan, reuses a matching branch and records the exact comparison.
Approval rechecks the current base and fork commit. The [PR template](../internal/action/pull_request_body.go)
explains the problem, cause, fix and suggested test separately from recorded
verification. It mentions `@snapcrafters/reviewers` once and collapses metadata.
Older proposals use fallback text. Existing PR descriptions stay intact.

## Runner prerequisites

[Agent setup](actions-pipeline.md#worker-revisions) builds the local image.
The [repair profile](../internal/agent/container/opencode.json) uses OpenRouter
`z-ai/glm-5.3`. OpenCode writes `/output/result.json` for host validation.
See [credential isolation](safety-model.md#evidence).

Native validation needs Ubuntu 26.04, KVM, LXD and a working VM agent.
The [setup script](../internal/agent/validation-vm.sh) pins Snapcraft and verifies Spread.
The [VM runner](../internal/validation/lxd.go) clones the stopped template, streams
the candidate and pinned ancestry, and returns verified results and bounded logs.
Setup failure records a worker error. An unavailable check during repair
records `validator-unavailable`.

## Validation

Every [repair round with a candidate](../internal/repair/repair_iteration.go) requires
[all four validators](../internal/operation/repair_validation.go) to pass.

| Validator | Scope |
| --- | --- |
| [github-workflow](../internal/validation/workflow_validator.go) | Parse workflows, check required workflow presence and run actionlint without shellcheck or pyflakes. |
| [snapcraft-architecture](../internal/validation/architecture_validator.go) | Check explicit project architectures against verifiable workflow build arguments. |
| [snapcraft-native-lxd](../internal/validation/snap_build_validator.go) | Pack on amd64 with LXD and run applicable audited Spread suites on the snap. |
| [desktop-entry](../internal/validation/desktop_validator.go) | Require at least one desktop entry in the built snap and lint the extracted entries. |

Native tests support audited `snapcraft-test.yaml` and `spread.yaml` configurations.
Unsupported host substitutions, allocators or launchers require manual review.
A device conflict allows one clean and retry. Built snaps are temporary.
Check failure reproduction, other architectures and deployment separately.

For exported `meta/gui/*.desktop` launchers, use `Icon=${SNAP}/path/to/icon.png`
for snap-relative paths. The validator substitutes an absolute mount path in a
lint copy, including matching templates in `usr/share/applications`.
[Desktop integration](https://snapcraft.io/docs/reference/development/yaml-schemas/the-snap-format/#desktop-files)

## Recovery and support operations

Check the owning workflow first. For **Decision** runs use the [dashboard resume controls](dashboard.md#retry-dismiss-or-resume)
when offered. A new producing attempt must [come from the operator App](../internal/ledger/direct_origin.go).
Only the reserving attempt can run the repair agent.

For **Monitor** runs, use the following recovery steps.

| Situation | Action |
| --- | --- |
| Upload succeeded, publication interrupted | Rerun the failed publisher job with the original handoff. |
| Validation accepted, staging failed or skipped | Restore any missing [fork token](target-credentials.md). Rerun only **Stage** while the [candidate](data-branch.md#validated-repair-candidate-bundles) remains valid. Check the fork first if the push was uncertain. |
| Repair lost before publication | Check [maintenance recovery](observability.md#recover-an-interrupted-run). Use **Retry repair** if offered. |
| Candidate needs edits | Use **Request agent revision** and provide guidance. |

Rerun an individual Monitor job in Actions or use its database ID in the CLI.

```sh
gh run view RUN_ID --repo clwsgruk/snapforge --json jobs --jq '.jobs[] | {name, databaseId}'
gh run rerun --repo clwsgruk/snapforge --job JOB_ID
```
