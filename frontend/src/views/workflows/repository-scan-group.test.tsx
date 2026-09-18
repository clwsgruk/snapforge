import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import type { Execution, ExecutionStep } from "@monitor/lib/dashboard-types";
import { RepositoryScanGroup } from "@monitor/views/workflows/repository-scan-group";

const execution = (overrides: Partial<Execution> & Pick<Execution, "id" | "kind">): Execution => ({
  repository: "snapcrafters/example",
  status: "succeeded",
  attempts: 1,
  created_at: "2026-09-04T13:00:00Z",
  updated_at: "2026-09-04T13:01:00Z",
  ...overrides,
});

const scanStep = (childExecutionID: string): ExecutionStep => ({
  id: 1,
  name: "maintenance.repository-scan",
  child_execution_id: childExecutionID,
});

afterEach(cleanup);

test("summarizes a completed classification by its durable outcome", () => {
  const scan = execution({ id: "scan:example", kind: "repository-scan" });

  const finding = execution({
    id: "finding:example",
    kind: "finding",
    parent_id: scan.id,
    outcome: "remediation-disabled",
    disposition: "non-transient",
  });

  render(
    <RepositoryScanGroup
      executions={[scan, finding]}
      executionHref={(id) => `/workflows?execution=${id}`}
      expanded={false}
      parentExecutionID="scheduled:one"
      steps={[scanStep(scan.id)]}
    />,
  );

  const scans = screen.getByText("Repository scans", { exact: true });
  const followUp = screen.getByText("Follow-up activity", { exact: true });

  expect(scans.compareDocumentPosition(followUp) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(screen.queryByText("Routine scans", { exact: true })).not.toBeInTheDocument();
  expect(screen.getByText("1 completed", { exact: true })).toBeInTheDocument();
  expect(screen.getByText("1 flow across 1 repository", { exact: true })).toBeInTheDocument();
  expect(screen.getByText(/Remediation disabled/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Show finding flow for example" }));
  expect(screen.queryByText(/Scan succeeded/)).not.toBeInTheDocument();
  expect(screen.getByText("Finding handling", { selector: "strong" })).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "Finding handling" })).not.toBeInTheDocument();
  expect(screen.getByText(/Non transient/)).toBeInTheDocument();
});

test("collapses a notification wrapper around the meaningful FYI check", () => {
  const scan = execution({ id: "scan:example", kind: "repository-scan" });

  const finding = execution({
    id: "finding:example",
    kind: "finding",
    parent_id: scan.id,
    outcome: "notification-checked",
  });

  const notification = execution({
    id: "notify:example",
    kind: "github-fyi",
    parent_id: finding.id,
    outcome: "disabled",
  });

  render(
    <RepositoryScanGroup
      executions={[scan, finding, notification]}
      executionHref={(id) => `/workflows?execution=${id}`}
      expanded={false}
      parentExecutionID="scheduled:one"
      steps={[scanStep(scan.id)]}
    />,
  );

  expect(screen.getByText(/FYI skipped — GitHub writes were disabled/)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Show finding flow for example" }));
  expect(screen.queryByRole("link", { name: "Finding handling" })).not.toBeInTheDocument();
  expect(screen.getByText("FYI check", { selector: "strong" })).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "FYI check" })).not.toBeInTheDocument();
});
