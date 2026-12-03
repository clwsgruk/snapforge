import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { ClassificationRevision, Dashboard } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";
import { SnapshotAnalytics } from "@monitor/views/analytics/snapshot-analytics";
import DashboardPage from "@monitor/views/dashboard/dashboard-page";
import WorkflowsPage from "@monitor/views/workflows/workflows-page";

const snapshotDashboard: Dashboard = {
  ...emptyDashboard,
  summary: { repository_count: 1, failed_count: 1, in_progress_count: 0, needs_review_count: 1, health: "attention" },
  schedule: { cron: "17 * * * *", label: "hourly at :17 UTC, best effort", overdue_after_seconds: 7200 },
  scan_overdue: true,
  coverage: [{ repository: "snapcrafters/obs-studio", collected_at: "2026-11-30T10:21:58Z", stale: true }],
  pending_actions: [
    {
      id: "action-approve-obs",
      kind: "proposal-approval",
      repository: "snapcrafters/obs-studio",
      title: "Approve the desktop entry fix",
      summary: "fix(desktop): point the Icon key at the packaged icon",
      state: "pending",
      binding_hash: `sha256:${"a".repeat(64)}`,
      created_at: "2026-11-30T09:41:20Z",
    },
  ],
  operations: [
    {
      id: "op-repair-audacity-2",
      kind: "repair",
      status: "failed",
      outcome: "validation-exhausted",
      label: "Validation failed · 3 of 3 attempts",
      reason: "snapcraft-native-lxd rejected all 3 candidates",
      subject: { repository: "snapcrafters/audacity", finding_id: "finding-audacity-build" },
      created_at: "2026-11-30T11:57:40Z",
      updated_at: "2026-11-30T12:03:30Z",
      operator_retry_allowed: true,
      budget: { max_iterations: 3, used_iterations: 3 },
      phases: [
        {
          name: "repair",
          job: "repair",
          status: "success",
          run: { repository: "clwsgruk/snapforge", workflow: "repair.yml", run_id: 17004, run_attempt: 1 },
        },
      ],
      attempts: [
        { iteration: 1, status: "rejected", failed_validator: "snapcraft-native-lxd" },
        { iteration: 2, status: "rejected", failed_validator: "snapcraft-native-lxd" },
        {
          iteration: 3,
          status: "rejected",
          failed_validator: "snapcraft-native-lxd",
          diagnostic: "snapcraft pack failed: base core24 is required",
        },
      ],
    },
  ],
  trusted: true,
  stale: false,
  mutations_enabled: false,
};

afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
  vi.restoreAllMocks();
});

test("renders the exhausted repair on the overview", () => {
  render(<DashboardPage dashboard={snapshotDashboard} onChanged={() => {}} />);

  expect(screen.queryByRole("heading", { name: "Collection status" })).not.toBeInTheDocument();
  expect(screen.queryByRole("heading", { name: "Data-branch growth" })).not.toBeInTheDocument();
  expect(screen.getByText("Validation failed · 3 of 3 attempts")).toBeInTheDocument();
  expect(screen.getAllByText("Failed validator: snapcraft-native-lxd")).toHaveLength(3);
  expect(screen.getByText("No logs or patch were published for this repair.")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: /Open repair workflow run/ })).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/17004/attempts/1",
  );
});

test("counts retained classifications per classifier", () => {
  const revision: ClassificationRevision = {
    id: "r1",
    finding_id: "finding",
    repository: "org/example",
    revision: 1,
    classifier_id: "deps",
    disposition: "unknown",
    confidence: 0,
    summary: "",
    evidence: [],
    authoritative: false,
    created_at: emptyDashboard.collected_at,
  };

  render(
    <SnapshotAnalytics
      dashboard={{
        ...emptyDashboard,
        classification_history: [
          revision,
          { ...revision, id: "r2", revision: 2 },
          { ...revision, id: "r3", classifier_id: "base" },
        ],
      }}
    />,
  );
  expect(screen.getByRole("row", { name: "deps 2" })).toBeInTheDocument();
  expect(screen.getByRole("row", { name: "base 1" })).toBeInTheDocument();
});

test("shows weekly branch measurements and non-mutating threshold flags", () => {
  const measured: Dashboard = {
    ...snapshotDashboard,
    latest_measurement: {
      measured_at: "2026-11-30T12:04:00Z",
      measure: {
        head_sha: "a".repeat(40),
        tree_bytes: 4 * 1024 * 1024,
        dashboard_bytes: 6 * 1024 * 1024,
        reachable_history_bytes: 260 * 1024 * 1024,
        weekly_growth_bytes: 2 * 1024 * 1024,
        file_count: 1234,
        commit_count: 5678,
        snapshot_fetch_ms: 187,
      },
      snapshot_over_limit: true,
      history_over_limit: true,
    },
  };

  render(<SnapshotAnalytics dashboard={measured} />);

  expect(screen.getByRole("heading", { name: "Data-branch growth" })).toBeInTheDocument();
  expect(screen.getByText("4.00 MiB")).toBeInTheDocument();
  expect(screen.getByText("6.00 MiB")).toBeInTheDocument();
  expect(screen.getByText("260 MiB")).toBeInTheDocument();
  expect(screen.getByText("+2.00 MiB")).toBeInTheDocument();
  expect(screen.getByText("1,234")).toBeInTheDocument();
  expect(screen.getByText("5,678")).toBeInTheDocument();
  expect(screen.getByText("187 ms")).toBeInTheDocument();
  expect(screen.getByText("Over 5 MiB · archive planning flagged")).toBeInTheDocument();
  expect(screen.getByText("Over 250 MiB · rotation review flagged")).toBeInTheDocument();
  expect(screen.getByText("Threshold review flagged")).toBeInTheDocument();
  expect(screen.getByText(/did not compact the snapshot or rotate history/)).toBeInTheDocument();
});

test("submits one stable scan request for duplicate clicks", async () => {
  let requestBody: unknown;
  let complete: ((response: Response) => void) | undefined;

  const fetchMock = vi.spyOn(globalThis, "fetch").mockImplementation((_input, init) => {
    if (typeof init?.body !== "string") throw new Error("missing JSON request body");

    requestBody = JSON.parse(init.body);

    return new Promise<Response>((resolve) => {
      complete = resolve;
    });
  });

  const { rerender } = render(
    <WorkflowsPage
      dashboard={{ ...snapshotDashboard, mutations_enabled: true, csrf_token: "csrf-token" }}
      onChanged={() => {}}
    />,
  );

  expect(screen.getByText("hourly at :17 UTC, best effort")).toBeInTheDocument();
  expect(screen.getByText("Scan overdue")).toBeInTheDocument();
  expect(screen.getByText("2026-11-30T11:22:31Z")).toBeInTheDocument();
  expect(screen.getByText("2026-11-30T12:05:00Z")).toBeInTheDocument();
  expect(screen.queryByText(/next collection|countdown/i)).not.toBeInTheDocument();

  fireEvent.click(screen.getByRole("button", { name: "Scan now" }));
  fireEvent.click(screen.getByRole("button", { name: "Submitting scan…" }));

  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(requestBody).toMatchObject({ action: "scan-now" });

  const requestID =
    typeof requestBody === "object" && requestBody !== null && "request_id" in requestBody
      ? requestBody.request_id
      : undefined;

  expect(requestID).toMatch(/^req-/);

  await act(async () => {
    complete?.(
      new Response(
        JSON.stringify({
          request_id: requestID,
          action: "scan-now",
          state: "submitted",
          submitted_at: "2026-11-30T12:06:00Z",
        }),
        { status: 202 },
      ),
    );
  });
  await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent(`Scan submitted · ${String(requestID)}`));

  rerender(
    <WorkflowsPage
      dashboard={{
        ...snapshotDashboard,
        mutations_enabled: true,
        csrf_token: "csrf-token",
        operations: [
          ...(snapshotDashboard.operations ?? []),
          {
            id: "op-scan-requested",
            kind: "scan",
            status: "succeeded",
            outcome: "completed",
            label: "completed",
            reason: "Requested scan completed",
            request_id: String(requestID),
            created_at: "2026-11-30T12:06:00Z",
            updated_at: "2026-11-30T12:07:00Z",
            operator_retry_allowed: false,
            phases: [],
          },
        ],
      }}
      onChanged={() => {}}
    />,
  );
  expect(screen.getByRole("status")).toHaveTextContent(`completed · Requested scan completed · ${String(requestID)}`);
});

const action = snapshotDashboard.pending_actions[0];

const freshApproval: Dashboard = {
  ...snapshotDashboard,
  mutations_enabled: true,
  csrf_token: "csrf-token",
  pending_actions: [
    {
      ...action,
      review: {
        base_sha: "a".repeat(40),
        staging_repository: "clwsgruk/obs-studio",
        staging_branch: "fix",
        staging_commit_sha: "b".repeat(40),
        patch_digest: `sha256:${"c".repeat(64)}`,
      },
    },
  ],
  allowed_controls: [
    { action: "approve", subject_id: action.id, binding_hash: action.binding_hash, enabled: true },
    { action: "reject", subject_id: action.id, binding_hash: action.binding_hash, enabled: true },
  ],
};

test("blocks duplicate and conflicting decisions while awaiting the next snapshot", async () => {
  let requestBody: unknown;

  const fetchMock = vi.spyOn(globalThis, "fetch").mockImplementation((_input, init) => {
    if (typeof init?.body !== "string") throw new Error("missing JSON request body");

    requestBody = JSON.parse(init.body);

    const requestID =
      typeof requestBody === "object" && requestBody !== null && "request_id" in requestBody
        ? requestBody.request_id
        : undefined;

    return Promise.resolve(
      new Response(
        JSON.stringify({
          request_id: requestID,
          action: "approve",
          subject_id: action.id,
          state: "submitted",
          submitted_at: "2026-11-30T12:06:00Z",
        }),
        { status: 202 },
      ),
    );
  });

  render(<DashboardPage dashboard={freshApproval} onChanged={() => {}} />);
  fireEvent.click(screen.getByRole("button", { name: /Approve the desktop entry fix/ }));
  fireEvent.click(screen.getByRole("button", { name: "Approve and open PR" }));

  const approve = screen.getByRole("button", { name: "Approve and open PR" });

  await waitFor(() => {
    expect(approve).toBeDisabled();
    expect(screen.getByText(/Awaiting the next snapshot/)).toBeInTheDocument();
  });
  fireEvent.click(approve);
  fireEvent.click(screen.getByRole("button", { name: "Decline proposal" }));
  expect(fetchMock).toHaveBeenCalledTimes(1);
});

test.each([
  { stale: true, trusted: true, warning: "Showing a stale cached snapshot" },
  { stale: false, trusted: false, warning: "Untrusted data-branch snapshot" },
])("disables approval without dispatch when the projection reports $warning", ({ stale, trusted, warning }) => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const { rerender } = render(<DashboardPage dashboard={freshApproval} onChanged={() => {}} />);

  fireEvent.click(screen.getByRole("button", { name: /Approve the desktop entry fix/ }));
  expect(screen.getByRole("button", { name: "Approve and open PR" })).toBeEnabled();
  rerender(
    <DashboardPage dashboard={{ ...freshApproval, stale, trusted, mutations_enabled: false }} onChanged={() => {}} />,
  );
  expect(screen.getByText(warning)).toBeInTheDocument();

  const approve = screen.getByRole("button", { name: "Approve and open PR" });

  expect(approve).toBeDisabled();
  fireEvent.click(approve);
  expect(fetch).not.toHaveBeenCalled();
});

test("checks GitHub for the same published effect request", async () => {
  const requestID = "req-reconcile";

  const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(
      JSON.stringify({
        request_id: requestID,
        action: "approve",
        subject_id: action.id,
        state: "submitted",
        submitted_at: "2026-11-30T12:06:00Z",
      }),
      { status: 202 },
    ),
  );

  render(
    <DashboardPage
      dashboard={{
        ...snapshotDashboard,
        csrf_token: "csrf-token",
        mutations_enabled: true,
        allowed_controls: [],
        pending_actions: [{ ...action, state: "approved", request_id: requestID }],
        operations: [
          {
            id: "op-apply-req-reconcile",
            request_id: requestID,
            kind: "apply",
            status: "unknown",
            outcome: "outcome-unknown",
            label: "Awaiting reconciliation",
            intent: { action: "approve", subject_id: action.id, expected_binding: action.binding_hash },
            created_at: "2026-11-30T12:00:00Z",
            updated_at: "2026-11-30T12:05:00Z",
            operator_retry_allowed: false,
            phases: [],
          },
        ],
      }}
      onChanged={() => {}}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: /Approve the desktop entry fix/ }));
  fireEvent.click(screen.getByRole("button", { name: "Check GitHub for the effect" }));
  expect(screen.getByRole("button", { name: "Approve and open PR" })).toBeDisabled();

  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
  expect(fetchMock).toHaveBeenCalledWith(
    "/api/v1/actions",
    expect.objectContaining({
      body: JSON.stringify({
        request_id: requestID,
        action: "approve",
        subject_id: action.id,
        expected_binding: action.binding_hash,
        reconcile: true,
      }),
    }),
  );
});

test("an invalidated FYI with an unfinished automatic operation stays out of Pending decisions", () => {
  const notice = {
    ...action,
    kind: "notify",
    title: "Notify the operator",
    state: "invalidated" as const,
    request_id: "req-auto-previous",
  };

  const dashboard: Dashboard = {
    ...emptyDashboard,
    pending_actions: [notice],
    operations: [
      {
        id: "op-auto-apply-previous",
        kind: "apply",
        status: "pending",
        label: "Pending",
        request_id: notice.request_id,
        intent: { action: "notify", subject_id: notice.id, expected_binding: notice.binding_hash },
        created_at: "",
        updated_at: "",
        phases: [],
        operator_retry_allowed: false,
      },
    ],
  };

  render(<DashboardPage dashboard={dashboard} onChanged={() => {}} />);
  expect(screen.getByText("No decisions pending.")).toBeVisible();
});
