import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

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

        return new Response(
          JSON.stringify({
            id: "remediate:finding-1",
            kind: "remediation",
            repository: "snapcrafters/example",
            status: "succeeded",
            attempts: 1,
            created_at: "2026-09-04T11:00:00Z",
            updated_at: "2026-09-04T12:00:00Z",
            workflow_name: "maintenance.remediate",
            steps: [],
          }),
          { status: 200 },
        );
      }),
    );
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it("shows completed action context and opens the associated run", async () => {
    render(<AuditLogPage dashboard={null} onChanged={vi.fn<() => void>()} />);
    expect(await screen.findByRole("cell", { name: /Pushed branch/ })).toBeVisible();
    expect(screen.getByText("maintenance/finding-1 · 1234567890ab")).toBeVisible();
    expect(screen.getByRole("link", { name: /View commit/ })).toHaveAttribute("target", "_blank");
    expect(screen.getByRole("link", { name: /View commit/ })).toHaveAccessibleName("View commit (opens in a new tab)");

    fireEvent.click(screen.getByRole("row", { name: "Open run for Pushed branch" }));
    expect(await screen.findByRole("dialog", { name: "Coordinate remediation" })).toBeVisible();
    expect(window.location.search).toContain("execution=remediate%3Afinding-1");
  });

  it("stores filters in the URL and requests a filtered first page", async () => {
    render(<AuditLogPage dashboard={null} onChanged={vi.fn<() => void>()} />);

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
      render(<AuditLogPage dashboard={null} onChanged={() => {}} />);
    });
    expect(screen.getByRole("cell", { name: "No actions found." })).toHaveAttribute("colspan", "4");
    expect(screen.getAllByRole("columnheader")).toHaveLength(4);
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(screen.getByRole("alert")).toHaveTextContent("Refresh unavailable");
    expect(screen.queryByText("No actions found.")).not.toBeInTheDocument();
  });
});
