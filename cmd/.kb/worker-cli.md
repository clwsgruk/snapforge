# Preface

Apply to [commands](../../docs/cli-guidelines.md), launchers, workflows and guest callers.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Command families

Use one production file per command family in `cmd/snapforge`. Bind flags and
wire dependencies there. Name commands by effect, such as `repair stage`.
Keep one subcommand level and at most ten top-level entries including help and version.

## §2 - Inputs and permissions

Separate phases with different permissions. Prefer committed operation IDs for
signed inputs. Use descriptive long flags, `--output` for files and `--output-dir`
for directories. Explain required inputs, defaults, environment and private paths in help.

Resolve flags, environment, configuration and defaults in that order. Read Actions
metadata from the job environment. Preserve the producing attempt on replay.
Follow [credential boundaries](../../.kb/runtime-boundaries.md).

## §3 - Output contracts

Use UTF-8 and ISO 8601 timestamps. Keep stdout and step outputs machine-readable.
Send concise redacted diagnostics and the scan request count to stderr.
Respect `NO_COLOR` and redirection. Dashboard logs use UTC RFC 3339 and
`--quiet` for errors only.

## §4 - Caller compatibility

Check help, exits, artifact schemas and step outputs against [workflow callers](../../docs/actions-pipeline.md#workflow-roles)
and the native guest. Commit syntax and caller changes together.
Verify the installed revision with `snapforge version`.

## §5 - Workflow and worker responsibilities

Declare jobs, dependencies, permissions and handoffs in YAML. Keep policy and
result interpretation in the [owning Go package](../../internal/.kb/backend-development.md).
Expose decisions as worker outputs, as `state plan-monitor` does for the
[monitor matrices](../../.github/workflows/monitor.yaml).
