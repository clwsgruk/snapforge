import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { GitHubRerunSummary } from "@monitor/views/workflows/github-rerun-summary";

afterEach(cleanup);

test("shows the attempt requested by Snapforge and the current GitHub rerun count", () => {
  render(
    <GitHubRerunSummary
      run={{
        id: 42,
        name: "Publish",
        url: "https://github.com/snapcrafters/example/actions/runs/42",
        triggering_attempt: 2,
        current_attempt: 4,
        rerun_count: 3,
        requested: true,
        requested_attempt: 3,
        status: "completed",
        conclusion: "success",
        refreshed_at: "2026-09-04T13:00:00Z",
      }}
    />,
  );

  expect(screen.getByText("Requested attempt 3")).toBeInTheDocument();
  expect(screen.getByText("3 reruns")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Attempt 4" })).toHaveAttribute(
    "href",
    "https://github.com/snapcrafters/example/actions/runs/42/attempts/4",
  );
});

test("distinguishes an already-advanced run from a rerun requested by Snapforge", () => {
  render(
    <GitHubRerunSummary
      run={{ id: 42, triggering_attempt: 1, current_attempt: 2, rerun_count: 1, requested: false }}
    />,
  );

  expect(screen.getByText("No request needed; already at attempt 2")).toBeInTheDocument();
});
