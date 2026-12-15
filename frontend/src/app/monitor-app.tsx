import { ApplicationLayout, ContentLayout } from "@canonical/react-ds-app";
import { Spinner } from "@canonical/react-ds-global";
import { useState } from "react";

import { useLocation } from "@monitor/app/router";
import { useDashboard } from "@monitor/app/use-dashboard";
import { HistoryToolbarHost } from "@monitor/components/history-toolbar";
import { Navigation } from "@monitor/components/navigation";
import { PageHeader, type PageHeading } from "@monitor/components/page-header";
import AgentRunsPage from "@monitor/views/agent-runs/agent-runs-page";
import { SnapshotAnalytics } from "@monitor/views/analytics/snapshot-analytics";
import AuditLogPage from "@monitor/views/audit-log/audit-log-page";
import { RunMonitorButton } from "@monitor/views/dashboard/components/run-monitor-button";
import DashboardPage from "@monitor/views/dashboard/dashboard-page";
import WorkflowsPage from "@monitor/views/workflows/workflows-page";

const pageTitle = (pathname: string): PageHeading => {
  if (pathname === "/agent-runs") {
    return { title: "Agent Runs", summary: "Inspect classification and repair sessions" };
  }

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

  return (
    <DashboardRevision
      key={revision === null ? "live" : `revision:${revision}`}
      pathname={location.pathname}
      revision={revision}
    />
  );
};

const DashboardRevision = ({
  pathname,
  revision,
}: {
  pathname: string;
  revision: string | null;
}): React.JSX.Element => {
  const state = useDashboard(revision);
  const [toolbarHost, setToolbarHost] = useState<HTMLDivElement | null>(null);
  const dashboard = state.dashboard;
  const title = pageTitle(pathname);

  let page: React.JSX.Element;

  if (pathname.startsWith("/analytics") && dashboard) {
    page = <SnapshotAnalytics dashboard={dashboard} />;
  } else if (pathname === "/agent-runs") {
    page = <AgentRunsPage dashboard={dashboard} />;
  } else if (pathname.startsWith("/audit-log")) {
    page = <AuditLogPage dashboard={dashboard} />;
  } else if (pathname.startsWith("/workflows")) {
    page = <WorkflowsPage dashboard={dashboard} />;
  } else {
    page = <DashboardPage dashboard={dashboard} onChanged={state.refresh} />;
  }

  return (
    <ApplicationLayout
      className="monitor-application app"
      navigation={<Navigation currentUrl={pathname} version={dashboard?.application_version} />}
    >
      <main className="main-panel" id="main-content">
        <PageHeader refreshing={state.refreshing} summary={title.summary} title={title.title}>
          {revision === null && dashboard && <RunMonitorButton dashboard={dashboard} onSubmitted={state.refresh} />}
        </PageHeader>
        <div ref={setToolbarHost} className="app-toolbar-slot" />
        <div key={pathname.split("/")[1]} className="app-content" id="dashboard-content">
          <ContentLayout className="app-content-layout">
            {revision !== null && (
              <div className="revision-notice" role="status">
                <span>
                  Historical revision <code>{revision.slice(0, 12)}</code>
                </span>
                <span>Read-only</span>
                <a className="app-link" href={pathname}>
                  Open current dashboard
                </a>
              </div>
            )}
            {state.error && (
              <div className="notification negative" role="alert">
                <strong>{dashboard ? "Monitor data refresh failed" : "Initial snapshot fetch failed"}</strong>
                <span>{state.error}</span>
              </div>
            )}
            {state.loading && !dashboard ? (
              <div className="loading-state" role="status">
                <Spinner />
                <span>Loading the monitor snapshot</span>
              </div>
            ) : (
              <HistoryToolbarHost.Provider value={toolbarHost}>{page}</HistoryToolbarHost.Provider>
            )}
          </ContentLayout>
        </div>
      </main>
    </ApplicationLayout>
  );
};

export default MonitorApp;
