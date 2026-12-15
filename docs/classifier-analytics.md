# Classifier evidence

1. Open **Analytics → Classifier activity** and select a bar. Rows show retained
   assessments, newest first. A single failure can contribute several assessments.
2. Follow the recorded target run or attempt. Older findings may link to a later
   observation. Failed classifier jobs link to the controller run and operation.
3. In the [monitor report](actions-pipeline.md#follow-a-monitor-run), match repository,
   finding and observation time to the [archived scan](data-branch.md#records).
   Check disposition and authority against the [classification rules](classifiers.md).
4. For an agent verdict, inspect the [session and any format retry](dashboard.md#read-an-agent-prompt-or-activity-log).

## Replay historical classifier inputs

Run [Classifier replay](../.github/workflows/classifier-replay.yml) from Actions on
`main` after changing the image, model or answer contract. This invokes the live
provider using `repair-agent`. It has read-only checkouts, no publisher and no target tokens.

The [replay test](../internal/agent/hosted_classification_test.go) verifies pinned
prompt digests for Cumulonimbus, Helm and Signal Desktop, then runs the current
classifier on the original checkouts. It also tests search tools and a structured
correction after a malformed answer.

Check duration and tokens in the log. Inspect `classifier-replay-sessions` for
first-pass results, correction reasons, diagnoses and cost.
For local deterministic tests use [collection replays](../fixtures/triage/README.md).
