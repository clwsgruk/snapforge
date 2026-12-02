# CLI conventions

Use `snapforge --help` and `snapforge <group> <command> --help` to see the installed worker's contract. The service starts with `snapforge-dashboard --config PATH`.

## Commands and inputs

- Name commands for their effect, such as `agent pull` and `repair stage`. Keep one subcommand level and at most ten top-level entries including help and version.
- Give phases with different permissions their own entry point. Pass a committed operation ID when the worker can read its inputs from signed state.
- Use descriptive long flags, `--output` for a file and `--output-dir` for a directory. Document required inputs, defaults, environment variables and private work paths in help.
- Resolve invocation flags before environment, configuration and defaults. Read Actions metadata from the job environment and preserve the producing attempt on replay. Keep credentials in the step or private mount that uses them.

## Output and release compatibility

- Use plain UTF-8 and ISO 8601 timestamps. Keep stdout and GitHub outputs machine-readable. Send concise redacted diagnostics to stderr. Interactive output honors `NO_COLOR` and redirected streams.
- The scan worker reports GitHub request counts on stderr. `--quiet` suppresses counts and preserves errors. The dashboard uses UTC RFC 3339 logs and supports `--quiet` for errors only.
- Check command help, exit behavior, artifact schemas and step output names against the calling workflows and native guest. Release a compatible worker and verify its checksum before a workflow uses new syntax.
