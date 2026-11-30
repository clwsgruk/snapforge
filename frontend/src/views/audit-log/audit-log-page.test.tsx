import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import AuditLogPage from "@monitor/views/audit-log/audit-log-page";

const actionPage = {
  events: [
    {
      id: 1,
      occurred_at: "2026-09-04T12:00:00Z",
      action: "pushed-branch",
      actor_type: "snapforge",
      actor_identity: "Snapforge",
      execution_id: "remediate:finding-1",
      repository: "snapcrafters/example",
      branch: "maintenance/finding-1",
      commit_sha: "1234567890abcdef",
      external_url: "https://github.com/snapcrafters/example/commit/1234567890abcdef",
      external_label: "View commit",
    },
  ],
  page: 1,
  page_size: 25,
  has_previous: false,
  has_next: false,
  facets: {
    repositories: ["snapcrafters/example"],
    actions: ["pushed-branch"],
    actors: ["Snapforge"],
  },
};

const dashboard: Dashboard = {
  schema_version: 3,
  application_version: "test",
  collected_at: "2026-09-04T12:00:00Z",
  repository_source: "snapcrafters/tokenator:tokenator.yaml",
  repositories: ["snapcrafters/example"],
  failed_runs: [],
  in_progress_runs: [],
  disabled_workflows: [],
  workflow_filename_drift: [],
  pull_requests: [],
  testing_issues: [],
  config_errors: [],
  audit_log: [],
  configuration: {},
  monitor: { running: false },
  summary: { repository_count: 1, failed_count: 0, in_progress_count: 0, needs_review_count: 0, health: "healthy" },
  operations: [
    {
      id: "remediate:finding-1",
      kind: "repair",
      status: "succeeded",
      outcome: "validated",
      label: "Validated · 1 of 3 attempts",
      subject: { repository: "snapcrafters/example" },
      created_at: "2026-09-04T11:00:00Z",
      updated_at: "2026-09-04T12:00:00Z",
      operator_retry_allowed: false,
      phases: [],
    },
  ],
};

const requestURL = (input: RequestInfo | URL): string => {
  if (input instanceof Request) return input.url;

  if (input instanceof URL) return input.href;

  return input;
};

describe("AuditLogPage", () => {
  beforeEach(() => {
    window.history.replaceState(null, "", "/audit-log");
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = requestURL(input);

        if (url.startsWith("/api/v1/action-events")) return new Response(JSON.stringify(actionPage), { status: 200 });

        throw new Error(`Unexpected fetch: ${url}`);
      }),
    );
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it("shows completed action context and opens the associated operation", async () => {
    render(<AuditLogPage dashboard={dashboard} />);
    expect(await screen.findByRole("cell", { name: /Pushed branch/ })).toBeVisible();
    expect(screen.getByText("maintenance/finding-1 · 1234567890ab")).toBeVisible();
    expect(screen.getByRole("link", { name: /View commit/ })).toHaveAttribute("target", "_blank");
    expect(screen.getByRole("link", { name: /View commit/ })).toHaveAccessibleName("View commit (opens in a new tab)");

    fireEvent.click(screen.getByRole("row", { name: "Open run for Pushed branch" }));
    expect(await screen.findByRole("dialog", { name: "Repair operation" })).toBeVisible();
    expect(window.location.search).toContain("operation=remediate%3Afinding-1");
  });

  it("reports an audit operation absent from the snapshot", async () => {
    render(<AuditLogPage dashboard={null} />);
    fireEvent.click(await screen.findByRole("row", { name: "Open run for Pushed branch" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Operation remediate:finding-1 is not present in this snapshot.",
    );
  });

  it("stores filters in the URL and requests a filtered first page", async () => {
    render(<AuditLogPage dashboard={dashboard} />);

    const repository = await screen.findByLabelText("Repository");

    fireEvent.change(repository, { target: { value: "snapcrafters/example" } });
    await waitFor(() => expect(window.location.search).toContain("repository=snapcrafters%2Fexample"));
    await waitFor(() =>
      expect(fetch).toHaveBeenCalledWith(
        expect.stringContaining("repository=snapcrafters%2Fexample"),
        expect.objectContaining({ signal: expect.any(AbortSignal) }),
      ),
    );
  });

  it("replaces a stale empty table with a refresh error", async () => {
    vi.useFakeTimers();
    vi.stubGlobal(
      "fetch",
      vi
        .fn<typeof fetch>()
        .mockResolvedValueOnce(new Response(JSON.stringify({ ...actionPage, events: [] })))
        .mockRejectedValue(new Error("Refresh unavailable")),
    );
    await act(async () => {
      render(<AuditLogPage dashboard={dashboard} />);
    });
    expect(screen.getByRole("cell", { name: "No actions found." })).toHaveAttribute("colspan", "4");
    expect(screen.getAllByRole("columnheader")).toHaveLength(4);
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(screen.getByRole("alert")).toHaveTextContent("Refresh unavailable");
    expect(screen.queryByText("No actions found.")).not.toBeInTheDocument();
  });
});
