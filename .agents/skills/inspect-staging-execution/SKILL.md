---
name: inspect-staging-execution
description: Diagnose a Snapforge staging execution from its dashboard URL or DBOS execution ID by collecting the API-visible execution graph, artifacts, runtime identity, and optional matching service logs. Use for confusing statuses, timestamps, parent-child relationships, missing actions or artifacts, apparent concurrency, rerun behavior, and distinguishing application errors from expected workflow outcomes. Do not use to mutate, rerun, cancel, approve, or deploy.
---

# Inspect a staging execution

For a DBOS execution on `snapforge-staging`, run the [read-only collector](scripts/collect.py) with tailnet access.

```bash
./.agents/skills/inspect-staging-execution/scripts/collect.py '<execution URL or ID>'
```

Follow stored parent and child IDs. Compare each execution's timestamps, status, outcome and artifact metadata with its linked GitHub attempt. Add `--include-logs` for up to 200 matching service-log lines. Report the timeline, the evidence for the diagnosis and any unresolved gap. Keep the database and service read-only. For a `gha` operation, start with [the monitor and its signed receipts](../../../docs/observability.md).
