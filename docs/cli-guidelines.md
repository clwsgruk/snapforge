# Snapforge commands

| Binary | Where it runs | Inspect |
| --- | --- | --- |
| [snapforge](../cmd/snapforge) | Actions worker | `snapforge --help` · `snapforge version` |
| [snapforge-agent](../cmd/snapforge-agent) | OpenCode container | `snapforge-agent version` |
| [snapforge-dashboard](../cmd/snapforge-dashboard) | Operator host | `snapforge-dashboard --help` |

Use `snapforge <group> <command> --help` for inputs and defaults.
From a [development checkout](../README.md#development), inspect staging without running it.

```sh
workshop exec snapforge-dev -- go run ./cmd/snapforge repair stage --help
```

Worker results go to stdout or GitHub step outputs. Diagnostics, including the scan
request count, go to stderr. For error-only [dashboard logs](dashboard.md#configuration-and-startup),
pass `--quiet`.

[Workflow callers](actions-pipeline.md#workflow-roles) · [CLI change rules](../cmd/.kb/worker-cli.md)
