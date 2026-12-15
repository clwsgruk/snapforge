import { act, cleanup, render, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { operations } from "@monitor/test-operations";

import { type AgentRun, sessionsFor } from "./agent-run";
import { SessionCards, useOperationSessions } from "./operation-sessions";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const jobs = (...digests: string[]): AgentRun[] =>
  sessionsFor({
    ...operations[0],
    kind: "classify",
    public_evidence: digests.map((digest, index) => {
      const name = `job-${index + 1}-session.json`;

      return {
        event_id: "evt-classify",
        member: name,
        ref: { name, iteration: 0, kind: "session", size: 100, digest },
      };
    }),
  });

const session = { model: "agent", cost_usd: 0.01, status: "completed", result: "done", transcript: "Assistant: done" };
const revision = "a".repeat(40);

test("shares immutable reads across jobs, retries only missing records and still counts each invocation", async () => {
  const runs = jobs("A", "B", "A");
  const recovered = { ...session, result: "recovered" };

  const request = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(Response.json(session))
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(Response.json(recovered));

  vi.stubGlobal("fetch", request);

  const { result } = renderHook(() => useOperationSessions([...runs], revision));

  await waitFor(() => expect(result.current.data).toEqual([session, null, session]));
  expect(request).toHaveBeenCalledTimes(2);

  act(() => result.current.refresh());
  await waitFor(() => expect(result.current.data).toEqual([session, recovered, session]));
  expect(request).toHaveBeenCalledTimes(3);
  expect(request.mock.calls[2][0]).toBe(request.mock.calls[1][0]);

  render(
    <SessionCards runs={runs} revision={revision} sessions={result.current.data} retry={result.current.refresh} />,
  );
  expect(screen.getByText("Total cost (USD)")).toBeVisible();
  expect(screen.getByText("$0.03")).toBeVisible();
  expect(screen.getByText("Job 1 · Completed")).toBeVisible();
  expect(screen.getByText("Job 3 · Completed")).toBeVisible();
});

test("a new revision discards successful reads and cancels pending batches after six concurrent requests", async () => {
  const runs = jobs("A", "B", "C", "D", "E", "F", "G");

  let release: () => void = () => {};

  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });

  const request = vi.fn<typeof fetch>(async () => {
    await gate;

    return Response.json(session);
  });

  vi.stubGlobal("fetch", request);

  const { result, rerender } = renderHook((sha: string) => useOperationSessions(runs, sha), { initialProps: revision });

  expect(request).toHaveBeenCalledTimes(6);
  rerender("b".repeat(40));
  expect(request.mock.calls[0][1]?.signal?.aborted).toBe(true);
  release();
  await waitFor(() => expect(result.current.data).toEqual(runs.map(() => session)));
  expect(request).toHaveBeenCalledTimes(13);

  const updated = { ...session, result: "new revision" };

  request.mockImplementation(async () => Response.json(updated));
  rerender("c".repeat(40));
  expect(result.current.data).toBeNull();
  await waitFor(() => expect(result.current.data).toEqual(runs.map(() => updated)));
});
