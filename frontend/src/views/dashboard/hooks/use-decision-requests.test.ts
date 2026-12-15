import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import type { ActionRequest } from "@monitor/lib/submit-action";
import { emptyDashboard } from "@monitor/test-dashboard";
import { useDecisionRequests } from "@monitor/views/dashboard/hooks/use-decision-requests";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const loseResponses = (): ActionRequest[] => {
  const posts: ActionRequest[] = [];

  vi.spyOn(globalThis, "fetch").mockImplementation(async (_, init) => {
    posts.push(await new Response(init?.body).json());

    throw new Error("Response lost");
  });

  return posts;
};

test.each(["binding", "guidance", "verb"])(
  "retry after a lost response requires confirmation to change the %s",
  async (changed) => {
    const confirm = vi.fn<(message: string) => boolean>().mockReturnValueOnce(false).mockReturnValueOnce(true);

    vi.stubGlobal("confirm", confirm);

    const posts = loseResponses();

    const dashboard = {
      ...emptyDashboard,
      allowed_controls: [
        { action: "revise" as const, subject_id: "card", binding_hash: "a", enabled: true },
        { action: "revise" as const, subject_id: "card", binding_hash: "b", enabled: true },
        { action: "approve" as const, subject_id: "card", binding_hash: "a", enabled: true },
      ],
    };

    const { result } = renderHook(() => useDecisionRequests(dashboard, () => {}));

    const sendChanged = (): Promise<void> =>
      result.current.send(changed === "verb" ? "approve" : "revise", "card", changed === "binding" ? "b" : "a", {
        guidance: changed === "guidance" ? "two" : "one",
      });

    await act(async () => {
      await Promise.all([
        result.current.send("revise", "card", "a", { guidance: " one " }),
        result.current.send("approve", "card", "a"),
      ]);
    });
    expect(posts).toEqual([
      {
        request_id: expect.stringMatching(/^req-/),
        action: "revise",
        subject_id: "card",
        expected_binding: "a",
        guidance: "one",
      },
    ]);
    await act(sendChanged);
    expect(confirm).toHaveBeenCalledWith(expect.stringContaining(posts[0].request_id));
    expect(posts).toHaveLength(1);
    await act(() => result.current.send("revise", "card", "a", { guidance: "one" }));
    expect(posts[1]).toEqual(posts[0]);
    await act(sendChanged);
    expect(posts).toHaveLength(3);
    expect(posts[2].request_id).not.toBe(posts[0].request_id);
  },
);

test("a lost response cannot pin an old request ID after the published action rotates out", async () => {
  const posts = loseResponses();

  const dashboard: Dashboard = {
    ...emptyDashboard,
    allowed_controls: [{ action: "rerun", subject_id: "card", binding_hash: "hash", enabled: true }],
  };

  const { result, rerender } = renderHook((snapshot: Dashboard) => useDecisionRequests(snapshot, () => {}), {
    initialProps: dashboard,
  });

  await act(() => result.current.send("rerun", "card", "hash"));
  expect(result.current.error?.message).toBe("Response lost");
  rerender({
    ...dashboard,
    pending_actions: [
      {
        id: "card",
        request_id: posts[0].request_id,
        kind: "rerun",
        repository: "org/project",
        title: "Rerun",
        summary: "",
        state: "acknowledged",
        binding_hash: "hash",
        created_at: dashboard.collected_at,
      },
    ],
  });
  expect(result.current.error).toBeNull();
  rerender(dashboard);
  await act(() => result.current.send("rerun", "card", "hash"));
  expect(posts[1].request_id).not.toBe(posts[0].request_id);
});

test("concurrent requests use separate subject guards, even for object property names", async () => {
  const posts = loseResponses();
  const ids = ["constructor", "toString"];
  const allowed_controls = ids.map((subject_id) => ({ action: "retry" as const, subject_id, enabled: true }));
  const dashboard = { ...emptyDashboard, allowed_controls };
  const { result } = renderHook(() => useDecisionRequests(dashboard, () => {}));

  await act(async () => {
    await Promise.all([...ids, ...ids].map((id) => result.current.send("retry", id, "")));
  });
  expect(posts.map((post) => post.subject_id)).toEqual(ids);
  expect(posts[0].request_id).not.toBe(posts[1].request_id);
});
