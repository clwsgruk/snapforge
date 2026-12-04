import { useState } from "react";

import { AppLink } from "@monitor/app/router";
import { TablePagination } from "@monitor/components/table-pagination";
import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import { paginate } from "@monitor/lib/pagination";
import { actionsJobURL, actionsRunURL, latestActionsRunURL } from "@monitor/views/workflows/lib/operation-graph";
import { OperationLink } from "@monitor/views/workflows/operation-link";

import { BranchMeasurementPanel } from "./branch-measurement";
import { ClassifiedFailures } from "./classified-failures";
import { ClassifierActivity } from "./classifier-activity";
import "./analytics.css";

const FailedClassifierJobs = ({ jobs }: { jobs: SnapshotOperation[] }): React.JSX.Element => {
  const [requestedPage, setPage] = useState(1);
  const { rows, page, pageCount } = paginate(jobs, requestedPage, 10);

  return (
    <section className="analytics-results" id="failed-classifier-jobs" aria-labelledby="classifier-jobs-heading">
      <h2 id="classifier-jobs-heading">Failed classifier jobs</h2>
      <ul id="failed-job-results" aria-labelledby="classifier-jobs-heading" tabIndex={-1} className="analytics-jobs">
        {rows.map((job) => {
          const phase = job.phases.find((item) => item.name === "classify" && item.status === "failure");

          const jobURL = phase && actionsJobURL(phase);

          const url =
            jobURL ??
            (phase && actionsRunURL(phase.run)) ??
            (job.owner && actionsRunURL(job.owner.run)) ??
            latestActionsRunURL(job);

          const repository = job.subject?.repository ?? job.id;

          return (
            <li key={job.id}>
              <div>
                <strong>{repository}</strong>
                <p>{job.reason || job.label}</p>
              </div>
              <div>
                {url && (
                  <OperationLink url={url}>
                    Open classifier {jobURL ? "job" : "run"}
                    <span className="monitor-visually-hidden"> for {repository}</span>
                  </OperationLink>
                )}
                <AppLink
                  className="app-link"
                  href={`/workflows?${new URLSearchParams({ view: "failed", operation: job.id })}`}
                >
                  Operation details<span className="monitor-visually-hidden"> for {repository}</span>
                </AppLink>
              </div>
            </li>
          );
        })}
      </ul>
      <TablePagination
        resultsId="failed-job-results"
        label="Failed classifier job pages"
        page={page}
        pageCount={pageCount}
        onPageChange={setPage}
      />
    </section>
  );
};

export const SnapshotAnalytics = ({ dashboard }: { dashboard: Dashboard }): React.JSX.Element => {
  const [filter, setFilter] = useState<string | null>(null);
  const records = dashboard.classification_history;
  const selected = records.some((record) => record.classifier_id === filter) ? filter : null;

  const failedJobs = dashboard.operations.filter((op) => op.kind === "classify" && op.status === "failed");

  failedJobs.sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at) || a.id.localeCompare(b.id));

  return (
    <div className="analytics-dashboard">
      <div className="analytics-overview">
        <BranchMeasurementPanel measurement={dashboard.latest_measurement} />
        <ClassifierActivity records={records} selected={selected} onSelect={setFilter} failedJobs={failedJobs.length} />
      </div>
      {records.length > 0 && (
        <ClassifiedFailures
          key={selected}
          records={records}
          findings={dashboard.findings}
          selected={selected}
          clear={() => setFilter(null)}
        />
      )}
      {failedJobs.length > 0 && <FailedClassifierJobs jobs={failedJobs} />}
    </div>
  );
};
