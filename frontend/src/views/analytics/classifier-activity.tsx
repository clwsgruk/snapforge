import { Tile } from "@canonical/react-ds-global";

import type { ClassificationRevision } from "@monitor/lib/dashboard-types";

export const ClassifierActivity = ({
  records,
  selected,
  onSelect,
  failedJobs,
}: {
  records: ClassificationRevision[];
  failedJobs: number;
  selected: string | null;
  onSelect: (id: string | null) => void;
}): React.JSX.Element => {
  const counts = new Map<string, number>();

  for (const { classifier_id } of records) counts.set(classifier_id, (counts.get(classifier_id) ?? 0) + 1);

  const ranked = [...counts];

  ranked.sort(([a, n], [b, m]) => m - n || a.localeCompare(b));

  const repos = new Set(records.map((record) => record.repository)).size;

  return (
    <Tile role="region" aria-labelledby="classifier-activity-heading">
      <Tile.Header>
        <h2 id="classifier-activity-heading">Classifier activity</h2>
      </Tile.Header>
      <Tile.Content>
        {ranked.length > 0 ? (
          <>
            <div className="analytics-metric">
              <strong>{records.length.toLocaleString("en-US")}</strong>
              <span>retained {records.length === 1 ? "assessment" : "assessments"}</span>
            </div>
            <div className="analytics-chart">
              <h3>Assessments by classifier</h3>
              <div className="analytics-ranks">
                {ranked.map(([id, count]) => (
                  <button
                    key={id}
                    type="button"
                    className="analytics-rank"
                    aria-pressed={selected === id}
                    aria-controls="classified-failures"
                    aria-label={`Filter failures by ${id}, ${count} ${count === 1 ? "assessment" : "assessments"}`}
                    onClick={() => onSelect(selected === id ? null : id)}
                  >
                    <span className="analytics-chart-label">
                      <span>{id}</span>
                      <strong>{count.toLocaleString("en-US")}</strong>
                    </span>
                    <span className="analytics-track" aria-hidden="true">
                      <i style={{ width: `${(100 * count) / ranked[0][1]}%` }} />
                    </span>
                  </button>
                ))}
              </div>
            </div>
            <p className="analytics-asof">
              {ranked.length} {ranked.length === 1 ? "classifier" : "classifiers"} across {repos}{" "}
              {repos === 1 ? "repository" : "repositories"}
            </p>
          </>
        ) : (
          <p className="analytics-empty">No classifications have been recorded in this snapshot.</p>
        )}
        {failedJobs > 0 && (
          <a className="app-link analytics-job-count" href="#failed-classifier-jobs">
            {failedJobs} failed classifier {failedJobs === 1 ? "job" : "jobs"}
          </a>
        )}
      </Tile.Content>
    </Tile>
  );
};
