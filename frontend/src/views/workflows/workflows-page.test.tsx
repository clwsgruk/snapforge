import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { emptyDashboard } from "@monitor/test-dashboard";
import { operations } from "@monitor/test-operations";
import WorkflowsPage from "@monitor/views/workflows/workflows-page";

const dashboard = { ...emptyDashboard, operations };

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

test("defaults to all operations without requesting execution history", () => {
  window.history.replaceState(null, "", "/workflows");

  const fetchMock = vi.fn<typeof fetch>();

  vi.stubGlobal("fetch", fetchMock);
  render(<WorkflowsPage dashboard={dashboard} />);

  expect(screen.getByRole("link", { name: "All" })).toHaveAttribute("aria-current", "page");
  expect(screen.getByRole("table", { name: "Operations" })).toBeVisible();
  expect(screen.getByText("7 operations", { exact: true })).toBeInTheDocument();
  expect(fetchMock).not.toHaveBeenCalled();
});

test("filters operations locally and opens a repair from the fixture", async () => {
  window.history.replaceState(null, "", "/workflows?view=failed");
  render(<WorkflowsPage dashboard={dashboard} />);

  expect(screen.getByRole("link", { name: "Failed" })).toHaveAttribute("aria-current", "page");
  expect(screen.getByText("3 operations", { exact: true })).toBeInTheDocument();
  expect(screen.queryByText(/op-decision-retry-audacity/)).not.toBeInTheDocument();

  fireEvent.click(screen.getByRole("button", { name: "Open details for Repair operation op-repair-audacity-2" }));

  expect(window.location.search).toBe("?view=failed&operation=op-repair-audacity-2");
  expect(screen.getByRole("dialog", { name: "Repair operation" })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Validation failed · 3 of 3 attempts" })).toBeVisible();

  fireEvent(screen.getByRole("dialog"), new Event("close"));
  await waitFor(() => expect(window.location.search).toBe("?view=failed"));
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});

test("keeps the repository when switching status and opening an expanded operation", async () => {
  window.history.replaceState(null, "", "/workflows?view=all&page=2");
  render(<WorkflowsPage dashboard={dashboard} />);

  fireEvent.click(screen.getByRole("button", { name: "Filters" }));
  fireEvent.change(screen.getByLabelText("Repository"), { target: { value: "snapcrafters/audacity" } });
  fireEvent.click(screen.getByRole("link", { name: "Failed" }));
  expect(window.location.search).toBe("?view=failed&repository=snapcrafters%2Faudacity");
  expect(screen.getByText("2 operations")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Open details for Repair operation op-repair-audacity-2" }));
  expect(await screen.findByRole("link", { name: "Open full screen" })).toHaveAttribute(
    "href",
    "/workflows/operations/op-repair-audacity-2?view=failed&repository=snapcrafters%2Faudacity",
  );
});

test.each([
  "/workflows/operations/op-repair-audacity-2?view=failed",
  "/workflows/runs/op-repair-audacity-2?view=failed",
])("opens the expanded operation route %s", (path) => {
  window.history.replaceState(null, "", path);
  render(<WorkflowsPage dashboard={dashboard} />);

  expect(screen.getByRole("region", { name: "Repair operation" })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Repair operation", level: 2 })).toBeInTheDocument();
  expect(screen.queryByRole("table", { name: "Operations" })).not.toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Collapse to fly-out" })).toHaveAttribute(
    "href",
    "/workflows?view=failed&operation=op-repair-audacity-2",
  );
});

test("reports a selected operation missing from the snapshot", () => {
  window.history.replaceState(null, "", "/workflows?operation=op-removed");
  render(<WorkflowsPage dashboard={dashboard} />);

  expect(screen.getByRole("alert")).toHaveTextContent("Operation op-removed is not present in this snapshot.");
});

test.each([
  ["all", "No operations recorded in this snapshot."],
  ["in-flight", "No active operations."],
  ["failed", "No failed operations."],
  ["completed", "No completed operations."],
  ["cancelled", "No cancelled operations."],
  ["unknown", "No operations with an unknown outcome."],
])("shows a quiet table row for empty %s operations", (view, message) => {
  window.history.replaceState(null, "", `/workflows?view=${view}`);
  render(<WorkflowsPage dashboard={{ ...dashboard, operations: [] }} />);

  expect(screen.getByRole("cell", { name: message })).toHaveAttribute("colspan", "4");
  expect(screen.getAllByRole("columnheader")).toHaveLength(4);
});

test("a bookmarked operation infers its page and preserves the HTTP label verbatim", () => {
  const rows = Array.from({ length: 26 }, (_, index) => ({
    ...operations[0],
    id: `op-${String(index).padStart(2, "0")}`,
    label: `Confirmed rerun ${index}`,
  }));

  window.history.replaceState(null, "", "/workflows?operation=op-25");
  render(<WorkflowsPage dashboard={{ ...dashboard, operations: rows }} />);
  expect(screen.getByRole("cell", { name: "Confirmed rerun 25" })).toBeVisible();
  expect(screen.getByRole("link", { name: "Open full screen" })).toHaveAttribute(
    "href",
    "/workflows/operations/op-25?view=all&page=2",
  );
});
