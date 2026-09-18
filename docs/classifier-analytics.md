# Classifier analytics

The **Analytics** navigation item shows classifier occurrences, the matching
log lines or annotations, and links to the original GitHub job, workflow attempt,
and Snapforge assessment. Repository, classifier, disposition, UTC date range,
producer, match role, and assessment origin are filterable. Filters, selected
matches and pagination are represented in the URL.

## Counting and historical identity

An occurrence is one classifier matching one job attempt. Repeated matching lines
count once; multiple classifiers may match the same job. The overview reports
matches, distinct jobs, repositories, and matching jobs with incomplete evidence.
These are observations, not outage counts, classifier accuracy, or failure rates:
there is no complete population of successful jobs to use as a denominator.

The first successfully persisted live assessment of a job attempt is canonical,
even if its evidence is incomplete or no rule matches. Retries are idempotent.
Later policy or evidence evaluations remain in the job's history without replacing
the original assessment. Error evaluations have no counted matches. Dependent
matrix cancellations remain in history but do not contribute to the population.

Each evaluation retains the repository, run ID, attempt number, job ID, SHA,
workflow path, original URLs, policy revision, evidence version, input digest,
recording time, decisions and recovery constraints. Failure time uses the job's
completion time, then the run's update time as a completion proxy, then recording
time; the detail view identifies the source. Links never come from a finding's
mutable current observation.

Roles are assigned by the job resolver: representative, supporting, weak,
conflict, or review-only. They explain a diagnosis; only the resolved decision
carries authority. Old records with no role metadata display `unavailable`.
Agent diagnoses are retained with producer `agent` and excluded by default.

## Evidence and retention

The detail drawer shows redacted matching excerpts, original line/segment
references or annotation indexes, expanded retained input, all matches on the
job, the job and run decisions, and the latest 100 evaluations. It marks gaps
between retained log segments. References can identify multiple equal lines;
they do not claim exact regex trigger spans.

Common authorization headers, credential assignments, GitHub token formats, URL
userinfo, and URL query values are redacted for analytics display. This is a
best-effort safeguard, not a guarantee that arbitrary secrets can be recognized.
Raw input is classified before display redaction; the digest identifies that input
and its classification context. Logs render as text, never HTML.

Expanded analytics inputs expire after 180 days by default. Counts, coordinates,
decisions, and redacted matching excerpts remain. The housekeeping worker also
removes duplicate expanded log/annotation fields from old saved assessments and
repository observations, preserving their references and decision metadata.
Expiration does not delete findings or action history. New DBOS classification
steps journal decisions and matching evidence without expanded inputs. **Legacy
DBOS journals and external database backups have separate operational retention**;
the analytics collector does not rewrite the workflow engine's execution history.

Configure the service with:

```sh
snapforge serve --analytics-history-days 7 --analytics-retention-days 180
```

History days accepts 0–30; zero disables GitHub history collection. Retention days
must be positive. These process-level settings survive dashboard action-policy
changes. Local migration and retention continue while the scheduler is paused;
GitHub history collection runs with repository discovery.

## Collection coverage and migration

Live maintenance classifies the latest observed failures and can miss a failure
that recovers between hourly scans. A separate durable, read-only history queue
examines completed runs in the configured **run creation window**, including
failed earlier attempts of runs whose latest attempt succeeded. It uses the
current deterministic rules, never an agent, finding publication, notification,
rerun or remediation. Those evaluations have origin `historical-replay` and are
excluded from the default live/saved-assessment view.

The bounded creation window is revisited on each discovery to find new attempts
and runs that finish after a prior scan. Completed attempt checkpoints avoid
refetching successfully acquired evidence. Only a fully persisted window advances
the repository watermark. Missing logs and API errors leave coverage partial and
retryable. Enumeration stops at GitHub's 1,000-result search limit or 100 attempts
per run and reports a gap; it never silently claims a complete census. Runs created
before the configured window, expired logs, and result-limit gaps remain explicit
coverage limitations. See [GitHub's workflow run API](https://docs.github.com/en/rest/actions/workflow-runs#list-workflow-runs-for-a-repository).

Existing assessment documents are projected in batches of 100 using a durable
checkpoint. New documents contain explicit source coordinates. Older documents
are linked only when their original classification digest verifies an immutable
observation and the job belongs to exactly one run. Unverifiable, malformed, or
missing-job records are counted as migration gaps. Retired classifier IDs and
unknown policy versions are preserved; migration never reruns a classifier or
attributes an old failure to today's rule.

Coverage also reports unmatched jobs, excluded jobs and failed evaluations, with
the most recent error explanations. Those counts use repository, time and origin
filters; classifier and disposition filters cannot apply to an unmatched job.

## API and implementation ownership

Read endpoints use the existing dashboard access boundary:

- `GET /api/v1/analytics/classifiers`: counts, daily buckets, classifier breakdown,
  policy revisions, contextual facets, coverage and an `as_of` watermark.
- `GET /api/v1/analytics/matches`: a stable descending-ID cursor page, default 25
  and maximum 100 items. Pass the overview's `as_of` to share its population.
- `GET /api/v1/analytics/matches/{id}`: evidence, immutable coordinates, decisions,
  sibling matches and evaluation history. Missing matches return 404.

Filters are `repository`, `classifier`, `disposition`, `match_role`, `producer`,
`origin`, `from`, and `to`. Dates are RFC3339, inclusive `from` and exclusive `to`,
with a maximum 366-day range. The default is 30 UTC days including the current
partial day. `cursor`, `limit`, and `as_of` control pagination. SQL uses bound
parameters and sortable UTC timestamps. A snapshot watermark excludes subsequent
inserts; later evaluations never change a canonical population.

Maintenance adapts resolved triage assessments and checkpoints successful results
before projecting analytics, so projection retries do not recall an agent.
`internal/classifierstats` contains contracts consumed by maintenance, analytics,
and SQLite. `internal/features/analytics` owns read validation and presentation
aggregation; `internal/state` owns transactions, indexes and retention; the HTTP
adapter exposes reads. The React page is owned by `frontend/src/views/analytics`.

Tests cover classifier replay compatibility, input provenance and redaction,
canonical counting, duplicate/retry behavior, failed transaction rollback,
subsecond date boundaries, facets, cursor snapshots, retention, legacy migration,
and read-only historical collection. A synthetic 100,000-job test exercises SQL
aggregation and indexed classifier lookups. Browser fixtures cover responsive
layout, filtering, evidence links, escaped logs, selection, Back, Escape and focus
restoration at 1440, 864, 768 and 390 pixels.
