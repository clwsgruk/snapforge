import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import type { ClassificationRevision, Dashboard } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";

import { SnapshotAnalytics } from "./snapshot-analytics";

afterEach(cleanup);

test("counts retained classifications per classifier", () => {
  const revision: ClassificationRevision = {
    id: "r1",
    finding_id: "finding",
    repository: "org/example",
    revision: 1,
    classifier_id: "deps",
    disposition: "unknown",
    confidence: 0,
    summary: "",
    evidence: [],
    authoritative: false,
    created_at: emptyDashboard.collected_at,
  };

  render(
    <SnapshotAnalytics
      dashboard={{
        ...emptyDashboard,
        classification_history: [
          revision,
          { ...revision, id: "r2", revision: 2 },
          { ...revision, id: "r3", classifier_id: "base" },
        ],
      }}
    />,
  );
  expect(screen.getByRole("button", { name: "Filter failures by deps, 2 assessments" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Filter failures by base, 1 assessment" })).toBeInTheDocument();
});

const measured = {
  ...emptyDashboard,
  latest_measurement: {
    measured_at: "2026-11-30T12:04:00Z",
    measure: {
      head_sha: "a".repeat(40),
      tree_bytes: 4 * 1024 * 1024,
      dashboard_bytes: 6 * 1024 * 1024,
      reachable_history_bytes: 260 * 1024 * 1024,
      weekly_growth_bytes: 2 * 1024 * 1024,
      file_count: 1234,
      commit_count: 5678,
      snapshot_fetch_ms: 187,
    },
    snapshot_over_limit: false,
    history_over_limit: true,
  },
} satisfies Dashboard;

test("reveals the weekly measurement details", () => {
  render(<SnapshotAnalytics dashboard={measured} />);

  expect(screen.getByRole("heading", { name: "Data-branch growth" })).toBeInTheDocument();
  fireEvent.click(screen.getByText("Measurement details"));
  expect(screen.getByText("4.00 MiB")).toBeInTheDocument();
});

test.each([
  { snapshot: true, shown: "Archive review flagged", hidden: "Rotation review flagged" },
  { snapshot: false, shown: "Rotation review flagged", hidden: "Archive review flagged" },
])("shows only $shown when flagged", ({ snapshot, shown, hidden }) => {
  const latest_measurement = {
    ...measured.latest_measurement,
    snapshot_over_limit: snapshot,
    history_over_limit: !snapshot,
  };

  render(<SnapshotAnalytics dashboard={{ ...measured, latest_measurement }} />);
  expect(screen.getByText(shown)).toBeVisible();
  expect(screen.queryByText(hidden)).toBeNull();
});

test("only a strictly later observation labels the fallback run as latest", () => {
  const repository = "example/project";

  const record: ClassificationRevision = {
    id: "c1",
    repository,
    finding_id: "f1",
    classifier_id: "deps",
    revision: 1,
    created_at: "2026-11-28T09:04:00Z",
    disposition: "transient",
    confidence: 1,
    summary: "The release timed out.",
    evidence: [],
    authoritative: true,
  };

  const source = `https://github.com/${repository}/actions/runs/42/attempts/2`;
  const old = `https://github.com/${repository}/actions/runs/42/attempts/1`;

  render(
    <SnapshotAnalytics
      dashboard={{
        ...emptyDashboard,
        findings: [
          {
            id: "f1",
            repository,
            kind: "failed-run",
            status: "resolved",
            source_url: source,
            first_seen_at: record.created_at,
            last_seen_at: "2026-11-29T09:04:00Z",
            summary: "",
          },
        ],
        classification_history: [
          record,
          { ...record, id: "c2", source_url: old, summary: "Original source" },
          { ...record, id: "c3", source_url: old + "/", summary: "Malformed source" },
          { ...record, id: "c4", created_at: "2026-11-29T09:04:00Z", summary: "Same instant" },
          { ...record, id: "c5", created_at: "2026-11-29T09:04:00.000Z", summary: "Equivalent instant" },
          { ...record, id: "c6", created_at: "2026-11-30T09:04:00Z", summary: "Earlier observation" },
        ],
      }}
    />,
  );

  const fallback = within(screen.getByRole("row", { name: /The release timed out/ }));
  const explicit = within(screen.getByRole("row", { name: /Original source/ }));
  const malformed = within(screen.getByRole("row", { name: /Malformed source/ }));

  expect(fallback.getByRole("link")).toHaveAttribute("href", source);
  expect(fallback.getByText("Latest run for this finding")).toBeVisible();

  for (const summary of [/Same instant/, /Equivalent instant/, /Earlier observation/]) {
    const row = within(screen.getByRole("row", { name: summary }));

    expect(row.getByRole("link")).toHaveAttribute("href", source);
    expect(row.queryByText("Latest run for this finding")).toBeNull();
  }

  expect(explicit.getByRole("link")).toHaveAttribute("href", old);
  expect(explicit.queryByText("Latest run for this finding")).toBeNull();
  expect(malformed.getByText("Run link unavailable")).toBeVisible();
});

test("shows independent empty states without a measurement or any classifier records", () => {
  render(<SnapshotAnalytics dashboard={emptyDashboard} />);
  expect(screen.getByText("No weekly measurement has been published yet.")).toBeVisible();
  expect(screen.getByText("No classifications have been recorded in this snapshot.")).toBeVisible();
  expect(screen.queryByRole("table")).not.toBeInTheDocument();
});
