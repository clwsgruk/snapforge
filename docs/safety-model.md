# Safety model

## Target-write admission

Configure `SNAPFORGE_TARGET_PAT` in the **target-writes** Actions environment of the controller repository, `clwsgruk/snapforge`. The jobs use it to modify the affected snap or its fork within the token's permissions. For a repair of `snapcrafters/example-snap`, staging creates or reuses `clwsgruk/example-snap` and pushes the validated branch there. Operator approval opens a PR back to `snapcrafters/example-snap`.

Scanning, validation and publishing the patch to the controller's data branch work without this token. A target write with a missing credential records **skipped: no write credential**. Effects recheck the reservation, binding and live target immediately before a write.

Automatic monitor claims authorize a first-attempt failed-job rerun, an
inactivity-disabled workflow enable, or a guarded FYI. The worker checks the
original failed attempt and head or the exact workflow ID and current disable
reason. An active workflow satisfies an enable request. Approval, cancellation
and PR submission require an authenticated operator decision.

Only the authorized attempt can first execute an admitted effect. Later
attempts can look for the matching rerun, active workflow, comment or PR after
an ambiguous response. An unresolved target outcome remains available for
[reconciliation](observability.md).

## Classification and recovery

Incomplete, conflicting or non-authoritative classification requires review.
An agent classifier receives the exact redacted failed-attempt evidence and
reads from a read-only checkout. Its result must still match the reserved
observation before the publisher can authorize work. A guarded cancellation
re-reads the exact bound run immediately before its POST. See [classifiers](classifiers.md).

## Participation-aware notifications

The monitor proposes an FYI for an open testing issue or pull request once it is
24 hours old and GitHub confirms that neither the operator (`jnsgruk`) nor the
notification account (`clwsgruk`) has participated. The check covers authorship,
assignments, mentions, conversation comments, requested and submitted reviews,
and inline review comments. Items with unavailable conversation history stay out
of the FYI queue. The worker repeats the check before posting the existing
`FYI @clwsgruk` comment.

## Remediation and pull requests

Validation binds the candidate to its pinned base and exact tree. Staging
checks that binding again and publishes the fork commit separately. Approval
binds that exact staged proposal and expires according to policy. Submission
checks the bound commits and reuses a PR for the same fork commit and target
base when creation already succeeded. Revisions require guidance and use the
remaining repair budget. An explicit retry creates a linked repair with a
fresh budget. See [remediators](remediators.md).

## Dashboard authorization

The dashboard's operator App has Contents read and Actions read/write.
Its private key stays on the backend, and installation tokens refresh in
memory. Startup verifies the App, installation and repository identity.
Dispatches use fixed workflows on `gha`.

Bind the service to host loopback and configure the exact Host allowlist.
Mutations require same-origin and strict-cookie CSRF checks, plus a current
trusted snapshot. Stale or untrusted data is read-only. The configured
operator supplies the human audit actor. The protected decision job and
publisher independently verify the operator App. A stable request ID binds
the accepted intent and child and deduplicates duplicate submissions.

The publisher uses a separate App key and protected environment.
See the [data-branch verification rules](data-branch.md#atomic-git-data-api-writes).

## Evidence

### Public GitHub Actions artifacts

Controller logs, uploaded artifacts and published data are public. The
collector validates and bounds repository records, removes unsafe links and
redacts nested diagnostics. Repair publication verifies the exact patch and
bounded redacted log members. Raw transcripts and provider sessions stay
private. A missing or refused result cannot claim success.

The classifier and repair jobs build the OpenCode image from the controller’s
event commit before preparing the provider key. The worker launches that local
image by ID with `--pull=never`. It runs as non-root with a read-only root
filesystem, read-only `.git`, no capabilities and no-new-privileges. The
worker mounts a private mode-0600 OpenRouter key file read-only. The agent and
its tools can access that key and ordinary outbound HTTPS. The controller,
publisher and target credentials and the host Docker socket remain outside
the container. The native validator uses a separate disposable LXD VM with
candidate source and validator tools, without the provider credential.
