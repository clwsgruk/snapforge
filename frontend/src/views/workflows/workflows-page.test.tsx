import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import WorkflowsPage from "@monitor/views/workflows/workflows-page";

const emptyPage = {
  runs: [],
  page: 1,
  page_size: 10,
  has_previous: false,
  has_next: false,
};
const dashboard: Dashboard = {
  schema_version: 3,
  application_version: "1234567890abcdef",
  collected_at: "2026-09-05T09:00:00Z",
  repository_source: "snapcrafters/tokenator:tokenator.yaml",
  repositories: [],
  failed_runs: [],
  in_progress_runs: [],
  disabled_workflows: [],
  workflow_filename_drift: [],
  pull_requests: [],
  testing_issues: [],
  config_errors: [],
  audit_log: [],
  csrf_token: "csrf-token",
  configuration: {},
  monitor: { running: false },
  summary: {
    repository_count: 0,
    failed_count: 0,
    in_progress_count: 0,
    needs_review_count: 0,
    health: "healthy",
  },
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

test("defaults the run history to all statuses", async () => {
  window.history.replaceState(null, "", "/workflows");
  const fetchMock = vi
    .fn<typeof fetch>()
    .mockResolvedValue(
      new Response(JSON.stringify(emptyPage), { status: 200, headers: { "Content-Type": "application/json" } }),
    );
  vi.stubGlobal("fetch", fetchMock);

  render(<WorkflowsPage dashboard={null} onChanged={() => {}} />);

  await waitFor(() =>
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/executions?view=all&page=1&page_size=10",
      expect.objectContaining({ headers: { Accept: "application/json" } }),
    ),
  );
  expect(screen.getByRole("link", { name: "All" })).toHaveAttribute("aria-current", "page");
});

test("starts a discovery run and opens its details", async () => {
  window.history.replaceState(null, "", "/workflows");
  const fetchMock = vi.fn<typeof fetch>(async (input) => {
    let url: string;
    if (typeof input === "string") url = input;
    else if (input instanceof URL) url = input.toString();
    else url = input.url;
    if (url === "/api/v1/runs") {
      return new Response(JSON.stringify({ execution_id: "discovery:manual-1" }), { status: 202 });
    }
    if (url === "/api/v1/executions/discovery%3Amanual-1") {
      return new Response(
        JSON.stringify({
          id: "discovery:manual-1",
          kind: "maintenance.discovery",
          repository: "",
          status: "queued",
          attempts: 0,
          created_at: "2026-09-05T09:00:00Z",
          updated_at: "2026-09-05T09:00:00Z",
          workflow_name: "maintenance.discovery",
          steps: [],
        }),
        { status: 200 },
      );
    }
    return new Response(JSON.stringify(emptyPage), { status: 200 });
  });
  vi.stubGlobal("fetch", fetchMock);
  const onChanged = vi.fn<() => void>();

  render(<WorkflowsPage dashboard={dashboard} onChanged={onChanged} />);
  fireEvent.click(screen.getByRole("button", { name: "Run now" }));

  await waitFor(() =>
    expect(fetchMock).toHaveBeenCalledWith("/api/v1/runs", {
      method: "POST",
      credentials: "same-origin",
      headers: { "X-CSRF-Token": "csrf-token" },
    }),
  );
  await waitFor(() => expect(window.location.search).toBe("?view=all&execution=discovery%3Amanual-1"));
  expect(onChanged).toHaveBeenCalledOnce();
});
