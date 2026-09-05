import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import WorkflowsPage from "@monitor/views/workflows/workflows-page";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

test("defaults the run history to all statuses", async () => {
  window.history.replaceState(null, "", "/workflows");
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
    new Response(
      JSON.stringify({
        runs: [],
        page: 1,
        page_size: 10,
        has_previous: false,
        has_next: false,
      }),
      { status: 200, headers: { "Content-Type": "application/json" } },
    ),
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
