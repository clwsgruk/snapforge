import { ApplicationLayout, ContentLayout } from "@canonical/react-ds-app";

import { useLocation } from "@monitor/app/router";
import { useDashboard } from "@monitor/app/use-dashboard";
import { Navigation } from "@monitor/components/navigation";
import { PageHeader } from "@monitor/components/page-header";
import { StatusBar } from "@monitor/components/status-bar";
import { SnapshotAnalytics } from "@monitor/views/analytics/snapshot-analytics";
import AuditLogPage from "@monitor/views/audit-log/audit-log-page";
import DashboardPage from "@monitor/views/dashboard/dashboard-page";
import WorkflowsPage from "@monitor/views/workflows/workflows-page";

const pageTitle = (pathname: string): { title: string; summary: string } => {
  if (pathname.startsWith("/analytics")) {
    return { title: "Analytics", summary: "Review classifier activity and data-branch growth" };
  }

  if (pathname.startsWith("/audit-log/runs/")) {
    return { title: "Snapforge operation", summary: "Inspect the operation associated with a completed action" };
  }

  if (pathname.startsWith("/audit-log")) {
    return { title: "Audit log", summary: "Review completed external actions and operator decisions" };
  }

  if (pathname.startsWith("/workflows/operations/") || pathname.startsWith("/workflows/runs/")) {
    return { title: "Snapforge operation", summary: "Inspect operation outcomes, repair attempts and Actions phases" };
  }

  if (pathname.startsWith("/workflows")) {
    return { title: "Snapforge operations", summary: "Inspect scans, repairs, decisions and other recorded work" };
  }

  return { title: "Dashboard", summary: "Decisions and repository problems that need attention" };
};

const MonitorApp = (): React.JSX.Element => {
  const location = useLocation();
  const revision = new URLSearchParams(location.search).get("revision");

  return <DashboardRevision key={revision ?? "live"} pathname={location.pathname} revision={revision} />;
};

const DashboardRevision = ({
  pathname,
  revision,
}: {
  pathname: string;
  revision: string | null;
}): React.JSX.Element => {
  const state = useDashboard(revision);
  const dashboard = state.dashboard;
  const title = pageTitle(pathname);

  let page: React.JSX.Element;

  if (pathname.startsWith("/analytics") && dashboard) {
    page = <SnapshotAnalytics dashboard={dashboard} />;
  } else if (pathname.startsWith("/audit-log")) {
    page = <AuditLogPage dashboard={dashboard} />;
  } else if (pathname.startsWith("/workflows")) {
    page = <WorkflowsPage dashboard={dashboard} onChanged={state.refresh} />;
  } else {
    page = <DashboardPage dashboard={dashboard} onChanged={state.refresh} />;
  }

  return (
    <ApplicationLayout
      className="monitor-application app"
      navigation={
        <Navigation
          currentUrl={pathname}
          failedCount={dashboard?.operations.filter((item) => item.status === "failed").length ?? 0}
          reviewCount={dashboard?.summary.needs_review_count ?? 0}
        />
      }
    >
      <main className="main-panel" id="main-content">
        <PageHeader refreshing={state.refreshing} summary={title.summary} title={title.title} />
        <div className="app-content">
          <ContentLayout>
            {revision !== null && (
              <p role="status">
                Historical revision <code>{revision.slice(0, 12)}</code> · Read-only ·{" "}
                <a href={pathname}>Open current dashboard</a>
              </p>
            )}
            {state.error && (
              <div className="notification negative" role="alert">
                <strong>{dashboard ? "Monitor data refresh failed" : "Initial snapshot fetch failed"}</strong>
                <span>{state.error}</span>
              </div>
            )}
            {state.loading && !dashboard ? (
              <div className="loading-state" role="status">
                <span className="loading-indicator" aria-hidden="true" />
                <span>Loading the monitor snapshot</span>
              </div>
            ) : (
              page
            )}
          </ContentLayout>
        </div>
        <StatusBar
          generatedAt={dashboard?.snapshot_generated_at}
          lastUpdatedAt={state.lastRefreshedAt}
          observedAt={dashboard?.collected_at}
          version={dashboard?.application_version}
        />
      </main>
    </ApplicationLayout>
  );
};

export default MonitorApp;
