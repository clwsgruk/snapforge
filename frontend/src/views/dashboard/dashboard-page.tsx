import { Chip } from "@canonical/react-ds-global";

import { AppLink } from "@monitor/app/router";
import { ExternalLink } from "@monitor/components/external-link";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import { relativeTime, roleLabel } from "@monitor/lib/format";
import { ActionQueue } from "@monitor/views/dashboard/components/action-queue";
import { ActivitySections } from "@monitor/views/dashboard/components/activity-sections";
import { SummaryStrip } from "@monitor/views/dashboard/components/summary-strip";

type DashboardPageProps = { dashboard: Dashboard | null; onChanged: () => void };

const DashboardPage = ({ dashboard, onChanged }: DashboardPageProps): React.JSX.Element => {
  if (!dashboard) return <></>;
  const failed = dashboard.failed_runs.slice(0, 8);
  return (
    <>
      <SummaryStrip
        repositories={dashboard.summary.repository_count}
        failed={dashboard.summary.failed_count}
        inProgress={dashboard.summary.in_progress_count}
        needsReview={dashboard.summary.needs_review_count}
      />
      <ActionQueue dashboard={dashboard} onChanged={onChanged} />
      <section className="attention-panel" aria-labelledby="failures-heading">
        <div className="section-heading">
          <div>
            <span className="eyebrow">Current signal</span>
            <h2 id="failures-heading">Failed GitHub workflows</h2>
          </div>
          <AppLink className="section-link" href="/workflows">
            View Snapforge runs
          </AppLink>
        </div>
        <ul className="failure-list">
          {failed.map((run) => (
            <li key={`${run.repo}:${run.id}`}>
              <div className="failure-list__identity">
                <strong>{run.repo}</strong>
                <span>{run.display_title ?? run.name}</span>
              </div>
              <span>
                {roleLabel(run.role)} · attempt {run.run_attempt ?? 1} · {relativeTime(run.updated_at)}
              </span>
              <ExternalLink url={run.html_url} label="Open failed run" />
              <Chip criticality="error" value={run.conclusion ?? "failed"} />
            </li>
          ))}
          {failed.length === 0 && <li className="muted">No failed GitHub workflows in the latest observation.</li>}
        </ul>
      </section>
      <ActivitySections dashboard={dashboard} />
    </>
  );
};

export default DashboardPage;
