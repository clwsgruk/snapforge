import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { ExecutionDetail } from "@monitor/lib/dashboard-types";
import { deferred } from "@monitor/test-deferred";
import { useExecutionController } from "@monitor/views/workflows/use-execution-controller";

const detail: ExecutionDetail = {
  id: "one",
  kind: "finding",
  repository: "snapcrafters/example",
  status: "queued",
  attempts: 1,
  created_at: "2026-09-05T00:00:00Z",
  updated_at: "2026-09-05T00:00:00Z",
  workflow_name: "maintenance.finding",
  steps: [],
};

const response = (value: unknown): Response => new Response(JSON.stringify(value));

const controls = (): { onChanged: () => void; refreshHistory: () => void; selectExecution: (id: string) => void } => ({
  onChanged: vi.fn<() => void>(),
  refreshHistory: vi.fn<() => void>(),
  selectExecution: vi.fn<(id: string) => void>(),
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

test("polls a selected run from queued through completion", async () => {
  vi.useFakeTimers();

  const fetchMock = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(response(detail))
    .mockResolvedValueOnce(response({ ...detail, status: "running" }))
    .mockResolvedValueOnce(response({ ...detail, status: "succeeded", steps: [{ id: 1, name: "done" }] }));

  vi.stubGlobal("fetch", fetchMock);

  const callbacks = controls();
  const { result } = renderHook(() => useExecutionController({ selectedID: "one", csrfToken: "csrf", ...callbacks }));

  await act(async () => {});
  expect(result.current.detail?.status).toBe("queued");
  await act(() => vi.advanceTimersByTimeAsync(60_000));
  expect(result.current.detail?.status).toBe("running");
  await act(() => vi.advanceTimersByTimeAsync(60_000));
  expect(result.current.detail?.status).toBe("succeeded");
  expect(result.current.detail?.steps).toHaveLength(1);
});

test("cancellation refreshes the selected detail and history, preventing duplicate controls", async () => {
  const cancelled = deferred<Response>();

  const fetchMock = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(response({ ...detail, status: "running" }))
    .mockReturnValueOnce(cancelled.promise)
    .mockResolvedValueOnce(response({ ...detail, status: "cancelled" }));

  vi.stubGlobal("fetch", fetchMock);

  const callbacks = controls();
  const { result } = renderHook(() => useExecutionController({ selectedID: "one", csrfToken: "csrf", ...callbacks }));

  await act(async () => {});

  let pending: Promise<void> | undefined;

  act(() => {
    pending = result.current.cancel();
  });
  expect(result.current.busy).toBe(true);
  await act(async () => result.current.cancel());
  expect(fetchMock).toHaveBeenCalledTimes(2);
  await act(async () => {
    cancelled.resolve(new Response("{}"));
    await pending;
  });
  expect(result.current.detail?.status).toBe("cancelled");
  expect(result.current.busy).toBe(false);
  expect(callbacks.refreshHistory).toHaveBeenCalledOnce();
  expect(callbacks.onChanged).toHaveBeenCalledOnce();
});

test("changing selection ignores late execution details", async () => {
  const first = deferred<Response>();

  vi.stubGlobal(
    "fetch",
    vi
      .fn<typeof fetch>()
      .mockReturnValueOnce(first.promise)
      .mockResolvedValueOnce(response({ ...detail, id: "two", status: "failed" })),
  );

  const callbacks = controls();

  const { result, rerender } = renderHook(
    ({ selectedID }) => useExecutionController({ selectedID, csrfToken: "csrf", ...callbacks }),
    {
      initialProps: { selectedID: "one" },
    },
  );

  await act(async () => rerender({ selectedID: "two" }));
  expect(result.current.detail?.id).toBe("two");
  await act(async () => first.resolve(response(detail)));
  expect(result.current.detail?.id).toBe("two");
});

test("a completed rerun request does not navigate away from a newer selection", async () => {
  const rerun = deferred<Response>();

  vi.stubGlobal(
    "fetch",
    vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(response({ ...detail, status: "failed" }))
      .mockReturnValueOnce(rerun.promise)
      .mockResolvedValue(response({ ...detail, id: "two" })),
  );

  const callbacks = controls();

  const { result, rerender } = renderHook(
    ({ selectedID }) => useExecutionController({ selectedID, csrfToken: "csrf", ...callbacks }),
    {
      initialProps: { selectedID: "one" },
    },
  );

  await act(async () => {});

  let pending: Promise<void> | undefined;

  act(() => {
    pending = result.current.rerun();
  });
  await act(async () => rerender({ selectedID: "two" }));
  await act(async () => {
    rerun.resolve(response({ execution_id: "rerun:one" }));
    await pending;
  });
  expect(callbacks.selectExecution).not.toHaveBeenCalled();
  expect(result.current.detail?.id).toBe("two");
});
