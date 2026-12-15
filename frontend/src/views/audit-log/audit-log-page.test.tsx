import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ActionEventPage, Dashboard } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";
import AuditLogPage from "@monitor/views/audit-log/audit-log-page";

const candidate = "https://github.com/snapcrafters/example/commit/1234567890abcdef";

const actionPage: ActionEventPage = {
  events: [
    {
      id: "evt-staged",
      occurred_at: "2026-09-04T12:00:00Z",
      action: "pushed-branch",
      actor_type: "snapforge",
      actor_identity: "github-actions[bot]",
      execution_id: "op-repair",
      repository: "snapcrafters/example",
      external_url: candidate,
      external_label: "View staged candidate",
    },
  ],
  page: 1,
  page_size: 25,
  has_previous: false,
  has_next: false,
  facets: {
    repositories: ["snapcrafters/example"],
    actions: ["pushed-branch"],
    actors: ["github-actions[bot]"],
  },
};

const dashboard: Dashboard = {
  ...emptyDashboard,
  operations: [
    {
      id: "op-repair",
      kind: "repair",
      status: "succeeded",
      outcome: "staged",
      label: "Staged",
      subject: { repository: "snapcrafters/example" },
      created_at: "2026-09-04T11:00:00Z",
      updated_at: "2026-09-04T12:00:00Z",
      operator_retry_allowed: false,
      phases: [],
    },
  ],
};

const read = vi.fn<(url: string) => Promise<Response>>();
const lastQuery = (): URLSearchParams => new URL(read.mock.lastCall?.[0] ?? "", location.href).searchParams;

describe("AuditLogPage", () => {
  beforeEach(() => {
    window.history.replaceState(null, "", "/audit-log");
    vi.stubGlobal(
      "fetch",
      read.mockReset().mockImplementation(async () => Response.json(actionPage)),
    );
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it("shows the selected event even if the owning operation is unavailable", async () => {
    render(<AuditLogPage dashboard={null} />);
    fireEvent.click(await screen.findByRole("row", { name: "Open audit event for Pushed branch" }));

    const detail = within(await screen.findByRole("dialog", { name: "Pushed branch" }));

    expect(detail.getByRole("link", { name: /View staged candidate/ })).toHaveAttribute("href", candidate);
    expect(detail.getByRole("alert")).toHaveTextContent("Operation op-repair is not present in this snapshot.");
  });

  it.each([
    ["/audit-log?operation=op-repair&event=evt-staged", 503, "Action history snapshot is unavailable."],
    ["/audit-log/runs/op-repair?event=evt-staged", 400, "Action history needs a valid date range."],
  ] as const)("exposes a failed lookup and retry inside %s", async (path, status, error) => {
    window.history.replaceState(null, "", path);
    read.mockResolvedValueOnce(Response.json({ error }, { status }));
    render(<AuditLogPage dashboard={dashboard} />);

    const detail = within(screen.getByRole(path.includes("/runs/") ? "region" : "dialog", { name: "Audit event" }));

    expect(await detail.findByRole("alert")).toHaveTextContent(error);
    expect(detail.queryByText("Loading audit event…")).toBeNull();
    fireEvent.click(detail.getByRole("button", { name: "Retry" }));
    expect(await detail.findByText("evt-staged")).toBeVisible();
    expect(detail.queryByRole("alert")).toBeNull();
  });

  it("distinguishes a successful lookup without the requested event", async () => {
    window.history.replaceState(null, "", "/audit-log?operation=op-repair&event=missing");
    render(<AuditLogPage dashboard={dashboard} />);
    expect(await screen.findByText("This audit event is unavailable in this snapshot.")).toBeVisible();
  });

  it("reads each immutable checkpoint once, including a fixed revision without dashboard data", async () => {
    vi.useFakeTimers();

    const revision = "b".repeat(40);

    window.history.replaceState(null, "", `/audit-log?revision=${revision}`);
    await act(async () => {
      render(<AuditLogPage dashboard={null} />);
    });
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(read).toHaveBeenCalledTimes(1);
    expect(lastQuery().get("revision")).toBe(revision);
  });

  it("updates the live index with the displayed dashboard checkpoint", async () => {
    const { rerender } = render(<AuditLogPage dashboard={dashboard} />);

    await screen.findByRole("row", { name: "Open audit event for Pushed branch" });
    expect(lastQuery().get("revision")).toBe(dashboard.data_sha);

    const next = "b".repeat(40);

    rerender(<AuditLogPage dashboard={{ ...dashboard, data_sha: next }} />);
    await screen.findByRole("row", { name: "Open audit event for Pushed branch" });
    expect(lastQuery().get("revision")).toBe(next);
  });

  it.each(["Repository", "Service"])("resets page two on a %s filter change", async (filter) => {
    window.history.replaceState(null, "", "/audit-log?page=2");
    read.mockResolvedValueOnce(Response.json({ ...actionPage, page: 2, has_previous: true }));
    render(<AuditLogPage dashboard={dashboard} />);
    await screen.findByText("Page 2");

    const byRepository = filter === "Repository";
    const key = byRepository ? "repository" : "actor_type";
    const value = byRepository ? "snapcrafters/example" : "snapforge";

    if (byRepository) {
      fireEvent.click(screen.getByRole("button", { name: "Filters" }));
      fireEvent.change(screen.getByLabelText("Repository"), { target: { value } });
    } else fireEvent.click(screen.getByRole("link", { name: "Service" }));

    await screen.findByText("Page 1");
    expect(Object.fromEntries(new URLSearchParams(location.search))).toEqual({ [key]: value });
    expect(lastQuery().get(key)).toBe(value);
    expect(lastQuery().get("page")).toBe("1");
    expect(screen.getByRole("link", { name: byRepository ? "All" : "Service" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  const failRefresh = async (page: ActionEventPage): Promise<void> => {
    vi.useFakeTimers();
    read.mockResolvedValueOnce(Response.json(page)).mockRejectedValue(new Error("Refresh unavailable"));
    await act(async () => {
      render(<AuditLogPage dashboard={null} />);
    });
  };

  it("replaces stale empty results with the refresh error", async () => {
    await failRefresh({ ...actionPage, events: [] });
    expect(screen.getByText("No actions found.")).toBeVisible();
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(screen.getByRole("alert")).toHaveTextContent("Refresh unavailable");
    expect(screen.queryByText("No actions found.")).toBeNull();
  });

  it("keeps the selected event and reports a refresh error in the dialog", async () => {
    await failRefresh(actionPage);
    fireEvent.click(screen.getByRole("row", { name: "Open audit event for Pushed branch" }));
    await act(() => vi.advanceTimersByTimeAsync(60_000));

    const detail = within(screen.getByRole("dialog"));

    expect(detail.getByText("Refresh unavailable")).toBeVisible();
    expect(detail.getByText("evt-staged")).toBeVisible();
  });
});
