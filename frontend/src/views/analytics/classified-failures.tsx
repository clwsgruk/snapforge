import { Button } from "@canonical/react-ds-global";
import { useState } from "react";

import { GitHubLink } from "@monitor/components/github-link";
import { TablePagination } from "@monitor/components/table-pagination";
import { TableSurface } from "@monitor/components/table-surface";
import { UtcTime } from "@monitor/components/utc-time";
import type { ClassificationRevision, Finding } from "@monitor/lib/dashboard-types";
import { newestFirst } from "@monitor/lib/format";
import { paginate } from "@monitor/lib/pagination";

import { recordedRun } from "./recorded-run";

const FailureSource = ({
  record,
  finding,
}: {
  record: ClassificationRevision;
  finding?: Finding;
}): React.JSX.Element => {
  const source = recordedRun(record.repository, record.source_url ?? finding?.source_url);
  const latestOnly = !record.source_url && finding && Date.parse(finding.last_seen_at) > Date.parse(record.created_at);

  return (
    <>
      <strong>{record.repository}</strong>
      {source ? (
        <>
          <GitHubLink url={source.url}>
            {source.label}
            <span className="monitor-visually-hidden"> for {record.repository}</span>
          </GitHubLink>
          {latestOnly && <small>Latest run for this finding</small>}
        </>
      ) : (
        <small>Run link unavailable</small>
      )}
    </>
  );
};

export const ClassifiedFailures = ({
  records,
  findings,
  selected,
  clear,
}: {
  records: ClassificationRevision[];
  findings: Finding[];
  selected: string | null;
  clear: () => void;
}): React.JSX.Element => {
  const [requestedPage, setPage] = useState(1);

  const sources = new Map(
    findings
      .filter((finding) => finding.kind === "failed-run")
      .map((finding) => [`${finding.repository}:${finding.id}`, finding]),
  );

  const visible = records.filter((record) => !selected || record.classifier_id === selected);

  visible.sort((a, b) => newestFirst(a.created_at, b.created_at) || a.id.localeCompare(b.id));

  const { rows, page, pageCount } = paginate(visible, requestedPage);

  return (
    <section className="analytics-results" id="classified-failures" aria-labelledby="classified-failures-heading">
      <div className="analytics-results-heading">
        <h2 id="classified-failures-heading">Classified failures</h2>
        {selected && (
          <Button variant="link" onClick={clear}>
            Show all classifiers
          </Button>
        )}
      </div>
      {selected && (
        <p className="analytics-filter-note" role="status">
          {selected} · {visible.length} {visible.length === 1 ? "assessment" : "assessments"}
        </p>
      )}
      <TableSurface>
        <table
          id="assessment-results"
          tabIndex={-1}
          className="monitor-table analytics-table"
          aria-label="Classified failures"
        >
          <thead>
            <tr>
              <th scope="col">Failed workflow</th>
              <th scope="col">Assessment</th>
              <th scope="col">Classified at</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((record) => {
              const finding = sources.get(`${record.repository}:${record.finding_id}`);

              return (
                <tr key={record.id}>
                  <td>
                    <FailureSource record={record} finding={finding} />
                  </td>
                  <td>
                    <strong>{record.classifier_id}</strong>
                    <span>{record.summary || record.disposition}</span>
                  </td>
                  <td>
                    <UtcTime value={record.created_at} />
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableSurface>
      <TablePagination
        resultsId="assessment-results"
        label="Classified failure pages"
        page={page}
        pageCount={pageCount}
        onPageChange={setPage}
      />
    </section>
  );
};
