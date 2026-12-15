import { readFileSync } from "node:fs";

import type { Dashboard, SnapshotOperation } from "@monitor/lib/dashboard-types";

type StoredScenario = Pick<
  Dashboard,
  "findings" | "classification_history" | "coverage" | "pending_actions" | "allowed_controls"
> & {
  observations: Pick<Dashboard, "repositories" | "failed_runs" | "testing_issues" | "pull_requests">;
  operations: Omit<SnapshotOperation, "label">[];
};

export const snapshot: StoredScenario = JSON.parse(
  readFileSync(process.cwd() + "/../fixtures/snapshot/dashboard.json", "utf8"),
);

// The publisher stores the operation records. The Go HTTP projection adds their display labels.
const operationLabels = new Map([
  ["op-decision-retry-audacity", "retry-requested"],
  ["op-apply-fyi-signal", "already-applied"],
  ["op-scan-20261130T1117Z", "Scan incomplete"],
  ["op-repair-audacity-1", "Time budget exhausted · 2 of 3 attempts"],
  ["op-repair-audacity-2", "Validation failed · 3 of 3 attempts"],
  ["op-repair-obs-1", "Validated · 1 of 3 attempts"],
  ["op-apply-rerun-signal", "Skipped: no write credential"],
]);

export const operations: SnapshotOperation[] = snapshot.operations.map((item) => {
  const label = operationLabels.get(item.id);

  if (!label) throw new Error(`Missing projected label for ${item.id}`);

  return { ...item, label };
});
