# Classification regression fixtures

Each version-1 JSON case supplies synthetic failed-job logs, annotations,
or acquisition errors. The replay collects those inputs from a
fake GitHub gateway, redacts the observation and runs the classifier. It checks
the diagnosis, matches, excluded jobs, agent use, recovery constraints and
validators. Add a replay for behavior that depends on the collection path, such
as distinguishing a GitHub annotation from identical text in an untrusted log.
Exercise individual signatures and recovery decisions in `internal/triage`.

When changing policy, use `intentional_change` to explain an updated expectation.
See the [classifier guide](../../docs/classifiers.md) for evidence and review
rules. From the checkout, run the collection replays and focused classifier tests.

```bash
workshop exec -- go test ./internal/scan -run TestCollectedClassificationReplay
workshop exec -- go test ./internal/triage
```
