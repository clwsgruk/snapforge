import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { ExecutionPage, ExecutionRun } from "@monitor/lib/dashboard-types";
import { LatestRunSummary, RunHistory } from "@monitor/views/workflows/run-history";

const run: ExecutionRun = {
  root: {
    id: "scheduled:one",
    kind: "maintenance.scheduled-discovery",
    repository: "",
    status: "failed",
    attempts: 1,
    created_at: "2026-09-04T12:00:00Z",
    updated_at: "2026-09-04T12:05:00Z",
  },
  executions: [
    {
      id: "classify:one",
      parent_id: "scheduled:one",
      kind: "maintenance.classify-finding",
      repository: "snapcrafters/example",
      status: "failed",
      attempts: 2,
      created_at: "2026-09-04T12:01:00Z",
      updated_at: "2026-09-04T12:05:00Z",
      error: "The workflow was already cancelled. No GitHub rerun was started.",
    },
  ],
  status: "failed",
  artifacts: [],
};

const data: ExecutionPage = {
  latest: run,
  runs: [run],
  page: 1,
  page_size: 20,
  has_previous: false,
  has_next: false,
};

afterEach(cleanup);

test("counts the current change separately from historical agent attempts", () => {
  const patch = {
    id: "patch",
    kind: "patch" as const,
    label: "Patch",
    size: 20,
    created_at: run.root.created_at,
    url: "/patch",
  };

  const item: ExecutionRun = {
    ...run,
    executions: [],
    artifacts: [patch, { ...patch, id: "old-patch" }],
    remediations: [
      {
        execution: run.root,
        attempts: [
          { number: 1, status: "failed", artifacts: [{ ...patch, id: "old-patch" }], validation: [] },
          { number: 2, status: "failed", artifacts: [patch], validation: [] },
          { number: 3, status: "passed", artifacts: [patch], validation: [] },
        ],
      },
    ],
  };

  render(<RunHistory actions={[]} data={{ ...data, runs: [item] }} selectedID={null} onSelect={() => {}} />);
  expect(screen.getByText("1 change proposed · 3 agent attempts")).toBeVisible();
});

test("uses the sidebar as the only run detail surface", () => {
  const onSelect = vi.fn<(id: string) => void>();

  render(<RunHistory actions={[]} data={data} selectedID={null} onSelect={onSelect} />);

  const row = screen.getByRole("button", { name: "Open details for Run scheduled discovery" });

  fireEvent.click(row);
  expect(onSelect).toHaveBeenCalledExactlyOnceWith("scheduled:one");
  expect(screen.queryByRole("heading", { name: "Failed work" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /Expand Run/ })).not.toBeInTheDocument();
  expect(screen.queryByText(/Starts the regular inventory scan/)).not.toBeInTheDocument();
});

test("shows when the parent started instead of newer descendant activity", () => {
  const descendantUpdatedAt = "2026-09-04T13:55:00Z";

  const reusedDescendant: ExecutionRun = {
    ...run,
    executions: run.executions.map((execution) => ({ ...execution, updated_at: descendantUpdatedAt })),
  };

  const { container } = render(
    <RunHistory actions={[]} data={{ ...data, runs: [reusedDescendant] }} selectedID={null} onSelect={() => {}} />,
  );

  expect(screen.getByRole("columnheader", { name: "Started" })).toBeInTheDocument();
  expect(screen.queryByRole("columnheader", { name: "Updated" })).not.toBeInTheDocument();
  expect(container.querySelector("time")).toHaveAttribute("datetime", run.root.created_at);
  expect(container.querySelector("time")).not.toHaveAttribute("datetime", descendantUpdatedAt);
});

test("omits the scheduled-run description from the latest summary", () => {
  render(<LatestRunSummary actions={[]} run={run} onSelect={() => {}} />);
  expect(screen.getByRole("heading", { name: "Run scheduled discovery" })).toBeInTheDocument();
  expect(screen.queryByText(/Starts the regular inventory scan/)).not.toBeInTheDocument();
});
