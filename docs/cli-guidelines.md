# CLI conventions

Use `snapforge --help` to list worker command groups and `snapforge version`
to identify the source revision of the installed worker.

## Commands and inputs

Run `snapforge <group> <command> --help` for inputs, environment variables and
defaults. For example, `snapforge repair stage --help` describes staging a
validated repair. The dashboard starts with `snapforge-dashboard --config PATH`.

## Output and workflow compatibility

Worker commands write machine-readable results to stdout and diagnostics to
stderr. The scan worker reports its GitHub request count on stderr. Use
`snapforge-dashboard --quiet --config PATH` for error-only dashboard logs.
When changing an entry point, consult the [CLI rules](../cmd/.kb/worker-cli.md)
and the [workflow entry points](architecture.md#github-actions-contracts).
