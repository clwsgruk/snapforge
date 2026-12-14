import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import { isJsonObject, isString, type JsonValue } from "@monitor/lib/json";
import { emptyDashboard } from "@monitor/test-dashboard";
import DashboardPage from "@monitor/views/dashboard/dashboard-page";

const snapshotDashboard: Dashboard = {
  ...emptyDashboard,
  summary: { repository_count: 1, failed_count: 1, in_progress_count: 0, needs_review_count: 1, health: "attention" },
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

  expect(screen.queryByRole("heading", { name: "Data-branch growth" })).not.toBeInTheDocument();
  expect(screen.getByText("Validation failed · 3 of 3 attempts")).toBeInTheDocument();
  expect(screen.getAllByText("Failed validator: snapcraft-native-lxd")).toHaveLength(3);
  expect(screen.getByText("No logs or patch were published for this repair.")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: /Open repair workflow run/ })).toHaveAttribute(
    "href",
    "https://github.com/clwsgruk/snapforge/actions/runs/17004/attempts/1",
  );
});

test("a dismissal hides only its repair and keeps its evidence accessible", () => {
  const original = snapshotDashboard.operations[0];
  const next = { ...original, id: "op-repair-next", lineage: { retry_of: original.id } };

  const dashboard: Dashboard = {
    ...snapshotDashboard,
    operations: [
      next,
      {
        id: "op-dismiss",
        kind: "decision",
        status: "succeeded",
        outcome: "dismissed",
        label: "Dismissed",
        intent: { action: "dismiss", subject_id: original.id },
        created_at: original.updated_at,
        updated_at: original.updated_at,
        phases: [],
        operator_retry_allowed: false,
      },
      original,
    ],
  };

  window.history.replaceState(null, "", `/?operation=${original.id}`);
  render(<DashboardPage dashboard={dashboard} onChanged={() => {}} />);

  const status = within(screen.getByRole("region", { name: "Repair status" }));

  expect(status.getAllByRole("article")).toHaveLength(1);
  expect(status.getByRole("link", { name: "View repair details" })).toHaveAttribute("href", `/?operation=${next.id}`);
  expect(screen.getByRole("dialog")).toHaveTextContent(original.id);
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

test("the approval card and its operation open the same recorded staged diff", () => {
  const proposal = freshApproval.pending_actions[0];
  const parent = snapshotDashboard.operations[0];
  const fork = "clwsgruk/obs-studio";
  const url = `https://github.com/${fork}/compare/${"a".repeat(40)}...${"b".repeat(40)}`;

  const dashboard = {
    ...freshApproval,
    pending_actions: [{ ...proposal, operation_id: parent.id }],
    operations: [
      {
        ...parent,
        subject: { repository: proposal.repository },
        receipts: [{ effect: "staging", repository: fork, url, recorded_at: parent.updated_at }],
      },
    ],
  };

  render(<DashboardPage dashboard={dashboard} onChanged={() => {}} />);
  fireEvent.click(screen.getByRole("button", { name: /Approve the desktop entry fix/ }));

  const card = within(screen.getByRole("region", { name: "Pending decisions" }));

  expect(card.getByRole("button", { name: "Approve and open PR" })).toBeEnabled();
  expect(card.getByRole("link", { name: /View staged diff/ })).toHaveAttribute("href", url);
  fireEvent.click(card.getByRole("link", { name: "Review repair proposal" }));
  expect(within(screen.getByRole("dialog")).getByRole("link", { name: /View staged diff/ })).toHaveAttribute(
    "href",
    url,
  );
});

test("blocks duplicate and conflicting decisions while awaiting the next snapshot", async () => {
  const fetchMock = vi.spyOn(globalThis, "fetch").mockImplementation(async (_input, init) => {
    const body: JsonValue = await new Response(init?.body).json();

    if (!isJsonObject(body)) throw new Error("Missing decision request");

    return Response.json(
      {
        request_id: body.request_id,
        action: "approve",
        subject_id: action.id,
        state: "submitted",
        submitted_at: "2026-11-30T12:06:00Z",
      },
      { status: 202 },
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

test.each(["pending", "submitted", "invalidated"] as const)(
  "a %s automatic FYI without an operator control stays out of Pending decisions",
  (state) => {
    const notice = {
      ...action,
      kind: "notify",
      title: "Notify the operator",
      state,
      request_id: state === "pending" ? undefined : "req-auto-previous",
    };

    const dashboard: Dashboard = {
      ...emptyDashboard,
      pending_actions: [notice],
      operations:
        state === "pending"
          ? []
          : [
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
    expect(screen.queryByRole("region", { name: "Pending decisions" })).not.toBeInTheDocument();
    expect(screen.getByText("All dashboard sections are empty.")).toBeVisible();
  },
);

test("one decision tracks the revision until the replacement repair starts", async () => {
  const proposal = freshApproval.pending_actions[0];
  const parent = { ...freshApproval.operations[0], subject: { repository: proposal.repository } };

  const initial: Dashboard = {
    ...freshApproval,
    pending_actions: [{ ...proposal, operation_id: parent.id }],
    operations: [parent],
    allowed_controls: [
      { action: "revise", subject_id: proposal.id, binding_hash: proposal.binding_hash, enabled: true },
    ],
  };

  let requestID = "";

  vi.spyOn(globalThis, "fetch").mockImplementation(async (_input, init) => {
    const body: JsonValue = await new Response(init?.body).json();

    if (!isJsonObject(body) || !isString(body.request_id)) throw new Error("Missing revision request");

    requestID = body.request_id;

    return Response.json({ ...body, state: "submitted", submitted_at: parent.updated_at }, { status: 202 });
  });

  const { rerender } = render(<DashboardPage dashboard={initial} onChanged={() => {}} />);

  fireEvent.click(screen.getByRole("button", { name: /Approve the desktop entry fix/ }));
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "Keep the icon." } });
  fireEvent.click(screen.getByRole("button", { name: "Request agent revision" }));
  await screen.findByText(/Submitted · revise/);

  const child = {
    ...parent,
    id: "revision",
    request_id: requestID,
    lineage: { parent_operation_id: parent.id },
    status: "pending",
    label: "Pending",
    outcome: undefined,
    phases: [],
    attempts: [],
  };

  const pending: Dashboard = {
    ...initial,
    allowed_controls: [],
    pending_actions: [{ ...initial.pending_actions[0], request_id: requestID, state: "revision-requested" }],
    operations: [child, parent],
  };

  rerender(<DashboardPage dashboard={pending} onChanged={() => {}} />);
  expect(screen.getAllByRole("article")).toHaveLength(1);
  expect(screen.getByRole("link", { name: "View pending repair" })).toHaveAttribute(
    "href",
    `/?action=${proposal.id}&operation=revision`,
  );
  expect(screen.getByRole("button", { name: "Resume repair dispatch" })).toBeEnabled();
  expect(screen.queryByRole("button", { name: "Approve and open PR" })).toBeNull();

  const running = { ...child, status: "running", label: "Revision running" };
  const separate = { ...parent, id: "another", label: "Independent repair" };

  rerender(<DashboardPage dashboard={{ ...pending, operations: [running, parent, separate] }} onChanged={() => {}} />);
  expect(screen.queryByRole("region", { name: "Pending decisions" })).toBeNull();
  expect(screen.getAllByRole("article")).toHaveLength(2);
  expect(screen.getByText("Revision running")).toBeVisible();
  expect(screen.getByText("Independent repair")).toBeVisible();
});

test("a resumable retry appears once and gives way to the running repair", () => {
  const original = snapshotDashboard.operations[0];
  const requestID = "req-retry";

  const retry = {
    ...original,
    id: "retry",
    request_id: requestID,
    status: "pending",
    outcome: undefined,
    label: "Pending",
    lineage: { retry_of: original.id },
    phases: [],
    attempts: [],
  };

  const pending: Dashboard = {
    ...emptyDashboard,
    operations: [
      original,
      retry,
      {
        id: "decision",
        kind: "decision",
        outcome: "retry-requested",
        label: "Retry requested",
        status: "succeeded",
        request_id: requestID,
        intent: { action: "retry", subject_id: original.id },
        created_at: "",
        updated_at: "",
        operator_retry_allowed: false,
        phases: [],
      },
    ],
  };

  window.history.replaceState(null, "", `/?action=${original.id}`);

  const { rerender } = render(<DashboardPage dashboard={pending} onChanged={() => {}} />);

  expect(screen.getAllByRole("article")).toHaveLength(1);
  expect(screen.getByRole("button", { name: "Resume repair dispatch" })).toBeVisible();
  expect(screen.getByRole("link", { name: "View pending repair" })).toHaveAttribute(
    "href",
    `/?action=${original.id}&operation=retry`,
  );
  rerender(
    <DashboardPage
      dashboard={{ ...pending, operations: [original, { ...retry, status: "running", label: "Running" }] }}
      onChanged={() => {}}
    />,
  );
  expect(screen.getAllByRole("article")).toHaveLength(1);
  expect(screen.getByRole("region", { name: "Repair status" })).toHaveTextContent("Running");
});
