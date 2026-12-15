# Classification regression fixtures

Use a version-1 JSON replay when collection, redaction or job binding can
change the verdict. For example, a GitHub annotation and identical log text
can have different authority. Test individual signatures in `internal/triage`.

The [replay](../../internal/scan/classification_replay_test.go) collects synthetic
logs, annotations and acquisition errors through a fake gateway. Check diagnosis,
matches, exclusions, agent use, recovery and validators. Explain updated
expectations in `intentional_change`.

```sh
workshop exec snapforge-dev -- go test ./internal/scan -run TestCollectedClassificationReplay
workshop exec snapforge-dev -- go test ./internal/triage
```

[Classifier rules](../../internal/triage/.kb/classifier-changes.md) · [Decision policy](../../docs/classifiers.md) · [Live provider replay](../../docs/classifier-analytics.md#replay-historical-classifier-inputs)
