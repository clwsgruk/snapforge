import { readFileSync } from "node:fs";

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";
import WorkflowsPage from "@monitor/views/workflows/workflows-page";

const fixture: { operations: SnapshotOperation[] } = JSON.parse(
  readFileSync(`${process.cwd()}/../fixtures/snapshot/dashboard.json`, "utf8"),
);

const dashboard: Dashboard = {
  schema_version: 3,
  application_version: "1234567890abcdef",
  collected_at: "2026-11-30T12:05:00Z",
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
  configuration: {},
  monitor: { running: false },
  summary: {
    repository_count: 0,
    failed_count: 0,
    in_progress_count: 0,
    needs_review_count: 0,
    health: "healthy",
  },
  operations: fixture.operations,
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

test("defaults to all operations without requesting execution history", () => {
  window.history.replaceState(null, "", "/workflows");

  const fetchMock = vi.fn<typeof fetch>();

  vi.stubGlobal("fetch", fetchMock);
  render(<WorkflowsPage dashboard={dashboard} onChanged={() => {}} />);

  expect(screen.getByRole("link", { name: "All" })).toHaveAttribute("aria-current", "page");
  expect(screen.getByRole("heading", { name: "Operation history" })).toBeInTheDocument();
  expect(screen.getByText("7 operations", { exact: true })).toBeInTheDocument();
  expect(fetchMock).not.toHaveBeenCalled();
});

test("filters operations locally and opens a repair from the fixture", () => {
  window.history.replaceState(null, "", "/workflows?view=failed");
  render(<WorkflowsPage dashboard={dashboard} onChanged={() => {}} />);

  expect(screen.getByRole("link", { name: "Failed" })).toHaveAttribute("aria-current", "page");
  expect(screen.getByText("3 operations", { exact: true })).toBeInTheDocument();
  expect(screen.queryByText(/op-decision-retry-audacity/)).not.toBeInTheDocument();

  fireEvent.click(screen.getByRole("button", { name: "Open details for Repair operation op-repair-audacity-2" }));

  expect(window.location.search).toBe("?view=failed&operation=op-repair-audacity-2");
  expect(screen.getByRole("dialog", { name: "Repair operation" })).toBeInTheDocument();
  expect(screen.getAllByText("Validation failed · 3 of 3 attempts", { exact: true }).length).toBeGreaterThan(0);

  fireEvent.keyDown(window, { key: "Escape" });
  expect(window.location.search).toBe("?view=failed");
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});

test.each([
  "/workflows/operations/op-repair-audacity-2?view=failed",
  "/workflows/runs/op-repair-audacity-2?view=failed",
])("opens the expanded operation route %s", (path) => {
  window.history.replaceState(null, "", path);
  render(<WorkflowsPage dashboard={dashboard} onChanged={() => {}} />);

  expect(screen.getByRole("region", { name: "Repair operation" })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Repair operation", level: 2 })).toBeInTheDocument();
  expect(screen.queryByRole("heading", { name: "Operation history" })).not.toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Collapse to fly-out" })).toHaveAttribute(
    "href",
    "/workflows?view=failed&operation=op-repair-audacity-2",
  );
});

test("reports a selected operation missing from the snapshot", () => {
  window.history.replaceState(null, "", "/workflows?operation=op-removed");
  render(<WorkflowsPage dashboard={dashboard} onChanged={() => {}} />);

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
  render(<WorkflowsPage dashboard={{ ...dashboard, operations: [] }} onChanged={() => {}} />);

  expect(screen.getByRole("cell", { name: message })).toHaveAttribute("colspan", "4");
  expect(screen.getAllByRole("columnheader")).toHaveLength(4);
});
