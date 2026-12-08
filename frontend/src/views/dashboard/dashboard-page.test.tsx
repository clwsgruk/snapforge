import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";
import DashboardPage from "@monitor/views/dashboard/dashboard-page";

const dashboard: Dashboard = {
  ...emptyDashboard,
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
  findings: [
    {
      id: "finding-1",
      repository: "snapcrafters/example",
      kind: "failed-run",
      status: "open",
      summary: "The build step could not install libportaudio2.",
      source_url: "https://github.com/snapcrafters/example/actions/runs/42",
      first_seen_at: "2026-09-02T12:00:00Z",
      last_seen_at: "2026-09-02T12:00:00Z",
    },
  ],
  summary: { repository_count: 1, failed_count: 1, in_progress_count: 0, needs_review_count: 0, health: "attention" },
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test("groups all seven empty sections and keeps the GitHub Actions link available", () => {
  render(<DashboardPage dashboard={emptyDashboard} onChanged={() => {}} />);

  expect(screen.getByText("All dashboard sections are empty.")).toBeVisible();

  const summary = screen.getByText("Empty sections").closest("summary");

  if (!summary) throw new Error("Missing empty sections disclosure");

  expect(summary).toHaveTextContent("7");
  fireEvent.click(summary);
  expect(screen.getAllByRole("listitem")).toHaveLength(7);
  expect(screen.getByRole("link", { name: "View GitHub Actions (opens in a new tab)" })).toHaveAttribute(
    "href",
    "https://github.com/orgs/snapcrafters/actions",
  );
  expect(screen.queryByRole("table")).not.toBeInTheDocument();
});

test("makes repository identity and the original failure prominent", () => {
  render(<DashboardPage dashboard={dashboard} onChanged={() => {}} />);
  expect(screen.queryByText("snapcrafters/example")).not.toBeInTheDocument();
  expect(
    screen.getByRole("link", { name: "Build stable snap, Open failed workflow for example (opens in a new tab)" }),
  ).toHaveAttribute("href", "https://github.com/snapcrafters/example/actions/runs/42");
  expect(screen.getByText("Build stable snap")).toBeInTheDocument();
  expect(screen.getByText("The build step could not install libportaudio2.")).toBeInTheDocument();
});

test("shows the latest durable classification as the failure reason", () => {
  const withReason: Dashboard = {
    ...dashboard,
    failed_runs: dashboard.failed_runs.map((run) => ({ ...run, run_attempt: 37 })),
    findings: dashboard.findings.map((finding) => ({ ...finding, source_url: `${finding.source_url}/attempts/37` })),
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
  expect(
    screen.getByRole("link", { name: "Build stable snap, Open failed workflow for example (opens in a new tab)" }),
  ).toHaveAttribute("href", "https://github.com/snapcrafters/example/actions/runs/42/attempts/37");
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
  expect(screen.getByRole("heading", { name: "GitHub workflow activity" })).toBeInTheDocument();
  expect(screen.getByText("Build candidate snap")).toBeInTheDocument();
  expect(
    screen.getByRole("link", { name: "Build candidate snap, Open workflow run for example (opens in a new tab)" }),
  ).toHaveAttribute("href", "https://github.com/snapcrafters/example/actions/runs/43");
  expect(screen.queryByRole("link", { name: "View Snapforge runs" })).not.toBeInTheDocument();
});

test("links a requested rerun to the current run while identifying the failed attempt", () => {
  const run = dashboard.failed_runs[0];

  render(
    <DashboardPage
      dashboard={{
        ...emptyDashboard,
        requested_reruns: [
          {
            ...run,
            run_attempt: 1,
            html_url: run.html_url + "/attempts/1",
            rerun_requested_at: dashboard.collected_at,
          },
        ],
      }}
      onChanged={() => {}}
    />,
  );

  expect(screen.getByText("Rerun requested")).toBeVisible();
  expect(screen.getByText(/after attempt 1/)).toBeVisible();
  expect(screen.queryByText("Executing on GitHub Actions.")).not.toBeInTheDocument();
  expect(
    screen.getByRole("link", { name: "Build stable snap, Open workflow run for example (opens in a new tab)" }),
  ).toHaveAttribute("href", run.html_url);
});

test("shows testing issues, pull requests and disabled workflows in dedicated tables", () => {
  const withGitHubWork: Dashboard = {
    ...dashboard,
    comment_recorded_at: { "https://github.com/snapcrafters/example/issues/12": dashboard.collected_at },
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
        state: "disabled_inactivity",
        html_url: "https://github.com/snapcrafters/example/blob/main/.github/workflows/release.yml",
      },
    ],
  };

  render(<DashboardPage dashboard={withGitHubWork} onChanged={() => {}} />);
  expect(screen.getByRole("table", { name: "Open testing issues" })).toBeInTheDocument();
  expect(screen.getByRole("table", { name: "Open pull requests" })).toBeInTheDocument();
  expect(
    screen.getByRole("link", { name: "Automated testing, Open testing issue 12 for example (opens in a new tab)" }),
  ).toHaveAttribute("href", "https://github.com/snapcrafters/example/issues/12");
  expect(
    screen.getByRole("link", { name: "Update stable release, Open pull request 34 for example (opens in a new tab)" }),
  ).toHaveAttribute("href", "https://github.com/snapcrafters/example/pull/34");
  expect(screen.getByText("update-stable → candidate")).toBeInTheDocument();
  expect(
    within(screen.getByRole("table", { name: "Open testing issues" })).getByText(/Comment recorded/),
  ).toBeVisible();
  expect(within(screen.getByRole("table", { name: "Open pull requests" })).queryByText(/Comment recorded/)).toBeNull();
  expect(screen.queryByText(/GitHub workflow configuration/)).not.toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Disabled release (opens in a new tab)" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/blob/main/.github/workflows/release.yml",
  );
  expect(screen.getByText("Disabled due to inactivity")).toBeInTheDocument();
  expect(screen.queryByRole("heading", { name: "Open findings" })).not.toBeInTheDocument();
});

test("shows a recorded comment on a draft PR while retaining its GitHub status", () => {
  const url = "https://github.com/snapcrafters/example/pull/12";
  const pull = { repo: "snapcrafters/example", number: 12, title: "Update build", url, isDraft: true };

  render(
    <DashboardPage
      dashboard={{
        ...emptyDashboard,
        pull_requests: [pull],
        comment_recorded_at: { [url]: dashboard.collected_at },
      }}
      onChanged={() => {}}
    />,
  );

  const table = within(screen.getByRole("table", { name: "Open pull requests" }));

  expect(table.getByText(/Comment recorded/)).toBeVisible();
  expect(table.getByText("Draft")).toBeVisible();
});
