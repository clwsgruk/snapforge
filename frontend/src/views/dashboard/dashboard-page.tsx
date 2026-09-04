import { ExternalLink } from "@monitor/components/external-link";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { ActionQueue } from "@monitor/views/dashboard/components/action-queue";
import { ActivitySections } from "@monitor/views/dashboard/components/activity-sections";
import { GitHubWorkflowTable } from "@monitor/views/dashboard/components/github-workflow-table";

type DashboardPageProps = { dashboard: Dashboard | null; onChanged: () => void };

const DashboardPage = ({ dashboard, onChanged }: DashboardPageProps): React.JSX.Element => {
  if (!dashboard) return <></>;
  const failed = dashboard.failed_runs.slice(0, 8);
  const running = dashboard.in_progress_runs.slice(0, 8);
  return (
    <>
      <ActionQueue dashboard={dashboard} onChanged={onChanged} />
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
      <ActivitySections dashboard={dashboard} />
    </>
  );
};

export default DashboardPage;
