import type { Dashboard } from "@monitor/lib/dashboard-types";
import { ActionQueue } from "@monitor/views/dashboard/components/action-queue";
import { BranchMeasurementPanel } from "@monitor/views/dashboard/components/branch-measurement";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";
import { FindingsPanel } from "@monitor/views/dashboard/components/findings-panel";
import { GitHubItemTable } from "@monitor/views/dashboard/components/github-item-table";
import { GitHubWorkflowTable } from "@monitor/views/dashboard/components/github-workflow-table";
import { RepairStatus } from "@monitor/views/dashboard/components/repair-status";
import { SnapshotDecisions } from "@monitor/views/dashboard/components/snapshot-decisions";
import { SnapshotOverview } from "@monitor/views/dashboard/components/snapshot-overview";
import "@monitor/views/dashboard/dashboard.css";

type DashboardPageProps = { dashboard: Dashboard | null; onChanged: () => void };

const DashboardPage = ({ dashboard, onChanged }: DashboardPageProps): React.JSX.Element => {
  if (!dashboard) return <></>;

  const failed = dashboard.failed_runs.slice(0, 8);
  const running = dashboard.in_progress_runs.slice(0, 8);
  const branchSnapshot = dashboard.snapshot_schema_version !== undefined;

  return (
    <>
      {branchSnapshot && dashboard.stale && (
        <div className="notification snapshot-cache-warning" role="alert">
          <strong>Showing a stale cached snapshot</strong>
          <span>{dashboard.fetch_error ?? "GitHub could not be reached on the latest browser refresh."}</span>
        </div>
      )}
      {branchSnapshot && !dashboard.trusted && (
        <div className="notification negative" role="alert">
          <strong>Untrusted data-branch snapshot</strong>
          <span>{dashboard.trust_warning ?? "The head commit is not verified. Snapshot actions are disabled."}</span>
        </div>
      )}
      {branchSnapshot ? (
        <>
          <SnapshotOverview dashboard={dashboard} onChanged={onChanged} />
          {dashboard.latest_measurement && <BranchMeasurementPanel measurement={dashboard.latest_measurement} />}
          <SnapshotDecisions dashboard={dashboard} onChanged={onChanged} />
          <FindingsPanel findings={dashboard.findings ?? []} />
          <RepairStatus operations={dashboard.operations ?? []} />
        </>
      ) : (
        <ActionQueue dashboard={dashboard} onChanged={onChanged} />
      )}
      <section className="attention-panel" aria-labelledby="running-github-heading">
        <div className="section-heading">
          <div>
            <span className="eyebrow">Live GitHub activity</span>
            <h2 id="running-github-heading">GitHub workflows currently running</h2>
          </div>
          <span className="section-link">
            <ExternalLink url="https://github.com/orgs/snapcrafters/actions" label="View GitHub Actions" />
          </span>
        </div>
        <GitHubWorkflowTable dashboard={dashboard} runs={running} variant="running" />
      </section>
      <section className="attention-panel" aria-labelledby="failures-heading">
        <div className="section-heading">
          <div>
            <span className="eyebrow">Current signal</span>
            <h2 id="failures-heading">Failed GitHub workflows</h2>
          </div>
        </div>
        <GitHubWorkflowTable dashboard={dashboard} runs={failed} variant="failed" />
      </section>
      <section className="attention-panel" aria-labelledby="testing-issues-heading">
        <div className="section-heading">
          <div>
            <span className="eyebrow">Repository testing</span>
            <h2 id="testing-issues-heading">Testing issues</h2>
          </div>
        </div>
        <GitHubItemTable items={dashboard.testing_issues.slice(0, 8)} variant="testing-issue" />
      </section>
      <section className="attention-panel" aria-labelledby="pull-requests-heading">
        <div className="section-heading">
          <div>
            <span className="eyebrow">Proposed changes</span>
            <h2 id="pull-requests-heading">Open pull requests</h2>
          </div>
        </div>
        <GitHubItemTable items={dashboard.pull_requests.slice(0, 8)} variant="pull-request" />
      </section>
    </>
  );
};

export default DashboardPage;
