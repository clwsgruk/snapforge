# Classification regression fixtures

Each version-1 JSON case supplies synthetic failed-job logs, annotations,
acquisition errors or agent responses. The replay collects those inputs from a
fake GitHub gateway, redacts the observation and runs the classifier. It checks
the diagnosis, matches, excluded jobs, agent use, recovery constraints and
validators. The registry test requires a case for each deterministic rule.

When changing policy, use `intentional_change` to explain an updated expectation.
See the [classifier guide](../../docs/classifiers.md) for evidence and review
rules. From the checkout, run the focused collection and registry replays.

```bash
workshop exec -- go test ./internal/scan -run 'TestCollectedClassificationReplay|TestClassificationReplaysCoverRegistry'
```
