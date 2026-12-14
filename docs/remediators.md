# Repair and validation

Snapforge reserves a repair for an open, authoritatively classified source defect.
The owning monitor or operator decision calls [`repair.yml`](../.github/workflows/repair.yml)
with the committed operation ID and revision guidance, if any. Admission checks the
signed reservation, owner, observation, classification and decision. An initial
repair resolves the target default-branch SHA and records the failed workflow head
separately. A revision uses the predecessor's verified base, workflow and patch.

An explicit `no-change` result with an unchanged checkout records **No change needed**
and the agent’s explanation. It ends the repair without staging or a retry. Subsequent
CI observations determine whether the finding is resolved.

## Agent repair lifecycle

```mermaid
flowchart TD
    Claim["Admit committed repair"] --> Agent["Run OpenCode"]
    Agent -->|Public-safe patch| Validate["Validate exact tree"]
    Agent -->|No patch, unavailable, or withheld| Report["Publish outcome"]
    Validate -->|Rejected with budget remaining| Agent
    Validate -->|Budget exhausted or validator unavailable| Report
    Validate -->|Passed| Publish["Publish validation, patch and logs"]
    Publish --> Stage["Stage exact tree on the fork"]
    Stage -->|Missing credential or failed| Report
    Stage -->|Verified fork commit| Review["Operator reviews the staged diff"]
    Review -->|Approve| PR["Open or reuse the approved PR"]
    Review -->|Revise| Claim
```

Repairs have three rounds shared with revisions. A rejected candidate passes its
complete patch and bounded validator diagnostics to the next round. The overall
worker budget is 300 minutes from runner setup and reserves 45 minutes for
validation. A failed agent image build records a worker error. Missing OpenRouter
credentials, provider refusal or outage, missing patches, unavailable validators
and time exhaustion have distinct outcomes.

For an agent-classified failure, repair admission reads the completed classifier sessions
from the signed data revision and verifies each file against its published digest.
Their diagnoses and failed-job evidence accompany the finding in the repair prompt.
If OpenCode omits its result or the JSON fails validation, the worker gives it one fresh session
to correct the result. It receives the same checkout mounted read-only, a bounded diagnostic
and a private copy of any rejected JSON. Both sessions share the round's deadline.

OpenCode returns a summary, Conventional Commit PR title and an ordered commit
plan with subject, body and exact paths. The host derives the Git patch, including
added files. The worker requires complete path coverage and wraps commit messages
to 99 columns before deriving the fork branch identity. Staging checks the exact
tree, base and commit plan, reuses a matching deterministic branch, and publishes
an immutable comparison. A stage or publish rerun uses the committed candidate.
The later approval is a separate decision that rechecks the live base and fork
commit before opening or reusing the PR.

New PRs explain the issue and its cause, link to the failed workflow or issue
and relevant upstream changes, describe the fix, and give a check with an expected
result. Snapforge mentions `@snapcrafters/reviewers` once and puts identifiers and
commit links in a collapsed section. Suggested tests are separate from recorded
verification. Older proposals fall back to the finding, PR title and local build
instructions. Reusing a PR preserves its existing description.

## Runner prerequisites

The job builds the OpenCode image from the run’s controller checkout and
starts it using its local image ID. The Go entrypoint, `snapforge-agent run`,
reads the task and launches the pinned OpenCode executable with the repair or
triage profile. For classification it validates the final text and can make
one tool-free correction. For repair it collects usage while OpenCode writes
`/output/result.json`. The host validates the result after the container exits.
Repair uses OpenRouter’s `z-ai/glm-5.3`. The prompt includes
Snapcraft and snapd documentation, the built-in interface implementations, and the snapd
and AppArmor maps for focused research. The `repair-agent` environment supplies the OpenRouter key.
One non-root Docker container uses a read-only key file, read-only root and
`.git`, and direct outbound HTTPS. Repair tools can read public CI documentation
and Git history. The key and other private working files are cleaned up with
the job. The controller, publisher and target-write credentials stay in their
own steps or jobs. See the [runtime safety model](safety-model.md#evidence).

Native validation needs an Ubuntu 26.04 hosted runner with KVM, LXD and a
functional VM agent. Each build clones an isolated stopped VM template, streams
the candidate tree and pinned Git ancestry, and returns verified results and
bounded logs. The guest has its own network and receives no provider or target
credentials. The production template pins Snapcraft and verifies the bundled
Spread executable. Validator unavailability within a repair reports
`validator-unavailable`. A failed runner setup reports a worker error. See
the [VM launcher](../internal/agent/validation-vm.sh).

## Validation

All four validators must pass.

| Validator | Checks |
| --- | --- |
| `github-workflow` | Parses workflows, retains the failed workflow, and runs actionlint with shellcheck and pyflakes disabled. |
| `snapcraft-architecture` | Checks explicit project architectures against verifiable workflow build targets. |
| `snapcraft-native-lxd` | Packs the snap on amd64 with the LXD provider and runs applicable audited Spread suites against the packed snap. |
| `desktop-entry` | Checks bounded regular desktop entries from the built snap and requires one for desktop repairs. |

Native validation accepts supported `snapcraft-test.yaml` and `spread.yaml`
configurations. It validates task files and generates the isolated backend.
Unsupported host substitutions, allocators or launchers require manual review.
A device-conflict diagnostic allows one clean and retry. Built snaps are temporary.
The suite covers the repaired candidate and its supported build paths. Original
failure reproduction, other architectures and external deployment remain out of
scope for the suite.

For path-valued icons in exported `meta/gui/*.desktop` launchers, use a canonical
`Icon=${SNAP}/path/to/icon.png`. Snapd expands this prefix when it installs the
launcher. The desktop validator substitutes an absolute mount path in a lint
copy, including when Snapcraft keeps the same template in `usr/share/applications`.
[Snap desktop integration](https://snapcraft.io/docs/reference/development/yaml-schemas/the-snap-format/#desktop-files)

The publisher keeps redacted activity and validator logs, eligible rejected-round
patches, and the exact validated patch in durable evidence. An unsafe exact patch
is withheld and cannot stage. Raw provider transcripts and built snaps stay
private. See the [candidate format](data-branch.md#validated-repair-candidate-bundles).

## Recovery and support operations

| Situation | Action |
| --- | --- |
| Repair evidence uploaded, publication interrupted | Rerun the failed publisher job with the original handoff. |
| Validation accepted, staging failed | Rerun only **Stage**. The worker rechecks the current claim, candidate, base and fork. |
| Staging skipped for missing target credential | After restoring the target credential, rerun only **Stage** while the committed validation evidence remains valid. |
| Repair cancelled or lost before durable evidence | Wait for maintenance to close the abandoned operation. Use the dashboard retry control if offered. It creates a linked repair with a fresh budget. |
| Candidate needs changes | Use **Revise** on the review card and provide guidance. The remaining rounds are shown on the operation. |

In Actions, choose the individual job's rerun control. With the GitHub CLI, use
the job's database ID from the run.

```bash
gh run view RUN_ID --repo clwsgruk/snapforge --json jobs --jq '.jobs[] | {name, databaseId}'
gh run rerun --repo clwsgruk/snapforge --job JOB_ID
```

Only the reserving attempt can call the model. See
[dashboard operations](dashboard.md#operations-interface) for the operator path.
