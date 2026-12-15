import { useCallback } from "react";

import { getDashboard } from "@monitor/app/get-dashboard";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import type { Dashboard } from "@monitor/lib/dashboard-types";

type DashboardState = {
  dashboard: Dashboard | null;
  error: string | null;
  loading: boolean;
  refreshing: boolean;
  refresh: () => void;
};

export const useDashboard = (revision: string | null = null): DashboardState => {
  const read = useCallback((signal: AbortSignal) => getDashboard(signal, revision), [revision]);

  const { data, error, ...state } = usePolledResource(
    revision === null ? "live" : `revision:${revision}`,
    read,
    "Dashboard data could not be loaded.",
    revision === null ? undefined : null,
  );

  // Preserve the last good view and any mounted drafts, but withhold its token from every action.
  const readOnly = revision !== null || error !== null || data?.stale || !data?.trusted || !data.mutations_enabled;
  const dashboard = data && readOnly ? { ...data, csrf_token: undefined, mutations_enabled: false } : data;

  return { ...state, dashboard, error };
};
