import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import DashboardPage from "@monitor/views/dashboard/dashboard-page";

const dashboard: Dashboard = {
  schema_version: 3,
  collected_at: "2026-09-02T12:00:00Z",
  repository_source: "snapcrafters/tokenator:tokenator.yaml",
  repositories: ["snapcrafters/example"],
  failed_runs: [
    {
      repo: "snapcrafters/example",
      id: 42,
      name: "Release",
      display_title: "Build stable snap",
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
  audit_log: [],
  findings: [
    {
      id: "finding-1",
      repository: "snapcrafters/example",
      kind: "workflow",
      status: "open",
      summary: "Build failed",
      source_url: "https://github.com/snapcrafters/example/actions/runs/42",
      first_seen_at: "2026-09-02T12:00:00Z",
      last_seen_at: "2026-09-02T12:00:00Z",
    },
  ],
  configuration: { "write-actions": true },
  monitor: { running: true },
  summary: { repository_count: 1, failed_count: 1, in_progress_count: 0, needs_review_count: 0, health: "attention" },
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test("makes repository identity and the original failure prominent", () => {
  render(<DashboardPage dashboard={dashboard} onChanged={() => {}} />);
  expect(screen.getByText("snapcrafters/example")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Open failed run" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/actions/runs/42",
  );
  expect(screen.getByText("Build stable snap")).toBeInTheDocument();
});

test("starts remediation with optional human guidance", async () => {
  const withAction: Dashboard = {
    ...dashboard,
    csrf_token: "csrf-token",
    action_items: [
      {
        id: "review:one",
        kind: "classification-review",
        repository: "snapcrafters/example",
        finding_id: "finding-1",
        title: "Classify Build failed",
        summary: "Likely a recipe error",
        state: "pending",
        binding_hash: "binding",
        nonce: "nonce",
        created_at: "2026-09-02T12:00:00Z",
      },
    ],
  };
  const changed = vi.fn<() => void>();
  const fetchMock = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValue(new Response(JSON.stringify({ status: "accepted" }), { status: 202 }));
  render(<DashboardPage dashboard={withAction} onChanged={changed} />);
  fireEvent.change(screen.getByLabelText(/Guidance for the remediation agent/), {
    target: { value: "Keep the existing grade." },
  });
  fireEvent.click(screen.getByRole("button", { name: "Start remediation" }));
  await waitFor(() => expect(changed).toHaveBeenCalledOnce());
  expect(fetchMock).toHaveBeenCalledWith(
    "/api/v1/actions/review%3Aone/decision",
    expect.objectContaining({
      body: JSON.stringify({
        nonce: "nonce",
        binding_hash: "binding",
        state: "approved",
        disposition: "non-transient",
        guidance: "Keep the existing grade.",
      }),
    }),
  );
});

test("explains dismissal and the single rerun", () => {
  const withAction: Dashboard = {
    ...dashboard,
    action_items: [
      {
        id: "review:one",
        kind: "classification-review",
        repository: "snapcrafters/example",
        title: "Classify Build failed",
        summary: "Uncertain",
        state: "pending",
        binding_hash: "binding",
        nonce: "nonce",
        created_at: "2026-09-02T12:00:00Z",
      },
    ],
  };
  render(<DashboardPage dashboard={withAction} onChanged={() => {}} />);
  expect(screen.getByRole("button", { name: "Rerun failed jobs once" })).toBeInTheDocument();
  expect(screen.getByText(/Dismiss closes this review/)).toBeInTheDocument();
});
