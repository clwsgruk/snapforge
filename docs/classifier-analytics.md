# Classifier evidence

On **Analytics**, select a bar under **Classifier activity** to see that classifier’s
assessments, newest first. Each row links to the observed GitHub Actions run or
attempt when recorded. For older assessments the page can show the latest run
associated with the same finding. Failed classifier jobs have their own links to
the controller run and operation details.

The **Data-branch growth** panel shows the latest seven-day increase in reachable
history and compares snapshot and history sizes with their review thresholds.
Expand **Measurement details** for the tree size, file and commit counts, and
snapshot fetch time.

Start in the monitor report for the archived evidence. A classification
identifies the repository, finding, classifier, disposition, authority and
observation time. The monitor report uses the archived scan and its exact
repository results. Follow the operation link for an agent verdict and the
owner's Actions attempt.

Published summaries contain bounded redacted evidence. Several matching log
lines or annotations can support one diagnosis. The resolver's job agreement
and evidence checks determine the selected assessment. Classification revisions
describe observed failures. Estimating rates or accuracy requires a separately
defined population and reference labels.

See [failure classifiers](classifiers.md) for the decision policy and
[data branch and publication](data-branch.md) for record provenance.

## Replay historical classifier inputs

Run **Classifier replay** from the Actions tab on `main` to check a change to the
agent image, model or answer contract. It reads the archived Cumulonimbus, Helm
and Signal Desktop job evidence at the pinned data revision, checks each prompt
digest, and runs the current classifier against the original checkout. The job
also exercises OpenCode search tools and makes a live structured correction
after a deliberately malformed first answer.

The workflow uses the provider credential from `repair-agent` and read-only
checkouts. Results appear in the job log and the `classifier-replay-sessions`
artifact. Inspect the separate session files for first-pass success, correction
reasons, validated diagnoses and cost. The job log includes duration and total
tokens. These trials have no target-write credentials or publisher.
