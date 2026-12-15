import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { emptyDashboard } from "@monitor/test-dashboard";
import { deferred } from "@monitor/test-deferred";

import { useDashboard } from "./use-dashboard";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

test.each([{ stale: true }, { trusted: false }, { mutations_enabled: false }])(
  "withholds the operator token from read-only views (%j)",
  async (flags) => {
    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async () => Response.json({ ...emptyDashboard, ...flags })),
    );

    const { result } = renderHook(() => useDashboard());

    await waitFor(() => expect(result.current.dashboard?.data_sha).toBe(emptyDashboard.data_sha));
    expect(result.current.dashboard?.csrf_token).toBeUndefined();
  },
);

test("a pinned dashboard stays read-only and does not poll", async () => {
  vi.useFakeTimers();

  const read = vi.fn<typeof fetch>(async () => Response.json(emptyDashboard));

  vi.stubGlobal("fetch", read);

  const { result } = renderHook(() => useDashboard(emptyDashboard.data_sha));

  await act(() => vi.advanceTimersByTimeAsync(120_000));
  expect(read).toHaveBeenCalledTimes(1);
  expect(result.current.dashboard?.data_sha).toBe(emptyDashboard.data_sha);
  expect(result.current.dashboard?.csrf_token).toBeUndefined();
});

test("an action during a poll supersedes the pending read without clearing the displayed snapshot", async () => {
  vi.useFakeTimers();

  const poll = deferred<Response>();
  const next = { ...emptyDashboard, data_sha: "b".repeat(40) };

  const read = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(Response.json(emptyDashboard))
    .mockReturnValueOnce(poll.promise)
    .mockResolvedValueOnce(Response.json(next));

  vi.stubGlobal("fetch", read);

  const { result } = renderHook(() => useDashboard());

  await act(() => vi.advanceTimersByTimeAsync(0));
  await act(() => vi.advanceTimersByTimeAsync(60_000));
  expect(result.current.refreshing).toBe(true);
  expect(result.current.dashboard).toEqual(emptyDashboard);
  await act(async () => result.current.refresh());
  expect(result.current.dashboard).toEqual(next);
  await act(async () => poll.resolve(Response.json(emptyDashboard)));
  expect(result.current.dashboard).toEqual(next);
});
