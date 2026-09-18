import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import DashboardPage from "@monitor/views/dashboard/dashboard-page";

const dashboard: Dashboard = {
  schema_version: 3,
  application_version: "1234567890abcdef",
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
  expect(screen.getByText("example")).toBeInTheDocument();
  expect(screen.queryByText("snapcrafters/example")).not.toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Open failed workflow for example" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/actions/runs/42",
  );
  expect(screen.getByText("Build stable snap")).toBeInTheDocument();
  expect(screen.getByText("A failure explanation has not been recorded yet.")).toBeInTheDocument();
});

test("keeps the empty operator queue concise", () => {
  render(<DashboardPage dashboard={dashboard} onChanged={() => {}} />);
  expect(screen.getByText("No decisions pending.")).toHaveClass("quiet-empty");
  expect(screen.queryByText("You’re all caught up")).not.toBeInTheDocument();
  expect(screen.queryByText(/Remediation runs automatically/)).not.toBeInTheDocument();
});

test("shows the latest durable classification as the failure reason", () => {
  const withReason: Dashboard = {
    ...dashboard,
    findings: dashboard.findings?.map((finding) => ({ ...finding, kind: "failed-run" })),
    classification_history: [
      {
        id: "classification-1",
        finding_id: "finding-1",
        repository: "snapcrafters/example",
        revision: 2,
        classifier_id: "unsupported-snapcraft-base",
        disposition: "blocked",
        confidence: 1,
        summary: "The build service's Snapcraft version does not support the snap's required base.",
        evidence: ["Base 'core20' is not supported by this version of Snapcraft."],
        authoritative: true,
        created_at: "2026-09-02T12:01:00Z",
      },
    ],
  };

  render(<DashboardPage dashboard={withReason} onChanged={() => {}} />);
  expect(screen.getByRole("columnheader", { name: "Why it failed" })).toBeInTheDocument();
  expect(
    screen.getByText("The build service's Snapcraft version does not support the snap's required base."),
  ).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Open failed workflow for example" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/actions/runs/42",
  );
  expect(screen.queryByText("Open failed run")).not.toBeInTheDocument();
});

test("shows running GitHub workflows separately from Snapforge runs", () => {
  const withRunningWorkflow: Dashboard = {
    ...dashboard,
    in_progress_runs: [
      {
        repo: "snapcrafters/example",
        id: 43,
        name: "Release",
        display_title: "Build candidate snap",
        role: "release-to-candidate",
        status: "in_progress",
        run_attempt: 2,
        updated_at: "2026-09-02T12:00:00Z",
        html_url: "https://github.com/snapcrafters/example/actions/runs/43",
      },
    ],
  };

  render(<DashboardPage dashboard={withRunningWorkflow} onChanged={() => {}} />);
  expect(screen.queryByText("Active Snapforge runs")).not.toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "GitHub workflows currently running" })).toBeInTheDocument();
  expect(screen.getByText("Build candidate snap")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Open running workflow for example" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/actions/runs/43",
  );
  expect(screen.queryByRole("link", { name: "View Snapforge runs" })).not.toBeInTheDocument();
});

test("presents testing issues and pull requests as GitHub work tables without workflow configuration", () => {
  const withGitHubWork: Dashboard = {
    ...dashboard,
    testing_issues: [
      {
        repo: "snapcrafters/example",
        number: 12,
        title: "Automated testing",
        url: "https://github.com/snapcrafters/example/issues/12",
        updatedAt: "2026-09-02T11:00:00Z",
      },
    ],
    pull_requests: [
      {
        repo: "snapcrafters/example",
        number: 34,
        title: "Update stable release",
        url: "https://github.com/snapcrafters/example/pull/34",
        baseRefName: "candidate",
        headRefName: "update-stable",
        updatedAt: "2026-09-02T11:30:00Z",
      },
    ],
    disabled_workflows: [
      {
        repo: "snapcrafters/example",
        name: "Disabled release",
        path: ".github/workflows/release.yml",
        role: "release-to-candidate",
        state: "disabled",
      },
    ],
  };

  render(<DashboardPage dashboard={withGitHubWork} onChanged={() => {}} />);
  expect(screen.getByRole("table", { name: "Open testing issues" })).toBeInTheDocument();
  expect(screen.getByRole("table", { name: "Open pull requests" })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Open testing issue 12 for example" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/issues/12",
  );
  expect(screen.getByRole("link", { name: "Open pull request 34 for example" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/pull/34",
  );
  expect(screen.getByText("update-stable → candidate")).toBeInTheDocument();
  expect(screen.queryByText(/GitHub workflow configuration/)).not.toBeInTheDocument();
  expect(screen.queryByText("Disabled release")).not.toBeInTheDocument();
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

  const actionToggle = screen.getByRole("button", { name: /Build failed/ });

  expect(actionToggle).toHaveAttribute("aria-expanded", "false");
  expect(screen.queryByLabelText(/Guidance for the remediation agent/)).not.toBeInTheDocument();
  fireEvent.click(actionToggle);
  expect(actionToggle).toHaveAttribute("aria-expanded", "true");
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

  const actionToggle = screen.getByRole("button", { name: /Build failed/ });

  expect(screen.queryByRole("button", { name: "Rerun failed jobs once" })).not.toBeInTheDocument();
  fireEvent.click(actionToggle);
  expect(screen.getByRole("button", { name: "Rerun failed jobs once" })).toBeInTheDocument();
  expect(screen.getByText(/Dismiss closes this review/)).toBeInTheDocument();
  fireEvent.click(actionToggle);
  expect(screen.queryByRole("button", { name: "Rerun failed jobs once" })).not.toBeInTheDocument();
});

test("offers acknowledgement without remediation for an externally blocked failure", async () => {
  const withAction: Dashboard = {
    ...dashboard,
    csrf_token: "csrf-token",
    action_items: [
      {
        id: "blocked:one",
        kind: "blocked-failure",
        repository: "snapcrafters/sublime-text",
        finding_id: "finding-1",
        title: "Build blocked by unsupported Snapcraft base",
        summary: "The build service's Snapcraft version does not support core20.",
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
  expect(screen.getByText("Blocked")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Start remediation" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Rerun failed jobs once" })).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: /Build blocked by unsupported Snapcraft base/ }));
  fireEvent.click(screen.getByRole("button", { name: "Acknowledge" }));
  await waitFor(() => expect(changed).toHaveBeenCalledOnce());
  expect(fetchMock).toHaveBeenCalledWith(
    "/api/v1/actions/blocked%3Aone/decision",
    expect.objectContaining({
      body: JSON.stringify({ nonce: "nonce", binding_hash: "binding", state: "acknowledged" }),
    }),
  );
});
