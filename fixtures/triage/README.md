# Classification regression fixtures

Each JSON file is a version-1 replay case with synthetic evidence. The
[collection replay test](../../internal/features/collection/classification_replay_test.go)
collects from a fake GitHub gateway and runs the job-evidence classifier on a
redacted observation. The test checks the selected classifier, rule matches,
excluded jobs, agent calls, recovery constraints and required validators.

Cases supply job logs, trusted annotations, acquisition failures and optional
agent responses. `legacy: true` removes line provenance to exercise historical
flat excerpts. `intentional_change` records a changed policy expectation. The
loader rejects unknown fields, duplicate identities, unsupported versions and
missing expectations. The registry test requires a replay expectation for every
registered deterministic rule.

```bash
workshop exec -- go test ./internal/features/collection -run 'TestCollectedClassificationReplay|TestClassificationReplaysCoverRegistry'
workshop exec -- go test ./internal/features/triage ./internal/features/recovery
```
