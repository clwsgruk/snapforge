# Classification regression fixtures

Every JSON file in this directory is an active version-1 replay case, consumed by
`TestCollectedClassificationReplay` in
[maintenance](../../internal/features/maintenance/classification_replay_test.go).
The loader rejects unsupported versions, unknown fields, duplicate IDs, and missing
expectations. `TestClassificationReplaysCoverRegistry` requires a replay expectation
for every registered deterministic rule. These fixtures contain synthetic evidence.

Each case provides raw job logs, trusted annotations, acquisition failures, and
optional agent responses. The test collects the repository through a fake GitHub
gateway, persists and reloads its observation, classifies through maintenance, then
checks the decision, rule matches, exclusions, agent calls, recovery constraints,
validators, and persisted assessment. `legacy: true` removes provenance to exercise
historical flat excerpts. `intentional_change` explains a changed policy expectation.

The DBOS routing matrix in
[policy_routing_test.go](../../internal/features/maintenance/policy_routing_test.go)
uses the same real collection path before exercising fake action gateways. It checks
review, observe mode, retry budgets, Pages state, validator admission, and repeated
execution without additional mutations. Unit tests cover agent agreement/errors and
bounded fuzz tests cover original positions, omitted ranges and recovery conflicts.

```bash
workshop exec -- go test ./internal/features/maintenance -run 'TestCollectedClassificationReplay|TestClassificationReplaysCoverRegistry|TestFindingPolicyRoutes'
workshop exec -- go test ./internal/features/triage ./internal/features/collection ./internal/features/recovery
```

## Legacy fixture migration

The previous `classify-*.json` files and `decisions/` directories had no executable
consumer after the old decision package was removed. Their string-confidence and
action-plan schemas have been retired. Their scenarios are accounted for below;
obsolete action expectations are not copied into the current policy.

| Former case | Current coverage or retirement reason |
| --- | --- |
| classify-codeload-action-download | `codeload-download.json` |
| classify-generic-exit | `generic-exit.json` |
| classify-missing-snap | `missing-artifact.json` |
| classify-release-timeout | `remote-wait-timeout.json` and `github-timeout.json`; log timeouts and trusted annotations have distinct authority |
| classify-auth-no-history | `auth-no-history.json` |
| classify-auth-later-success | `auth-history-not-proof.json`; newer success resolves the finding in collection's `TestNewerCompletedSuccessResolvesFailureByCreatedTime`, not through a new rerun |
| classify-store-policy | `store-policy.json`; current unsupported signatures require analysis/review rather than automatic repair |
| decisions/01 transient rerun | `transport-curl.json` and routing `transport` |
| decisions/02 exhausted budget | `TestServerErrorRecoveryNeverEntersAgentRemediation` and `TestAutomaticRerunBudgetExceptions` |
| decisions/03 unknown | `generic-exit.json`, `TestJobAgentConsensus/unknown` |
| decisions/04 probable transient | `TestJobAgentConsensus/weak`; numeric confidence below 0.80 cannot authorize action |
| decisions/05 malformed classification | `agent-malformed.json`, `TestRuleAndAgentErrorsFailClassification`; malformed output now fails the step |
| decisions/06 six-hour retry | `github-timeout.json` and routing `timeout-bypasses-rerun-budget` |
| decisions/07 generic exit | `generic-exit.json` |
| decisions/08 enable disabled workflow | Retired: the current classifier/recovery contract does not authorize enabling workflows; configuration drift belongs to collection |
| decisions/09 classifier unavailable notification | Step-error behavior covered by `TestRuleAndAgentErrorsFailClassification`; the obsolete action-plan notification expectation is retired |
| decisions/10 open PR inventory | Retired as a classification scenario; PR inventory is owned by collection and participation-aware notifications |
| decisions/11 unresolved CI no action | `known-plus-unknown.json`, `compiler-diagnostic.json`; the old action-plan output schema is retired |
| decisions/12 remediation needed | Routing `validated-repair-admitted`, `missing-specific-validator`, `human-cannot-bypass-validator` |
| decisions/13 testing issue comment | Retired as a classifier fixture; notification behavior is tested in `internal/features/notification/notifier_test.go` |
| decisions/14 recent testing comment | Retired as a classifier fixture; participation and pagination guards are tested in the notification package |
| decisions/15 Promotion transient | General transport cases apply independently of workflow role; collection's workflow-role tests own Promotion identification |

The replay corpus verifies these scenarios. It is not an estimate of production
classification accuracy, and its size or statement coverage is not an acceptance
substitute for explicit evidence and action assertions.
