import { TableSurface } from "@monitor/components/table-surface";
import type { Dashboard } from "@monitor/lib/dashboard-types";

import { BranchMeasurementPanel } from "./branch-measurement";

export const SnapshotAnalytics = ({ dashboard }: { dashboard: Dashboard }): React.JSX.Element => {
  const counts = new Map<string, number>();

  for (const assessment of dashboard.classification_history ?? []) {
    counts.set(assessment.classifier_id, (counts.get(assessment.classifier_id) ?? 0) + 1);
  }

  const classifiers = [...counts];

  return (
    <>
      {dashboard.latest_measurement ? (
        <BranchMeasurementPanel measurement={dashboard.latest_measurement} />
      ) : (
        <section className="attention-panel" aria-labelledby="branch-growth-heading">
          <h2 id="branch-growth-heading">Data-branch growth</h2>
          <p>No weekly measurement has been published yet.</p>
        </section>
      )}
      <section className="attention-panel" aria-labelledby="snapshot-classifiers-heading">
        <h2 id="snapshot-classifiers-heading">Classifier activity</h2>
        <p>Counts reflect the classification records retained in the current snapshot.</p>
        {classifiers.length > 0 ? (
          <TableSurface>
            <table className="monitor-table">
              <thead>
                <tr>
                  <th scope="col">Classifier</th>
                  <th scope="col">Recorded classifications</th>
                </tr>
              </thead>
              <tbody>
                {classifiers.map(([classifier, count]) => (
                  <tr key={classifier}>
                    <td>{classifier}</td>
                    <td>{count}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableSurface>
        ) : (
          <p>No classifications have been recorded in this snapshot.</p>
        )}
      </section>
    </>
  );
};
