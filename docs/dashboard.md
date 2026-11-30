# Local data-branch dashboard

`snapforge-dashboard` serves the embedded React UI and a read-only view of the
controller repository's public data branch. It does not open SQLite, start DBOS,
read Tokenator locally, use a `gh` login, or require Tailscale. The legacy Hermes
binary remains separate until its removal packet.

## Configuration and startup

Start from [`dashboard.example.yaml`](../dashboard.example.yaml) and run:

```bash
snapforge-dashboard --config /etc/snapforge/dashboard.yaml
```

`--config` is required and unknown YAML keys fail startup. The defaults select
`clwsgruk/snapforge`, `refs/heads/data`, `dashboard.json`, and trusted workflow
ref `gha`. `operator` is the GitHub handle recorded for human decisions; it is
not read from an HTTP identity header. Repair selects its pinned image from
trusted controller configuration.

The operator App defaults are `snapforge-operator` (App ID 5993321), installation
187507950. Its bot is `snapforge-operator[bot]` (user ID 363122711). Contents read
and Actions read are sufficient for snapshot reads; Actions write is additionally
required for operator workflow dispatch. At startup the binary:

1. reads and parses the mounted RSA private key;
2. verifies the App ID and slug, then the installation ID and App ID;
3. mints an installation token and verifies access to the configured repository;
4. attempts the first snapshot fetch.

A missing, unreadable, malformed, or non-RSA key is a configuration error. App,
installation, or repository verification failure prevents the listener from
starting. An initial snapshot fetch failure does not: the UI and health endpoint
report `initial-fetch-failed` until a browser poll succeeds.

The server mints an RS256 App JWT in memory, exchanges it for an installation
token, and refreshes that token five minutes before expiry. Neither the private
key nor either token appears in the snapshot, API responses, or request logs.
Environment GitHub tokens and CLI configuration are not consulted.

## Listener and browser authorization

The image supplies `/etc/snapforge/dashboard.yaml` with the defaults from
`dashboard.example.yaml`. The container listens on `0.0.0.0:8080`; publish its
port only on host loopback. Mount the operator App private key at exactly
`/run/secrets/snapforge-operator-key`. These are the configuration path,
credential path, and listener required by the image; no other credential
location is needed.

`allowed-hosts` is a required nonempty allowlist for the browser's exact Host
header, including a non-default port. The defaults are `localhost:8080`,
`127.0.0.1:8080`, and `[::1]:8080`; adjust them if the published loopback port or
hostname differs. Requests outside the allowlist are rejected.

Every mutation route requires an exact same-origin Origin and a strict,
HTTP-only CSRF cookie matched by `X-Csrf-Token`. The cookie is Secure for an
HTTPS request or when `public-url` has an `https` scheme; direct loopback HTTP
omits Secure so `127.0.0.1` works. Forwarded-protocol headers are not trusted.
`public-url` must be an HTTP(S) origin without credentials, path, query, or
fragment. A trusted, freshly verified snapshot enables `POST /api/v1/actions`.
The backend accepts only fixed action identifiers and dispatches a fixed workflow
on `workflow-ref`; Scan now maps to `monitor.yml`. Each request carries a stable
request ID and the configured operator handle. Monitor propagates that ID through
both batch and reconcile envelopes so the scan operation supplies the eventual
outcome. The response means **submitted**,
not completed: the authoritative result arrives in a later snapshot under the
same request ID. Duplicate in-process submissions return the original response,
while deterministic operation IDs provide durable replay protection. Decision
controls additionally require an enabled `allowed_controls` entry and the exact
current `pending_actions` binding; repair retries bind the eligible operation and
use `retry_of`. The operator App dispatches `decision.yml`. That workflow
confirms the decision at the data head before calling the reusable apply
workflow. An HTTP 202 acknowledges the decision dispatch. The apply receipt
supplies the effect's outcome. A pending effect can be checked against GitHub from
the same request. The follow-up only reads the approved target. An observable
effect supplies a receipt, and an uncertain result keeps the approval
available for reconciliation. A pending repair can resume dispatch if its
latest finding remains eligible and GitHub has no registered child run.

## Snapshot reads and trust

Each browser poll resolves `refs/heads/data` once. When the head SHA is unchanged,
the cached projection is reused. When it changes, the server reads the Git commit
and fetches `dashboard.json` through the Contents API raw media type at that exact
SHA. Related reads therefore share one revision and each successfully loaded
SHA's snapshot is fetched once; failed fetches may be retried. Decoding rejects
unknown fields and contract violations.

A head is trusted only when its top-level GitHub author is a Bot named
`snapforge-publisher[bot]` (user ID 363120791), `commit.author.email` is
`363120791+snapforge-publisher[bot]@users.noreply.github.com`, its top-level
committer is `web-flow` (user ID 19864447, type User), `commit.committer.email` is
`noreply@github.com`, and GitHub reports the nested commit signature as verified.
This is the shape produced by the Git Data API when no author or committer override
is supplied. Any mismatch serves the projection with `trusted: false` and a visible
warning. Untrusted and stale snapshots always have `mutations_enabled: false`.

An API caller can choose arbitrary author metadata, so the commit check is a
consistency and tamper signal, not the write authorization boundary. The real
write guarantee is the `data-publisher-only` ruleset: only publisher App 5993255
can update `refs/heads/data`. This was verified live when an administrator's push
was rejected.

A GitHub or validation failure after a successful fetch serves the last cache
with `stale: true` and a refresh diagnostic. A failure before the first success
returns HTTP 503 with `fetch_status: initial-fetch-failed`; it never fabricates an
empty snapshot. A later successful poll recovers either state.

## Operations interface

The Workflows route presents the snapshot's **operations**, not a local execution
journal. Its filters cover active, failed, completed, cancelled and unknown work;
scan, repair, decision, apply, sweep and measure records all use the same status,
outcome and reason presentation. The index and detail view read the same
minute-polled `/api/v1/dashboard` response and do not call a separate history or
detail API.

An operation detail links its parent operation and shows the deterministic
`retry_of` chain available in the snapshot. Missing or cyclic lineage cannot
trap navigation. Repairs show their candidate attempts with validators, failed
validator diagnostics, candidate and evidence digests, evidence run/attempt and
expiry, and redacted-artifact links. Artifact downloads are offered only for
redacted, unexpired evidence with a matching controller-workflow phase; expired
evidence is marked **Expired**, while unredacted or unverifiable evidence is **Not
published**. Receipt links allow only HTTPS URLs on `github.com` beneath the
receipt's repository path; other values are unavailable. Query parameters are
limited to `pr=<digits>` and `check_suite_focus=true`, with all others stripped. An exhausted repair is
labelled **Validation failed · 3 of 3 attempts** and states whether its recorded
outcome permits an operator retry. Effect receipts link to the recorded target
result.

Every Actions phase links to its immutable run attempt and, when present, its
specific job. The operation-level run link selects the latest recorded attempt. Attempt phases use their explicit repair iteration; an unnumbered
phase is associated only when its recorded interval overlaps the attempt. An
operation whose outcome is unknown or which is awaiting reconciliation remains
readable with its recorded run link and reason.

Pending proposal cards expose the exact base and staged commits and link to the
owning operation, never a legacy DBOS run route. Approve, reject, revise and retry
buttons submit one stable request ID and immediately show **Submitted** with that
ID. The card then renders the decision/apply operation carrying the same request
ID from the next snapshot; a successful HTTP dispatch alone is never presented as
a completed effect. Stale, untrusted or control-less snapshots disable the buttons.

The Dashboard route presents `latest_measurement` as **Data-branch growth**:
current tree and `dashboard.json` bytes, reachable history, seven-day growth,
file and commit counts, raw snapshot fetch milliseconds and measurement time.
The 5 MiB snapshot and 250 MiB reachable-history thresholds produce visible
archive-planning or rotation-review flags only. The panel explicitly states that
measurement did not compact or rotate anything. Permanent weekly history stays
in monthly stats records even when only the newest measurement is projected.

## Time and health semantics

The schedule is **hourly at :17 UTC, best effort**. GitHub may delay or drop a
scheduled run, so the dashboard flags `scan_overdue` after two hours without a
completed scan and never displays a next-collection countdown. These values are
separate in the API and UI:

- `collected_at`: latest repository observation time;
- `snapshot_generated_at`: when the publisher generated this projection;
- browser refresh: when the browser completed its latest minute poll.

`GET /api/v1/dashboard` retains the flattened observation fields and adds
operations, findings, schedule, coverage, pending actions, data SHA, controller
repository, trust, and cache state. `GET /api/v1/health` exposes the cached observation/generation times, stale,
trust, and scan-overdue status without polling GitHub. A stale cache is readable
rather than hidden.

## Image build

Build the dedicated target (the default `runtime` target remains the legacy
Hermes image):

```bash
docker build --target dashboard -t snapforge-dashboard:local .
```

The target tests and builds the frontend, embeds it in
`snapforge-dashboard`, and runs as an unprivileged user with CA certificates. It
contains neither Pebble nor the legacy worker. GHCR publication and release
packaging are separate migration packets.
