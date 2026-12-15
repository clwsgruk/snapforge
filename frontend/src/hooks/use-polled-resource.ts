import { useCallback, useEffect, useEffectEvent, useState } from "react";

type ResourceState<T> = { key: string | null; data: T | null; error: string | null; refreshing: boolean };

type PolledResource<T> = Omit<ResourceState<T>, "key"> & { loading: boolean; refresh: () => void };

// The key names the complete resource. A new render or reader closure must not restart its request.
// Invalidating a request aborts it and ignores late results, even if a transport ignores abort.
export const usePolledResource = <T>(
  key: string | null,
  read: (signal: AbortSignal) => Promise<T>,
  fallback: string,
  interval: number | null = 60_000,
): PolledResource<T> => {
  const [state, setState] = useState<ResourceState<T>>({ key: null, data: null, error: null, refreshing: false });
  const readCurrent = useEffectEvent(read);
  const [revision, setRevision] = useState(0);
  const refresh = useCallback((): void => setRevision((value) => value + 1), []);

  useEffect(() => {
    if (key === null) return undefined;

    const controller = new AbortController();
    let timer: number | undefined;

    const load = async (): Promise<void> => {
      setState((previous) => ({ ...previous, refreshing: true }));

      try {
        const data = await readCurrent(controller.signal);

        if (!controller.signal.aborted) setState({ key, data, error: null, refreshing: false });
      } catch (cause) {
        if (!controller.signal.aborted) {
          setState((previous) => ({
            key,
            refreshing: false,
            data: previous.key === key ? previous.data : null,
            error: cause instanceof Error ? cause.message : fallback,
          }));
        }
      } finally {
        if (!controller.signal.aborted && interval !== null) timer = window.setTimeout(() => void load(), interval);
      }
    };

    void load();

    return (): void => {
      controller.abort();

      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [fallback, interval, key, revision]);

  return {
    data: state.key === key ? state.data : null,
    error: state.key === key ? state.error : null,
    loading: key !== null && state.key !== key,
    refreshing: key !== null && state.refreshing,
    refresh,
  };
};
