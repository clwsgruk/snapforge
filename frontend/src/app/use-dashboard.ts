import { useCallback, useEffect, useRef, useState } from "react";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import { getDashboard } from "@monitor/lib/get-dashboard";

const POLL_INTERVAL = 60_000;

export type DashboardState = {
  dashboard: Dashboard | null;
  error: string | null;
  loading: boolean;
  refreshing: boolean;
  lastRefreshedAt: number | null;
  nextRefreshAt: number | null;
  now: number;
  refresh: () => void;
};

export const useDashboard = (): DashboardState => {
  const [dashboard, setDashboard] = useState<Dashboard | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [lastRefreshedAt, setLastRefreshedAt] = useState<number | null>(null);
  const [nextRefreshAt, setNextRefreshAt] = useState<number | null>(null);
  const [now, setNow] = useState(Date.now);
  const generation = useRef(0);

  const load = useCallback(async (signal?: AbortSignal): Promise<void> => {
    const request = ++generation.current;
    setRefreshing(true);
    try {
      const next = await getDashboard(signal);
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
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;
    let active = true;
    const poll = (): void => {
      void load(controller.signal).finally(() => {
        if (!active) return;
        setNextRefreshAt(Date.now() + POLL_INTERVAL);
        timer = window.setTimeout(poll, POLL_INTERVAL);
      });
    };
    timer = window.setTimeout(poll, 0);
    return (): void => {
      active = false;
      controller.abort();
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [load]);

  useEffect(() => {
    const clock = window.setInterval(() => setNow(Date.now()), 1_000);
    return (): void => window.clearInterval(clock);
  }, []);

  return {
    dashboard,
    error,
    loading,
    refreshing,
    lastRefreshedAt,
    nextRefreshAt,
    now,
    refresh: () => {
      if (!refreshing) void load();
    },
  };
};
