# Snapforge CLI conventions

Apply these conventions when adding or changing a command, a workflow
invocation, or a launcher. The worker's callers include GitHub Actions,
the provider gateway launcher and the validation guest. The dashboard is
a single-purpose service and starts with `snapforge-dashboard --config PATH`.

## Commands and help

- Name executable commands with verbs. Add the object when it makes the
  effect clearer, as in `serve-gateway`.
- Group commands around the object or workflow the caller recognizes.
  Allow one level of subcommands. Keep the worker's first-level help to
  ten entries including `help` and `version`.
- Expose phases with different effects or credentials as separate commands.
  Give admission, execution, normalization and reconciliation their own
  entry points when the workflow runs them separately.
- Support `--help` at every level, including groups. Use the same terms as
  the dashboard and workflow documentation. Describe the object, effect,
  required inputs and defaults in command help. Document `--help` as the
  canonical spelling. Cobra's `-h` remains an intentional compatibility
  exception. The worker also accepts `help` followed by a complete command
  path.

## Inputs

- Prefer descriptive long flags, accepting a space before the value.
  Reserve positionals for objects whose meaning is clear from the command.
  For lists, use a repeatable singular flag or a comma-separated plural flag.
- Name paths by their role. Use `--output` for a file and `--output-dir`
  for a directory. Distinguish the target repository from the controller
  repository when a command can refer to both.
- Read standard Actions run metadata from the Actions environment. Keep
  explicit run overrides for replay and respect workflow-specific
  provenance. Scan discovery treats an omitted or empty `--manifest-input`
  as fresh discovery. A nonempty path must identify a valid manifest for the
  same scan and must be accompanied by an explicit positive `--run-attempt`
  identifying the original attempt.
- Use flags for invocation-specific choices. For settings that support
  multiple sources, resolve explicit flags, documented environment variables,
  explicit configuration, then defaults. Document the inputs each command
  reads. Provide deterministic artifact paths within a job work directory.
- Carry dispatch identity and intent in a typed request when multiple phases
  consume them. Verify the request against the trusted published state where
  authorization is required. Read credentials from the owning step's
  environment or mounted secret file.

## Output and compatibility

- Keep errors concise, actionable and redacted. Send diagnostics to stderr.
  Keep stdout, JSON artifacts and GitHub step outputs suitable for their
  callers. Use ISO 8601 for exact timestamps and stable exit behavior.
- Preserve machine-facing output keys, artifact schemas and provenance
  when changing command syntax. Check workflow YAML, release pins, shell
  launchers and VM calls before retiring a command. Ship compatible
  binaries before switching workflow invocations.
- Use plain text for CI. Any interactive formatting must preserve meaning
  without color, honor `NO_COLOR`, and leave redirected output free of
  terminal escapes and progress rewrites.
- The worker reports GitHub request counts on stderr for `scan discover` and
  `scan collect`, including their legacy forms. Pass `--quiet` to suppress
  these counts while keeping errors, artifacts, and GitHub step outputs.
- The dashboard logs to stderr in plain text with UTC RFC 3339 timestamps.
  Pass `--quiet` to keep only error-level logs, including startup failures and
  HTTP server errors.
