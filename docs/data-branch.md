# Data branch and publication protocol

The public `clwsgruk/snapforge` repository stores durable state in
`refs/heads/data`. All logs, artifacts and data records are public.
The publisher owns the record paths and regenerates the dashboard from
accepted events.

## Records

| Path | Contents |
| --- | --- |
| `dashboard.json` | Versioned projection of observations, findings, decisions, claims and evidence |
| `scans/<scan-id>/result/inventory.json` | Inventory binding for the stable `scan-<run_id>` |
| `scans/<scan-id>/result/attempt-<n>/` | Coverage envelope and digest-bound repository records |
| `findings/<id>.json` | State of a stable finding |
| `operations/<id>.json` | Owner, lifecycle, phases, lineage, budget and result references |
| `publication/monitor/<run-id>.json` | Repair and quick-effect plan committed for one monitor run |
| `publication/results/<run-id>/<attempt>/<phase>/<operation-id>.json` | Immutable trusted handoff and its accepted outcome or child |
| `audit/YYYY/MM/<event-id>.json`, `audit/index/<event-id>.json` | Immutable audit entry and its path-based lookup |
| `evidence/<operation-id>/<event-id>/` | Bound public repair evidence |
| `stats/YYYY/MM/<event-id>.json` | Branch measurements |

Historical scan batches, Actions evidence references and publication cursors
remain readable. Explicit retained-artifact replay uses the historical audit
and batch indexes and records quarantine or retention gaps. Ordinary publication
reads only the supplied result and affected records at a pinned revision.

## Scan coverage and claims

The first scan attempt saves the Tokenator inventory before collecting
observations. A rerun restores that inventory. Changed inventory under the same
scan ID conflicts. If the original inventory cannot be restored, the run
reports unavailable coverage. Start a fresh scan for changed inventory.

The scan publishes independent repository records with collection time,
completeness and a reason for any gap. A newer complete observation may
resolve an absent finding. Missing, incomplete and older results preserve
existing findings. Only current complete observations authorize new work.

The scan transaction reserves up to five exact-evidence classifier jobs.
The protected plan rechecks current coverage and classification before
reserving up to five repairs and ten automatic effects. A claim identifies the
bound finding and its input evidence or target intent. Its owner records
controller repository, workflow, ref, run and attempt. Another run can publish
new observations while a claim is active. A plan replay keeps its original
reservations and returns work still owned by that run.

## Trusted result handoff

One trusted producer uploads a bounded result. Its job dependency passes the
exact artifact ID and the SHA-256 digest of `envelope.json`. The caller
supplies the expected operation, phase and producing attempt. The publisher
derives the outer run ID from the workflow context and verifies GitHub's
artifact parent and trusted workflow metadata. The independently supplied
operation and phase distinguish sibling jobs in that run. Archive members
must match the declared names, sizes and digests.

Publisher-only reruns retain the original producing attempt. An already
committed handoff returns the same receipt even after the artifact expires.
Reusing that handoff identity with different bytes or an artifact ID fails.
The result receipt is committed with its audit entry and projection, and the
worker returns the revision that created it.

## Validated repair candidate bundles

A validated repair publishes the exact candidate archive with its manifest,
patch and validator logs. The publisher verifies the candidate digest,
operation, attempt and every member before storing the archive and its
renderable patch and logs. Bounded redacted logs and public-safe rejected
patches can accompany a repair's round summaries. Unpublishable patch content
is withheld rather than modified.

Staging reads the accepted candidate at a verified revision and verifies its
digest and exact tree. A separate staging receipt records the fork commit and
compare link. Evidence remains readable after Actions artifacts expire. The
operator's approval still has a policy expiry. The dashboard evidence endpoint
resolves the operation and digest against its pinned snapshot and verifies
the retrieved bytes. Historical repair links can depend on retained Actions
artifacts.

## Atomic Git Data API writes

For each direct publication attempt the publisher verifies the current head,
reads affected paths
at that SHA and rechecks the result or proposed claims. It writes the changed
records and dashboard to a tree based on the observed tree, creates a commit
with the observed head as its single parent and updates the ref with
`force:false`. A competing writer causes a fresh read and reduction. After
an ambiguous response, a matching immutable receipt confirms the operation.

GitHub signs the publisher's commit. Readers check the top-level publisher
bot (ID `363120791`, type `Bot`, email
`363120791+snapforge-publisher[bot]@users.noreply.github.com`), the
`web-flow` committer (ID `19864447`, type `User`, email `noreply@github.com`),
and the verified signature. An API caller can supply author metadata.
The `data-publisher-only` ruleset reserves updates to the publisher App
(ID `5993255`) and requires linear history. Keep the publisher key in the
protected `data-publisher` environment.

Target effects and data publication are separate transactions. Recovery
uses Actions records to identify missing or uncertain outcomes. Confirm the
bound target effect before any follow-up write. See
[operational visibility](observability.md).

## One-time bootstrap

Dispatch **Publish state** on `gha` with the **bootstrap** phase to create the
independent root and empty dashboard.

```bash
gh workflow run publish-state.yml --ref gha -f phase=bootstrap
```

Bootstrap fails if `data` already exists. Ordinary publication requires an
existing trusted data head.
