import { Button } from "@canonical/react-ds-global";

import { utcDate } from "./analytics-api";
import type { Overview } from "./analytics-types";
import { FailureTrend } from "./failure-trend";

export const AnalyticsSummary = ({
  overview,
  onClassifier,
}: {
  overview: Overview;
  onClassifier: (value: string) => void;
}): React.JSX.Element => {
  return (
    <>
      <dl className="analytics-metrics">
        {[
          ["Classifier matches", overview.matches],
          ["Distinct failed jobs", overview.jobs],
          ["Repositories", overview.repositories],
          ["Jobs with incomplete evidence", overview.incomplete],
        ].map(([label, count]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{count}</dd>
          </div>
        ))}
      </dl>
      <p className="analytics-note">
        Each classifier counts once per job attempt. Multiple classifiers can match the same job. These are observed
        failures, not an outage count or a failure rate.
      </p>
      <div className="analytics-analysis">
        <section aria-labelledby="analytics-trend-title">
          <h2 id="analytics-trend-title">Failed jobs over time</h2>
          {overview.days.length ? <FailureTrend days={overview.days} /> : <p>No matching failures in this period.</p>}
          <p className="analytics-note">
            UTC days. Today is partial. Policy revisions:{" "}
            {overview.policies.map((policy) => policy.key).join(", ") || "none"}.
          </p>
        </section>
        <section aria-labelledby="analytics-breakdown-title">
          <h2 id="analytics-breakdown-title">Matches by classifier</h2>
          <ul className="analytics-breakdown">
            {overview.classifiers.map((group) => (
              <li key={group.key}>
                <Button
                  className="analytics-inline-action"
                  variant="link"
                  type="button"
                  onClick={() => onClassifier(group.key)}
                >
                  {group.key}
                </Button>
                <span>
                  {group.matches} matches · {group.jobs} jobs
                </span>
              </li>
            ))}
          </ul>
        </section>
      </div>
      <details className="analytics-coverage">
        <summary>
          Collection coverage{" "}
          {overview.coverage.some((item) => item.status !== "current")
            ? "· gaps or collection in progress"
            : "· observed history"}
        </summary>
        <p>
          Live observations can miss failures between scans. Historical replay uses current rules and is excluded by
          default. History collection covers a bounded run creation window; older runs that finish later may fall
          outside it.
        </p>
        {overview.health && (
          <div>
            <p>
              Within this repository, period and origin: {overview.health.unmatched_jobs} jobs without a match,{" "}
              {overview.health.excluded_jobs} excluded jobs, {overview.health.failed_evaluations} failed evaluations.
              These counts do not use the classifier or disposition filters.
            </p>
            {overview.health.recent_errors.map((item) => (
              <p key={item.id}>
                <strong>
                  {item.attempt.repository} · job {item.attempt.job_id || "unknown"}
                </strong>
                : {item.error}
              </p>
            ))}
          </div>
        )}
        {overview.coverage.length === 0 && <p>History collection has not recorded a watermark yet.</p>}
        {overview.coverage.map((item) => (
          <p key={item.key}>
            <strong>
              {item.repository || "Saved assessment migration"}: {item.status}
            </strong>
            {item.since && <> · since {utcDate(item.since)} UTC</>}
            {item.through && <> · checked through {utcDate(item.through)} UTC</>}
            {item.error && <span className="analytics-coverage-error">{item.error}</span>}
          </p>
        ))}
      </details>
    </>
  );
};
