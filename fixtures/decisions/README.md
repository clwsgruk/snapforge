# Decision fixtures

Each numbered directory is a deterministic case consumed by
`internal/features/decision/service_test.go`:

- `classification.json` is classifier output or a monitor finding;
- `state.json`, when present, fixes retry/dedupe history;
- `expected.json` is the required subset of the resulting action plan.

The matrix covers transient reruns, exhausted budgets, malformed and generic
evidence, six-hour retries, disabled workflows, notifications, inventory,
remediation, testing comments, and Promotion workflows.

Verify it with:

```bash
go test ./internal/features/decision
```
