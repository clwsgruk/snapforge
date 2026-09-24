import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { RemediationRun } from "@monitor/lib/dashboard-types";
import { RemediationOutput } from "@monitor/views/workflows/remediation-output";

const run: RemediationRun = {
  execution: {
    id: "repair",
    repository: "snapcrafters/example",
    kind: "remediation",
    status: "succeeded",
    outcome: "pull-request-submitted",
    attempts: 1,
    created_at: "2026-09-17T10:00:00Z",
    updated_at: "2026-09-17T10:20:00Z",
  },
  attempts: [1, 2, 3].map((number) => ({
    number,
    status: number === 3 ? "passed" : "failed",
    artifacts: [
      {
        id: `patch-${number}`,
        kind: "patch",
        label: "Patch",
        size: 20,
        created_at: "2026-09-17T10:00:00Z",
        url: `/patch-${number}`,
      },
      {
        id: `agent-${number}`,
        kind: "agent-log",
        label: "Agent log",
        size: 30,
        created_at: "2026-09-17T10:00:00Z",
        url: `/agent-${number}`,
        summary: `Repair summary ${number}`,
      },
    ],
    validation: [
      { name: "build", status: number === 3 ? "passed" : "failed", diagnostic: `Build result ${number}`, logs: [] },
    ],
  })),
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test("opens only the final patch and keeps historical output lazy", async () => {
  const fetchMock = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) => new Response(`+${typeof input === "string" ? input : ""}`));

  render(<RemediationOutput run={run} expanded={false} actions={[]} />);
  expect(screen.getByRole("heading", { name: "Final result" })).toBeVisible();
  expect(screen.getByText("Repair summary 3")).toBeVisible();
  expect(screen.queryByText("Repair summary 1")).not.toBeInTheDocument();
  await waitFor(() => expect(fetchMock).toHaveBeenCalledWith("/patch-3", expect.anything()));
  expect(fetchMock).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByText("Earlier attempts · 2"));
  fireEvent.click(screen.getByText("Attempt 1", { exact: true }));
  await waitFor(() => expect(screen.getByText("Repair summary 1")).toBeVisible());
  expect(screen.getByText("Earlier attempt · Superseded")).toBeVisible();
});

test("switches all artifact context together and returns to the latest attempt", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(
    async (input) => new Response(`+${typeof input === "string" ? input : ""}`),
  );
  render(<RemediationOutput run={run} expanded actions={[]} />);
  fireEvent.click(screen.getByRole("tab", { name: "Agent log" }));
  await waitFor(() => expect(screen.getByRole("tabpanel")).toHaveTextContent("+/agent-3"));
  fireEvent.click(screen.getByRole("button", { name: "Attempt 1 Validation failed" }));
  expect(screen.getByText("Repair summary 1")).toBeVisible();
  expect(screen.queryByText("Repair summary 3")).not.toBeInTheDocument();
  await waitFor(() => expect(screen.getByRole("tabpanel")).toHaveTextContent("+/agent-1"));
  fireEvent.click(screen.getByRole("tab", { name: "Validation" }));
  expect(within(screen.getByRole("tabpanel")).getByText("Build result 1")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Back to latest result" }));
  expect(within(screen.getByRole("tabpanel")).getByText("Build result 3")).toBeVisible();
});

test("follows a newly started attempt instead of promoting an older validated patch", () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("patch"));

  const { rerender } = render(<RemediationOutput run={run} expanded actions={[]} />);

  const updated: RemediationRun = {
    ...run,
    execution: { ...run.execution, status: "running", outcome: undefined },
    attempts: [...run.attempts, { number: 4, status: "agent-running", artifacts: [], validation: [] }],
  };

  rerender(<RemediationOutput run={updated} expanded actions={[]} />);
  expect(screen.getByText("4 of 4")).toBeVisible();
  expect(screen.getByText("No retained patch for this attempt.")).toBeVisible();
  expect(screen.queryByRole("heading", { name: "Final result" })).not.toBeInTheDocument();
});

test("does not equate a completed workflow with successful validation", () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("patch"));

  const failed: RemediationRun = {
    ...run,
    execution: { ...run.execution, outcome: "validation-failed" },
    attempts: run.attempts.slice(0, 2),
  };

  render(<RemediationOutput run={failed} expanded={false} actions={[]} />);
  expect(screen.getByText(/No validated patch/)).toBeVisible();
  expect(screen.queryByRole("heading", { name: "Final result" })).not.toBeInTheDocument();

  const patchTab = screen.getByRole("tab", { name: "Patch" });

  fireEvent.keyDown(patchTab, { key: "ArrowRight" });
  expect(screen.getByRole("tab", { name: "Validation" })).toHaveFocus();
  expect(screen.getByRole("tabpanel")).toHaveTextContent("Build result 2");
});

test("presents the pull request, summary, and commit details separately", () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("patch"));

  const structured: RemediationRun = {
    ...run,
    attempts: [
      {
        ...run.attempts[2],
        artifacts: run.attempts[2].artifacts.map((artifact) =>
          artifact.kind === "agent-log"
            ? {
                ...artifact,
                summary:
                  "The [failed release](https://example.com/run) stopped before installation.\n\nRemove the duplicate patch.",
                pr_title: "fix(snap): use upstream patch",
                commits: [
                  {
                    subject: "fix(snap): remove duplicate patch",
                    body: "Use upstream's fix.",
                    paths: ["snap/snapcraft.yaml"],
                  },
                ],
              }
            : artifact,
        ),
      },
    ],
  };

  render(<RemediationOutput run={structured} expanded actions={[]} />);
  expect(screen.getByText("fix(snap): use upstream patch")).toBeVisible();
  expect(screen.getByRole("link", { name: "failed release" })).toHaveAttribute("href", "https://example.com/run");
  expect(screen.getByText("fix(snap): remove duplicate patch")).toBeVisible();
  fireEvent.click(screen.getByText("1 file"));
  expect(screen.getByText("snap/snapcraft.yaml")).toBeVisible();
});

test("extracts legacy commit JSON without showing its raw serialization", () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("patch"));

  const legacy: RemediationRun = {
    ...run,
    attempts: [
      {
        ...run.attempts[0],
        artifacts: run.attempts[0].artifacts.map((artifact) =>
          artifact.kind === "agent-log"
            ? {
                ...artifact,
                summary:
                  'pr_title: fix(snap): remove patch\nbody: Remove the duplicate. commits: [{"subject":"fix(snap): remove patch","body":"Use upstream.","paths":["snap/snapcraft.yaml"]}]',
              }
            : artifact,
        ),
      },
    ],
  };

  render(<RemediationOutput run={legacy} expanded actions={[]} />);
  expect(screen.getAllByText("fix(snap): remove patch")).toHaveLength(2);
  expect(screen.getByText("Remove the duplicate.")).toBeVisible();
  expect(screen.queryByText(/\{"subject"/)).not.toBeInTheDocument();
});
