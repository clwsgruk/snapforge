import { useCallback, useEffect, useMemo, useState } from "react";

type ResourceState<T> = { key: string | null; data: T | null; error: string | null };

type PolledResource<T> = Pick<ResourceState<T>, "data" | "error"> & { loading: boolean; refresh: () => void };

// Serial polling shared by run history, action history and execution details.
// Invalidating a request aborts it and ignores late results, even if a transport ignores abort.
export const usePolledResource = <T>(
  key: string | null,
  read: (signal: AbortSignal) => Promise<T>,
  fallback: string,
  interval: number | null = 60_000,
): PolledResource<T> => {
  const [state, setState] = useState<ResourceState<T>>({ key: null, data: null, error: null });
  const [revision, setRevision] = useState(0);
  const refresh = useCallback((): void => setRevision((value) => value + 1), []);
  const request = useMemo(() => ({ key, revision }), [key, revision]);

  useEffect(() => {
    const requestKey = request.key;

    if (requestKey === null) return (): void => {};

    const controller = new AbortController();
    let active = true;
    let timer: number | undefined;

    const load = async (): Promise<void> => {
      try {
        const data = await read(controller.signal);

        if (active) setState({ key: requestKey, data, error: null });
      } catch (cause) {
        if (active) {
          setState((previous) => ({
            key: requestKey,
            data: previous.key === requestKey ? previous.data : null,
            error: cause instanceof Error ? cause.message : fallback,
          }));
        }
      } finally {
        if (active && interval !== null) timer = window.setTimeout(() => void load(), interval);
      }
    };

    void load();

    return (): void => {
      active = false;
      controller.abort();

      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [fallback, interval, read, request]);

  return {
    data: state.key === key ? state.data : null,
    error: state.key === key ? state.error : null,
    loading: key !== null && state.key !== key,
    refresh,
  };
};
