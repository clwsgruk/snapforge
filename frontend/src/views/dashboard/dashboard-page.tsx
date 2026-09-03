import { ApplicationLayout, ContentLayout } from "@canonical/react-ds-app";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { ActivitySections } from "@monitor/views/dashboard/components/activity-sections";
import { AutomationSection } from "@monitor/views/dashboard/components/automation-section";
import { MaintenanceSection } from "@monitor/views/dashboard/components/maintenance-section";
import { Navigation } from "@monitor/views/dashboard/components/navigation";
import { PageHeader } from "@monitor/views/dashboard/components/page-header";
import { StatusBar } from "@monitor/views/dashboard/components/status-bar";
import { SummaryStrip } from "@monitor/views/dashboard/components/summary-strip";
import { WorkflowPanel, type WorkflowView } from "@monitor/views/dashboard/components/workflow-panel";
import type { Dashboard } from "@monitor/views/dashboard/dashboard.types";
import { getDashboard } from "@monitor/views/dashboard/lib/get-dashboard";

const POLL_INTERVAL = 60_000;

const DashboardPage = (): React.JSX.Element => {
  const [dashboard, setDashboard] = useState<Dashboard | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [lastRefreshedAt, setLastRefreshedAt] = useState<number | null>(null);
  const [nextRefreshAt, setNextRefreshAt] = useState<number | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const [query, setQuery] = useState("");
  const [view, setView] = useState<WorkflowView>("failures");
  const refreshGeneration = useRef(0);

  const refresh = useCallback(async (signal?: AbortSignal): Promise<void> => {
    const generation = ++refreshGeneration.current;
    setRefreshing(true);
    try {
      const next = await getDashboard(signal);
      if (generation !== refreshGeneration.current) return;
      setDashboard(next);
      setError(null);
      setLastRefreshedAt(Date.now());
    } catch (caught) {
      if (caught instanceof DOMException && caught.name === "AbortError") return;
      if (generation !== refreshGeneration.current) return;
      setError(caught instanceof Error ? caught.message : "Dashboard data could not be loaded.");
      setLastRefreshedAt(Date.now());
    } finally {
      if (generation === refreshGeneration.current) {
        setLoading(false);
        setRefreshing(false);
      }
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    let active = true;
    let refreshTimer: number | undefined;

    const poll = (): void => {
      void refresh(controller.signal).finally(() => {
        if (!active) return;
        const next = Date.now() + POLL_INTERVAL;
        setNextRefreshAt(next);
        refreshTimer = window.setTimeout(poll, POLL_INTERVAL);
      });
    };
    refreshTimer = window.setTimeout(poll, 0);

    return (): void => {
      active = false;
      controller.abort();
      if (refreshTimer !== undefined) window.clearTimeout(refreshTimer);
    };
  }, [refresh]);

  useEffect(() => {
    const clock = window.setInterval(() => setNow(Date.now()), 1_000);
    return (): void => window.clearInterval(clock);
  }, []);

  const visibleRuns = useMemo(() => {
    const runs = view === "active" ? dashboard?.in_progress_runs : dashboard?.failed_runs;
    const normalized = query.trim().toLowerCase();
    return (runs ?? []).filter((run) =>
      `${run.repo} ${run.name} ${run.role} ${run.display_title ?? ""}`.toLowerCase().includes(normalized),
    );
  }, [dashboard, query, view]);

  const serviceHealth = dashboard?.monitor.last_error ? "unhealthy" : (dashboard?.summary.health ?? "connecting");
  const reviewCount = dashboard?.summary.needs_review_count ?? 0;
  const requestRefresh = (): void => {
    if (!refreshing) void refresh();
  };

  return (
    <ApplicationLayout
      className="monitor-application app"
      navigation={
        <Navigation
          serviceHealth={serviceHealth}
          failedCount={dashboard?.summary.failed_count ?? 0}
          reviewCount={reviewCount}
        />
      }
    >
      <a className="skip-link" href="#main-content">
        Skip to main content
      </a>

      <main className="main-panel" id="main-content">
        <PageHeader
          dashboard={dashboard}
          refreshing={refreshing}
          lastRefreshedAt={lastRefreshedAt}
          nextRefreshAt={nextRefreshAt}
          now={now}
          onRefresh={requestRefresh}
        />

        <div className="app-content">
          <ContentLayout>
            <SummaryStrip
              repositories={dashboard?.summary.repository_count ?? 0}
              failed={dashboard?.summary.failed_count ?? 0}
              inProgress={dashboard?.summary.in_progress_count ?? 0}
              needsReview={reviewCount}
            />

            {error && (
              <div className="notification negative" role="alert">
                <strong>Monitor data unavailable</strong>
                <span>{error}</span>
              </div>
            )}

            {dashboard?.monitor.last_error && (
              <div className="notification negative" role="alert">
                <strong>Latest monitor cycle failed</strong>
                <span>{dashboard.monitor.last_error}</span>
              </div>
            )}

            {loading && !dashboard && (
              <div className="loading-state" role="status">
                <span className="loading-indicator" aria-hidden="true" />
                <span>Loading the latest monitor snapshot</span>
              </div>
            )}
            {dashboard && (
              <>
                <WorkflowPanel
                  dashboard={dashboard}
                  runs={visibleRuns}
                  query={query}
                  view={view}
                  reviewCount={reviewCount}
                  onQueryChange={setQuery}
                  onViewChange={setView}
                />
                <MaintenanceSection dashboard={dashboard} onChanged={requestRefresh} />
                <ActivitySections dashboard={dashboard} />
                <AutomationSection actions={dashboard.audit_log} configuration={dashboard.configuration} />
              </>
            )}
          </ContentLayout>
        </div>
        <StatusBar
          serviceHealth={serviceHealth}
          collectedAt={dashboard?.collected_at}
          repositorySource={dashboard?.repository_source}
        />
      </main>
    </ApplicationLayout>
  );
};

export default DashboardPage;
