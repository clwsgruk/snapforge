import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import { deferred } from "@monitor/test-deferred";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

test("serializes minute polls and stops after unmount", async () => {
  vi.useFakeTimers();

  const first = deferred<number>();

  const read = vi
    .fn<(signal: AbortSignal) => Promise<number>>()
    .mockReturnValueOnce(first.promise)
    .mockResolvedValue(2);

  const { result, unmount } = renderHook(() => usePolledResource("history", read, "Failed"));

  await act(() => vi.advanceTimersByTimeAsync(120_000));
  expect(read).toHaveBeenCalledTimes(1);
  await act(async () => first.resolve(1));
  expect(result.current.data).toBe(1);
  await act(() => vi.advanceTimersByTimeAsync(60_000));
  expect(read).toHaveBeenCalledTimes(2);
  expect(result.current.data).toBe(2);
  unmount();
  expect(read.mock.calls[0]?.[0].aborted).toBe(true);
  await act(() => vi.advanceTimersByTimeAsync(120_000));
  expect(read).toHaveBeenCalledTimes(2);
});

test("refresh invalidates a pending read even when it ignores abort", async () => {
  const first = deferred<number>();

  const read = vi
    .fn<(signal: AbortSignal) => Promise<number>>()
    .mockReturnValueOnce(first.promise)
    .mockResolvedValue(2);

  const { result } = renderHook(() => usePolledResource("history", read, "Failed"));

  await act(async () => result.current.refresh());
  expect(read.mock.calls[0]?.[0].aborted).toBe(true);
  expect(result.current.data).toBe(2);
  await act(async () => first.resolve(1));
  expect(result.current.data).toBe(2);
});

test("filter changes and unmount discard stale responses and errors", async () => {
  const first = deferred<number>();
  const second = deferred<number>();

  const read = vi
    .fn<(signal: AbortSignal) => Promise<number>>()
    .mockReturnValueOnce(first.promise)
    .mockReturnValueOnce(second.promise);

  const { result, rerender, unmount } = renderHook(({ filter }) => usePolledResource(filter, read, "Failed"), {
    initialProps: { filter: "all" },
  });

  rerender({ filter: "failed" });
  expect(read.mock.calls[0]?.[0].aborted).toBe(true);
  await act(async () => first.reject(new Error("old error")));
  expect(result.current.error).toBeNull();
  expect(result.current.loading).toBe(true);
  unmount();
  await act(async () => second.resolve(2));
  expect(result.current.data).toBeNull();
});
