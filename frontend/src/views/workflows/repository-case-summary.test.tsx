import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import type { ClassificationRevision, Execution, ExecutionDetail, Finding } from "@monitor/lib/dashboard-types";
import { RepositoryCaseSummary } from "@monitor/views/workflows/repository-case-summary";

const scan = (steps: ExecutionDetail["steps"] = []): ExecutionDetail => ({
  id: "scan:example",
  kind: "repository-scan",
  repository: "snapcrafters/example",
  status: "succeeded",
  attempts: 1,
  created_at: "2026-09-04T11:00:00Z",
  updated_at: "2026-09-04T11:01:00Z",
  workflow_name: "maintenance.repository-scan",
  steps,
});

const execution = (overrides: Partial<Execution> & Pick<Execution, "id" | "kind">): Execution => ({
  repository: "snapcrafters/example",
  status: "succeeded",
  attempts: 1,
  created_at: "2026-09-04T11:01:00Z",
  updated_at: "2026-09-04T11:02:00Z",
  ...overrides,
});

const finding: Finding = {
  id: "finding-one",
  repository: "snapcrafters/example",
  kind: "failed-run",
  status: "open",
  summary: "Release workflow failed",
  source_url: "https://github.com/snapcrafters/example/actions/runs/1",
  first_seen_at: "2026-09-04T11:01:00Z",
  last_seen_at: "2026-09-04T11:01:00Z",
};

const classification: ClassificationRevision = {
  id: "classification-one",
  finding_id: finding.id,
  repository: finding.repository,
  revision: 1,
  classifier_id: "human:operator",
  disposition: "transient",
  confidence: 0.9,
  summary: "The runner reached GitHub's execution limit.",
  evidence: ["The job ran for six hours."],
  authoritative: true,
  created_at: "2026-09-04T11:01:30Z",
};

afterEach(cleanup);

test.each([
  ["queued", "Queued"],
  ["running", "In progress"],
  ["retrying", "In progress"],
  ["unknown", "Unknown"],
  ["failed", "Failed"],
  ["cancelled", "Cancelled"],
] as const)("does not claim quiet completion for a %s inspection", (status, label) => {
  render(
    <RepositoryCaseSummary
      actions={[]}
      classifications={[]}
      detail={{ ...scan(), status }}
      executions={[]}
      findings={[]}
    />,
  );
  expect(screen.getByText(label)).toBeInTheDocument();
  expect(screen.queryByText("Quiet")).not.toBeInTheDocument();
  expect(screen.queryByText(/was inspected and needed no follow-up/)).not.toBeInTheDocument();
});

test("summarizes a quiet repository without exposing workflow plumbing", () => {
  render(<RepositoryCaseSummary actions={[]} classifications={[]} detail={scan()} executions={[]} findings={[]} />);

  expect(screen.getByText("No findings")).toBeInTheDocument();
  expect(screen.getByText("Quiet")).toBeInTheDocument();
  expect(screen.getByText(/needed no follow-up work/)).toBeInTheDocument();
});

test("puts the finding, classification, and final failure reason in one summary", () => {
  const findingRun = execution({
    id: "finding-run",
    kind: "finding",
    parent_id: "scan:example",
    finding_id: finding.id,
    status: "failed",
    error:
      "DBOS Error MaxStepRetriesExceeded: Step rerun-failed-jobs has exceeded its maximum of 2 retries: workflow run is no longer the observed failed attempt: attempt=1 status=completed conclusion=cancelled",
  });

  render(
    <RepositoryCaseSummary
      actions={[]}
      classifications={[classification]}
      detail={scan()}
      executions={[findingRun]}
      findings={[finding]}
    />,
  );

  expect(screen.getByRole("heading", { name: "Release workflow failed" })).toBeInTheDocument();
  expect(screen.getByText("Follow-up failed")).toBeInTheDocument();
  expect(screen.getByText(/workflow was already cancelled/)).toBeInTheDocument();
  expect(screen.getByText("Transient · operator confirmed")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "View source on GitHub" })).toHaveAttribute("href", finding.source_url);
  expect(screen.queryByRole("link", { name: "Open technical run" })).not.toBeInTheDocument();
});

test("surfaces remediation state from descendants", () => {
  const findingRun = execution({
    id: "finding-run",
    kind: "finding",
    parent_id: "scan:example",
    finding_id: finding.id,
  });

  const remediation = execution({
    id: "remediation-run",
    kind: "remediation",
    parent_id: findingRun.id,
    finding_id: finding.id,
    status: "running",
  });

  render(
    <RepositoryCaseSummary
      actions={[]}
      classifications={[classification]}
      detail={scan()}
      executions={[findingRun, remediation]}
      findings={[finding]}
    />,
  );

  expect(screen.getByText("Remediation in progress")).toBeInTheDocument();
  expect(screen.getByText(classification.summary)).toBeInTheDocument();
});

test("uses the last meaningful outcome instead of a generic leaf completion", () => {
  const findingRun = execution({
    id: "finding-run",
    kind: "finding",
    parent_id: "scan:example",
    finding_id: finding.id,
    outcome: "remediation-started",
  });

  const remediation = execution({
    id: "remediation-run",
    kind: "remediation",
    parent_id: findingRun.id,
    finding_id: finding.id,
    outcome: "no-change-required",
  });

  const agent = execution({
    id: "agent-run",
    kind: "agent-remediation",
    parent_id: remediation.id,
    finding_id: finding.id,
  });

  render(
    <RepositoryCaseSummary
      actions={[]}
      classifications={[classification]}
      detail={scan()}
      executions={[findingRun, remediation, agent]}
      findings={[finding]}
    />,
  );

  expect(screen.getByText("No change required")).toBeInTheDocument();
  expect(screen.queryByText("Follow-up complete")).not.toBeInTheDocument();
});
