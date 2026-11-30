import { ApplicationLayout, ContentLayout } from "@canonical/react-ds-app";
import { useState } from "react";

import { useLocation } from "@monitor/app/router";
import { useDashboard } from "@monitor/app/use-dashboard";
import { Navigation } from "@monitor/components/navigation";
import { PageHeader } from "@monitor/components/page-header";
import { StatusBar } from "@monitor/components/status-bar";
import AnalyticsPage from "@monitor/views/analytics/analytics-page";
import AuditLogPage from "@monitor/views/audit-log/audit-log-page";
import ConfigurationPage from "@monitor/views/configuration/configuration-page";
import DashboardPage from "@monitor/views/dashboard/dashboard-page";
import WorkflowsPage from "@monitor/views/workflows/workflows-page";

const pageTitle = (pathname: string): { title: string; summary: string } => {
  if (pathname.startsWith("/analytics")) {
    return { title: "Analytics", summary: "Track classifier matches and recurring failures over time" };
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

  if (pathname.startsWith("/configuration")) {
    return { title: "Configuration", summary: "Effective settings for the harness and its integrations" };
  }

  return { title: "Dashboard", summary: "Decisions and repository problems that need attention" };
};

const MonitorApp = (): React.JSX.Element => {
  const [actionsContainer, setActionsContainer] = useState<HTMLDivElement | null>(null);
  const location = useLocation();
  const state = useDashboard();
  const dashboard = state.dashboard;
  const title = pageTitle(location.pathname);
  const fillContent = location.pathname.startsWith("/configuration") && !(state.loading && !dashboard);

  let page: React.JSX.Element;

  if (location.pathname.startsWith("/analytics")) {
    page = <AnalyticsPage />;
  } else if (location.pathname.startsWith("/audit-log")) {
    page = <AuditLogPage dashboard={dashboard} />;
  } else if (location.pathname.startsWith("/workflows")) {
    page = <WorkflowsPage dashboard={dashboard} />;
  } else if (location.pathname.startsWith("/configuration")) {
    page = (
      <ConfigurationPage
        actionsContainer={actionsContainer}
        dashboard={dashboard}
        pathname={location.pathname}
        onChanged={state.refresh}
      />
    );
  } else {
    page = <DashboardPage dashboard={dashboard} onChanged={state.refresh} />;
  }

  return (
    <ApplicationLayout
      className="monitor-application app"
      navigation={
        <Navigation
          currentUrl={location.pathname}
          failedCount={
            dashboard?.operations?.filter((item) => item.status === "failed").length ??
            dashboard?.executions?.filter((item) => item.status === "failed").length ??
            0
          }
          reviewCount={dashboard?.summary.needs_review_count ?? 0}
          configurationErrorCount={dashboard?.config_errors.length ?? 0}
        />
      }
    >
      <a className="skip-link" href="#main-content">
        Skip to main content
      </a>
      <main className="main-panel" id="main-content">
        <PageHeader refreshing={state.refreshing} summary={title.summary} title={title.title} />
        <div className="app-content">
          <ContentLayout className={fillContent ? "content-layout--fill" : undefined}>
            {state.error && (
              <div className="notification negative" role="alert">
                <strong>{dashboard ? "Monitor data refresh failed" : "Initial snapshot fetch failed"}</strong>
                <span>{state.error}</span>
              </div>
            )}
            {dashboard?.monitor.last_error && (
              <div className="notification negative" role="alert">
                <strong>Latest monitor cycle failed</strong>
                <span>{dashboard.monitor.last_error}</span>
              </div>
            )}
            {state.loading && !dashboard ? (
              <div className="loading-state" role="status">
                <span className="loading-indicator" aria-hidden="true" />
                <span>Loading the latest monitor snapshot</span>
              </div>
            ) : (
              page
            )}
          </ContentLayout>
        </div>
        <div ref={setActionsContainer} className="page-actions" />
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
