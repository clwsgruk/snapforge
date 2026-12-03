import { useCallback, useEffect, useRef, useState } from "react";

import { getDashboard } from "@monitor/app/get-dashboard";
import type { Dashboard } from "@monitor/lib/dashboard-types";

const POLL_INTERVAL = 60_000;

export type DashboardState = {
  dashboard: Dashboard | null;
  error: string | null;
  loading: boolean;
  refreshing: boolean;
  lastRefreshedAt: number | null;
  refresh: () => void;
};

export const useDashboard = (revision: string | null = null): DashboardState => {
  const [dashboard, setDashboard] = useState<Dashboard | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [lastRefreshedAt, setLastRefreshedAt] = useState<number | null>(null);
  const generation = useRef(0);

  const load = useCallback(
    async (signal?: AbortSignal): Promise<void> => {
      const request = ++generation.current;

      setRefreshing(true);

      try {
        const next = await getDashboard(signal, revision);

        if (request !== generation.current) return;

        setDashboard(next);
        setError(null);
        setLastRefreshedAt(Date.now());
      } catch (caught) {
        if (caught instanceof DOMException && caught.name === "AbortError") return;

        if (request !== generation.current) return;

        setError(caught instanceof Error ? caught.message : "Dashboard data could not be loaded.");
        setLastRefreshedAt(Date.now());
      } finally {
        if (request === generation.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [revision],
  );

  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;
    let active = true;

    const poll = (): void => {
      void load(controller.signal).finally(() => {
        if (!active || revision !== null) return;

        timer = window.setTimeout(poll, POLL_INTERVAL);
      });
    };

    timer = window.setTimeout(poll, 0);

    return (): void => {
      active = false;
      controller.abort();

      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [load, revision]);

  return {
    dashboard,
    error,
    loading,
    refreshing,
    lastRefreshedAt,
    refresh: (): void => {
      if (!refreshing) void load();
    },
  };
};
