# Preface

Use these rules for the `snapforge` worker, `snapforge-agent` container entrypoint,
`snapforge-dashboard` launcher and their workflow and guest callers.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Command families

Keep each worker command family in one production file under `cmd/snapforge`. Commands bind
flags and compose dependencies. Put implementation in the owning capability. Name commands for
their effect, such as `repair stage`. Use one subcommand level and at most ten top-level
entries, including help and version.

## §2 - Inputs and permissions

Give phases with different permissions their own entry points. Pass a committed operation ID
when the worker can read its inputs from signed state. Use descriptive long flags, `--output`
for a file and `--output-dir` for a directory. Document required inputs, defaults, environment
variables and private work paths in command help.

Resolve flags first, then environment, configuration and defaults. Read Actions metadata from
the job environment. Preserve the producing attempt on replay and read credentials only in the
owning step or private mount. [Runtime boundaries](../../.kb/runtime-boundaries.md)

## §3 - Output contracts

Use plain UTF-8 and ISO 8601 timestamps. Keep stdout and GitHub step outputs machine-readable.
Send concise redacted diagnostics to stderr, including the scan worker’s GitHub request count.
Honor `NO_COLOR` and redirected streams in interactive output. The dashboard logs in UTC RFC
3339 and supports `--quiet` for errors only.

## §4 - Caller compatibility

Check help, exit behavior, artifact schemas and step output names against the calling workflows
and native guest. Land worker syntax and workflow caller changes in the same commit. Verify the
installed worker reports that revision in `snapforge version`.
[Workflow entry points](../../docs/architecture.md#github-actions-contracts) ·
[Worker revisions](../../docs/actions-pipeline.md#worker-revisions)

## §5 - Workflow and worker responsibilities

Use Actions YAML to declare jobs, dependencies, permissions and artifact handoffs. Keep
classification, routing and interpretation of operation results in the owning Go capability.
Expose its decision through a worker command so workflow expressions and shell steps can
consume the result directly. For example, `state plan-monitor` emits the repair and effect
matrices, and the monitor workflow schedules a job for each entry.
[Monitor workflow](../../.github/workflows/monitor.yaml) ·
[Package ownership](../../internal/.kb/backend-development.md)
