import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import DashboardPage from "@monitor/views/dashboard/dashboard-page";
import type { Dashboard } from "@monitor/views/dashboard/dashboard.types";

const dashboard: Dashboard = {
  schema_version: 3,
  collected_at: "2026-09-02T12:00:00Z",
  repository_source: "snapcrafters/tokenator:tokenator.yaml",
  repositories: ["snapcrafters/example"],
  failed_runs: [
    {
      repo: "snapcrafters/audit-target",
      id: 42,
      name: "Release",
      role: "release-to-candidate",
      conclusion: "failure",
      html_url: "https://github.com/snapcrafters/example/actions/runs/42",
    },
  ],
  in_progress_runs: [],
  disabled_workflows: [],
  workflow_filename_drift: [],
  pull_requests: [],
  testing_issues: [],
  config_errors: [],
  classifications: [],
  actions: [],
  audit_log: [
    {
      id: 1,
      recorded_at: "2026-09-02T12:00:30Z",
      repo: "snapcrafters/example",
      action: "rerun",
      mode: "dry-run",
      status: "planned",
      reason: "dry-run: GitHub write APIs not called",
    },
  ],
  configuration: {
    "maintenance-schedule": "0 0 * * * *",
    "guardrails-enabled": true,
    "write-actions": false,
  },
  monitor: { running: false, last_finished: "2026-09-02T12:00:30Z" },
  summary: {
    repository_count: 1,
    failed_count: 1,
    in_progress_count: 0,
    needs_review_count: 0,
    health: "attention",
  },
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test("renders current workflow health from the API", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(JSON.stringify(dashboard), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }),
  );

  render(<DashboardPage />);

  await waitFor(() => expect(screen.getByText("example")).toBeInTheDocument());
  expect(screen.getByRole("heading", { name: "Repository health" })).toBeInTheDocument();
  expect(screen.getByText("Release to candidate")).toBeInTheDocument();
  expect(screen.getByText("Failed 1")).toBeInTheDocument();
  expect(screen.getByText(/Last refresh/)).toBeInTheDocument();
  expect(screen.getByText(/Next refresh in/)).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Automation audit" })).toBeInTheDocument();
  expect(screen.getByText(/Engine/)).toHaveTextContent("DBOS SQLite");
  expect(screen.getByText(/dry-run: GitHub write APIs not called/)).toBeInTheDocument();
});

test("shows progress while a manual refresh is in flight", async () => {
  let finishRefresh: ((response: Response) => void) | undefined;
  const pendingRefresh = new Promise<Response>((resolve) => {
    finishRefresh = resolve;
  });
  vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(
      new Response(JSON.stringify(dashboard), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    )
    .mockReturnValueOnce(pendingRefresh);

  render(<DashboardPage />);
  const refreshButton = await screen.findByRole("button", { name: "Refresh dashboard" });

  fireEvent.click(refreshButton);

  expect(screen.getByRole("button", { name: "Refreshing dashboard" })).toHaveAttribute("aria-disabled", "true");
  expect(screen.getByRole("progressbar", { name: "Refreshing dashboard data" })).toBeInTheDocument();
  expect(screen.getByText("Refreshing…")).toBeInTheDocument();

  finishRefresh?.(
    new Response(JSON.stringify(dashboard), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }),
  );

  await waitFor(() => expect(screen.getByRole("button", { name: "Refresh dashboard" })).toBeEnabled());
  expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
});

test("shows an accessible error notification when no snapshot exists", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(JSON.stringify({ error: "No monitor snapshot is available yet." }), {
      status: 503,
      headers: { "Content-Type": "application/json" },
    }),
  );

  render(<DashboardPage />);

  await waitFor(() => expect(screen.getByText("No monitor snapshot is available yet.")).toBeInTheDocument());
  expect(screen.getByText("Monitor data unavailable")).toBeInTheDocument();
});

test("shows the latest scheduler failure without hiding the previous snapshot", async () => {
  const failedCycle: Dashboard = {
    ...dashboard,
    monitor: {
      running: false,
      last_finished: "2026-09-02T13:00:00Z",
      last_error: "collect: authentication failed",
    },
  };
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(JSON.stringify(failedCycle), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }),
  );

  render(<DashboardPage />);

  await waitFor(() => expect(screen.getByText("Latest monitor cycle failed")).toBeInTheDocument());
  expect(screen.getByText("collect: authentication failed")).toBeInTheDocument();
  expect(screen.getAllByText("unhealthy")).toHaveLength(2);
  expect(screen.getByText("example")).toBeInTheDocument();
});

test("filters runs and exposes the review queue without a page load", async () => {
  const withReview: Dashboard = {
    ...dashboard,
    classifications: [
      {
        repo: "snapcrafters/example",
        run_url: "https://github.com/snapcrafters/example/actions/runs/42",
        workflow_role: "release-to-candidate",
        root_cause_summary: "The recipe needs operator review.",
        class: "snap-recipe-breakage",
        confidence: "high",
        recommended_action: "remediation-pr-needed",
        safe_to_automate: false,
        evidence: ["build failed"],
        needs_human: true,
      },
    ],
    summary: { ...dashboard.summary, needs_review_count: 1 },
  };
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(JSON.stringify(withReview), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }),
  );

  render(<DashboardPage />);
  await waitFor(() => expect(screen.getByText("example")).toBeInTheDocument());

  fireEvent.change(screen.getByRole("searchbox", { name: "Filter repositories and workflows" }), {
    target: { value: "not-present" },
  });
  expect(screen.getByText("No current failures")).toBeInTheDocument();

  fireEvent.click(screen.getByRole("link", { name: "Needs review 1" }));
  expect(screen.getByText("The recipe needs operator review.")).toBeInTheDocument();
  expect(screen.getByText("snap-recipe-breakage")).toBeInTheDocument();
});

test("submits a bound remediation approval from the maintenance queue", async () => {
  const withAction: Dashboard = {
    ...dashboard,
    csrf_token: "csrf-token",
    action_items: [
      {
        id: "approve:proposal-1",
        kind: "remediation-approval",
        repository: "snapcrafters/example",
        title: "Approve pull request: fix build",
        summary: "Validation passed",
        state: "pending",
        binding_hash: "binding",
        nonce: "nonce",
        created_at: "2026-09-02T12:00:00Z",
      },
    ],
    executions: [],
  };
  const fetchMock = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(new Response(JSON.stringify(withAction), { status: 200 }))
    .mockResolvedValueOnce(new Response(JSON.stringify({ status: "accepted" }), { status: 202 }))
    .mockResolvedValue(new Response(JSON.stringify({ ...withAction, action_items: [] }), { status: 200 }));

  render(<DashboardPage />);
  fireEvent.click(await screen.findByRole("button", { name: "Approve PR" }));

  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3));
  const request = fetchMock.mock.calls[1];
  expect(request[0]).toBe("/api/v1/actions/approve%3Aproposal-1/decision");
  expect(request[1]).toMatchObject({
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-CSRF-Token": "csrf-token" },
  });
  expect(request[1]?.body).toBe(JSON.stringify({ nonce: "nonce", binding_hash: "binding", state: "approved" }));
});
