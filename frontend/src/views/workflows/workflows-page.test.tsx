import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { Dashboard } from "@monitor/lib/dashboard-types";
import { deferred } from "@monitor/test-deferred";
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
  vi.useRealTimers();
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

test.each([
  { caseName: "validation rejection", status: "succeeded", outcome: "validation-failed" },
  {
    caseName: "runner failure",
    status: "failed",
    retryOf: "remediate-older",
    error: "maintenance runner request failed: 422 Unprocessable Entity",
  },
])("retries a remediation after $caseName and opens the new run", async ({ status, outcome, retryOf, error }) => {
  window.history.replaceState(null, "", "/workflows?view=all&execution=remediate-1");

  const failed = {
    id: "remediate-1",
    kind: "remediation",
    repository: "snapcrafters/example",
    finding_id: "finding-1",
    status,
    outcome,
    retry_of: retryOf,
    error,
    attempts: 1,
    created_at: "2026-09-05T09:00:00Z",
    updated_at: "2026-09-05T09:15:00Z",
    workflow_name: "maintenance.remediate",
    steps: [],
  };

  const fetchMock = vi.fn<typeof fetch>(async (input) => {
    let url: string;

    if (typeof input === "string") url = input;
    else if (input instanceof URL) url = input.toString();
    else url = input.url;

    if (url === "/api/v1/executions/remediate-1/retry-remediation")
      return new Response(JSON.stringify({ execution_id: "remediate-retry-1" }), { status: 202 });

    if (url === "/api/v1/executions/remediate-1") return new Response(JSON.stringify(failed));

    if (url === "/api/v1/executions/remediate-retry-1")
      return new Response(
        JSON.stringify({ ...failed, id: "remediate-retry-1", status: "queued", retry_of: failed.id }),
      );

    return new Response(JSON.stringify(emptyPage));
  });

  vi.stubGlobal("fetch", fetchMock);
  render(
    <WorkflowsPage
      dashboard={{
        ...dashboard,
        findings: [
          {
            id: "finding-1",
            repository: "snapcrafters/example",
            kind: "failed-run",
            status: "open",
            summary: "Build failed",
            first_seen_at: "2026-09-05T09:00:00Z",
            last_seen_at: "2026-09-05T09:00:00Z",
          },
        ],
      }}
      onChanged={() => {}}
    />,
  );
  fireEvent.change(await screen.findByLabelText("Guidance for the next repair attempt (optional)"), {
    target: { value: "Check part ordering" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Retry remediation" }));
  await waitFor(() =>
    expect(fetchMock).toHaveBeenCalledWith("/api/v1/executions/remediate-1/retry-remediation", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-CSRF-Token": "csrf-token" },
      body: JSON.stringify({ guidance: "Check part ordering" }),
    }),
  );
  await waitFor(() => expect(window.location.search).toBe("?view=all&execution=remediate-retry-1"));
  expect(await screen.findByRole("link", { name: "previous remediation" })).toHaveAttribute(
    "href",
    "/workflows?view=all&execution=remediate-1",
  );
});

test.each([
  ["all", "No runs yet."],
  ["in-flight", "No runs in progress."],
  ["failed", "No failed runs."],
  ["completed", "No completed runs yet."],
  ["cancelled", "No cancelled runs."],
])("shows a quiet table row for empty %s history", async (view, message) => {
  window.history.replaceState(null, "", `/workflows?view=${view}`);
  vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify(emptyPage))));
  render(<WorkflowsPage dashboard={dashboard} onChanged={() => {}} />);
  expect(await screen.findByRole("cell", { name: message })).toHaveAttribute("colspan", "4");
  expect(screen.getAllByRole("columnheader")).toHaveLength(4);
  expect(screen.queryByText("Page 1")).not.toBeInTheDocument();
  expect(screen.queryByRole("navigation", { name: "Run history pages" })).not.toBeInTheDocument();
});

test("does not describe loading or failed history as empty", async () => {
  const response = deferred<Response>();

  vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockReturnValue(response.promise));
  render(<WorkflowsPage dashboard={dashboard} onChanged={() => {}} />);
  expect(screen.getByRole("status")).toHaveTextContent("Loading durable parent runs");
  expect(screen.queryByText("No runs yet.")).not.toBeInTheDocument();
  response.reject(new Error("Connection unavailable"));
  expect(await screen.findByRole("alert")).toHaveTextContent("Connection unavailable");
  expect(screen.queryByText("No runs yet.")).not.toBeInTheDocument();
});

test("replaces a stale empty result with the refresh error", async () => {
  vi.useFakeTimers();
  vi.stubGlobal(
    "fetch",
    vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(new Response(JSON.stringify(emptyPage)))
      .mockRejectedValue(new Error("Refresh unavailable")),
  );
  await act(async () => {
    render(<WorkflowsPage dashboard={dashboard} onChanged={() => {}} />);
  });
  expect(screen.getByText("No runs yet.")).toBeInTheDocument();
  await act(() => vi.advanceTimersByTimeAsync(60_000));
  expect(screen.getByRole("alert")).toHaveTextContent("Refresh unavailable");
  expect(screen.queryByText("No runs yet.")).not.toBeInTheDocument();
});
