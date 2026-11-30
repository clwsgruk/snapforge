import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import { deferred } from "@monitor/test-deferred";
import { ActionQueue } from "@monitor/views/dashboard/components/action-queue";

const base = "a".repeat(40);
const head = "b".repeat(40);

const fixture: Dashboard = {
  schema_version: 3,
  application_version: "test",
  collected_at: "2026-09-05T12:00:00Z",
  repository_source: "test",
  repositories: [],
  failed_runs: [],
  in_progress_runs: [],
  disabled_workflows: [],
  workflow_filename_drift: [],
  pull_requests: [],
  testing_issues: [],
  config_errors: [],
  audit_log: [],
  configuration: { "write-actions": true },
  csrf_token: "csrf",
  monitor: { running: true },
  summary: { repository_count: 1, failed_count: 1, in_progress_count: 0, needs_review_count: 1, health: "attention" },
  action_items: [
    {
      id: "approve:one",
      kind: "remediation-approval",
      repository: "snapcrafters/example",
      finding_id: "finding",
      execution_id: "remediate:one",
      proposal_id: "proposal",
      title: "Approve timeout fix",
      summary: `Fix the timeout. Validation passed; staged commit ${head}. Agent log: artifact://sha256/${"c".repeat(64)}`,
      state: "pending",
      binding_hash: "bound-hash",
      nonce: "bound-nonce",
      created_at: "2026-09-05T12:00:00Z",
    },
  ],
  approval_reviews: {
    "approve:one": {
      summary: "Fix the timeout.",
      failure_url: "https://github.com/snapcrafters/example/actions/runs/42/attempts/2",
      compare_url: `https://github.com/snapcrafters/example/compare/${base}...${head}`,
      branch_url: "https://github.com/operator/example/tree/maintenance%2Ffix",
      base_commit_url: `https://github.com/snapcrafters/example/commit/${base}`,
      staged_commit_url: `https://github.com/operator/example/commit/${head}`,
      base_sha: base,
      staging_commit_sha: head,
      staging_repository: "operator/example",
      staging_branch: "maintenance/fix",
    },
  },
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test("keeps each action pending independently and prevents duplicate decisions", async () => {
  const first = deferred<Response>();
  const second = deferred<Response>();

  const fetchMock = vi
    .spyOn(globalThis, "fetch")
    .mockReturnValueOnce(first.promise)
    .mockReturnValueOnce(second.promise);

  const actions = fixture.action_items ?? [];

  render(
    <ActionQueue
      dashboard={{
        ...fixture,
        action_items: [
          ...actions,
          ...actions.map((item) => ({ ...item, id: "approve:two", title: "Second proposal" })),
        ],
      }}
      onChanged={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: /Approve timeout fix/ }));
  fireEvent.click(screen.getByRole("button", { name: "Decline proposal" }));
  fireEvent.click(screen.getByRole("button", { name: /Second proposal/ }));
  fireEvent.click(screen.getByRole("button", { name: "Decline proposal" }));
  fireEvent.click(screen.getByRole("button", { name: /Approve timeout fix/ }));
  expect(screen.getByRole("button", { name: "Decline proposal" })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "Decline proposal" }));
  expect(fetchMock).toHaveBeenCalledTimes(2);
  await act(async () => second.resolve(new Response("{}")));
  expect(screen.getByRole("button", { name: "Decline proposal" })).toBeDisabled();
  await act(async () => first.resolve(new Response("{}")));
  await waitFor(() => expect(screen.getByRole("button", { name: "Decline proposal" })).toBeEnabled());
});

test("shows exact review links without opaque artifact URLs, even outside the finding list", async () => {
  const onChanged = vi.fn<() => void>();
  const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("{}", { status: 202 }));

  render(<ActionQueue dashboard={fixture} onChanged={onChanged} />);
  fireEvent.click(screen.getByRole("button", { name: /Approve timeout fix/ }));
  expect(screen.getByText("Fix the timeout.")).toBeInTheDocument();
  expect(screen.queryByText(/artifact:\/\//)).not.toBeInTheDocument();
  expect(screen.getByRole("link", { name: "View failed GitHub run" })).toHaveAttribute(
    "href",
    fixture.approval_reviews?.["approve:one"].failure_url,
  );
  expect(screen.getByRole("link", { name: "Compare changes with upstream" })).toHaveAttribute(
    "href",
    `https://github.com/snapcrafters/example/compare/${base}...${head}`,
  );
  expect(screen.getByRole("link", { name: "Review patch and logs" })).toHaveAttribute(
    "href",
    "/workflows/operations/remediate%3Aone",
  );
  expect(screen.getByRole("link", { name: "operator/example:maintenance/fix" })).toHaveAttribute(
    "href",
    "https://github.com/operator/example/tree/maintenance%2Ffix",
  );
  expect(screen.getByText(/It does not merge it/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Approve and open PR" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(fetchMock).toHaveBeenCalledWith(
    "/api/v1/actions/approve%3Aone/decision",
    expect.objectContaining({
      body: JSON.stringify({ nonce: "bound-nonce", binding_hash: "bound-hash", state: "approved" }),
    }),
  );
});

test("formats a legacy approval prompt into a title, linked summary, and commit fields", () => {
  const summary =
    'PR title: `fix(snap): remove manual review` Remove the plug. See the [failed run](https://github.com/snapcrafters/example/actions/runs/42). Use `snap pack`. Commits: 1. `{"subject":"fix(snap): remove plug","body":"Remove the custom plug.","paths":["snap/snapcraft.yaml"]}` 2. `{"subject":"fix(desktop): use icon name","body":"Use the installed icon.","paths":["snap/gui/example.desktop"]}`';

  const approvalReviews = {
    ...fixture.approval_reviews,
    "approve:one": { ...fixture.approval_reviews!["approve:one"], summary },
  };

  render(<ActionQueue dashboard={{ ...fixture, approval_reviews: approvalReviews }} onChanged={() => {}} />);
  fireEvent.click(screen.getByRole("button", { name: /Approve timeout fix/ }));

  expect(screen.getByText("fix(snap): remove manual review")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "failed run" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/actions/runs/42",
  );
  expect(screen.getByText("snap pack").tagName).toBe("CODE");
  expect(screen.getByText("Commits · 2")).toBeInTheDocument();
  expect(screen.getByText("fix(snap): remove plug")).toBeInTheDocument();
  expect(screen.getByText("snap/snapcraft.yaml")).toBeInTheDocument();
  expect(screen.queryByText(/\{"subject"/)).not.toBeInTheDocument();
});

test("formats the live numbered JSON prompt without backticks", () => {
  const summary = String.raw`PR title: fix(ci): tolerate failures in delegated screenshot collection

The release failed because the screenshot action exited. See the [failed run](https://github.com/snapcrafters/android-studio-canary/actions/runs/38753342405/attempts/3).

Commits:
1. {"subject":"fix(ci): tolerate screenshot collection failures","body":"Allow releases to continue when the delegated screenshot action fails.\nThe current action aborts while removing a nonexistent autostart file.","paths":[".github/workflows/release-to-candidate.yml"]}
2. {"subject":"fix(desktop): use validator-compliant metadata","body":"Replace the unexpanded icon path with an icon name.","paths":["snap/gui/android-studio-canary.desktop"]}`;

  const approvalReviews = {
    ...fixture.approval_reviews,
    "approve:one": { ...fixture.approval_reviews!["approve:one"], summary },
  };

  render(<ActionQueue dashboard={{ ...fixture, approval_reviews: approvalReviews }} onChanged={() => {}} />);
  fireEvent.click(screen.getByRole("button", { name: /Approve timeout fix/ }));

  expect(screen.getByText("fix(ci): tolerate failures in delegated screenshot collection")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "failed run" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/android-studio-canary/actions/runs/38753342405/attempts/3",
  );
  expect(screen.getByText("Commits · 2")).toBeInTheDocument();
  expect(screen.getByText("fix(ci): tolerate screenshot collection failures")).toBeInTheDocument();
  expect(screen.getByText(/The current action aborts while removing/)).toBeInTheDocument();
  expect(screen.getByText(".github/workflows/release-to-candidate.yml")).toBeInTheDocument();
  expect(screen.getByText("snap/gui/android-studio-canary.desktop")).toBeInTheDocument();
  expect(screen.queryByText(/Commits:\s*1\./)).not.toBeInTheDocument();
  expect(screen.queryByText(/\{"subject"/)).not.toBeInTheDocument();
});

test("missing review details disable approval without hiding the execution or leaking references", () => {
  render(<ActionQueue dashboard={{ ...fixture, approval_reviews: {} }} onChanged={() => {}} />);
  fireEvent.click(screen.getByRole("button", { name: /Approve timeout fix/ }));
  expect(screen.getByRole("button", { name: "Approve and open PR" })).toBeDisabled();
  expect(screen.getByText(/Proposal review details are unavailable/)).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Review patch and logs" })).toBeInTheDocument();
  expect(screen.queryByText(/artifact:\/\//)).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Decline proposal" })).toBeEnabled();
});

test("review links do not bypass disabled write actions", () => {
  render(<ActionQueue dashboard={{ ...fixture, configuration: { "write-actions": false } }} onChanged={() => {}} />);
  fireEvent.click(screen.getByRole("button", { name: /Approve timeout fix/ }));
  expect(screen.getByRole("button", { name: "Approve and open PR" })).toBeDisabled();
  expect(screen.getByRole("link", { name: "Compare changes with upstream" })).toBeInTheDocument();
});

const laterFinding = {
  id: "finding",
  repository: "snapcrafters/example",
  kind: "failed-run",
  status: "open" as const,
  summary: "Later failure",
  source_url: "https://github.com/snapcrafters/example/actions/runs/42/attempts/3",
  first_seen_at: "2026-09-05T12:00:00Z",
  last_seen_at: "2026-09-05T13:00:00Z",
};

test("triage links use the original action attempt, not a newer finding", () => {
  render(
    <ActionQueue
      dashboard={{
        ...fixture,
        findings: [laterFinding],
        action_items: fixture.action_items?.map((item) => ({ ...item, kind: "classification-review" })),
        action_source_urls: { "approve:one": "https://github.com/snapcrafters/example/actions/runs/42/attempts/2" },
      }}
      onChanged={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: /Approve timeout fix/ }));
  expect(screen.getByRole("link", { name: "Inspect the failed run" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/actions/runs/42/attempts/2",
  );
});

test("unavailable original evidence does not silently link to the latest finding", () => {
  render(
    <ActionQueue
      dashboard={{
        ...fixture,
        findings: [laterFinding],
        approval_reviews: {},
        action_source_urls: {},
      }}
      onChanged={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: /Approve timeout fix/ }));
  expect(screen.queryByRole("link", { name: "View failed GitHub run" })).not.toBeInTheDocument();
  expect(screen.getByText("Failed attempt unavailable")).toBeInTheDocument();
});
