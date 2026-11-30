import { readFileSync } from "node:fs";

import type { SnapshotOperation } from "@monitor/lib/dashboard-types";

import { dashboard } from "./dashboard-fixture";

const snapshot: { operations: SnapshotOperation[] } = JSON.parse(
  readFileSync(new URL("../../fixtures/snapshot/dashboard.json", import.meta.url), "utf8"),
);

export const fixtureOperations = snapshot.operations;

export const operationDashboard = {
  ...dashboard,
  executions: [],
  operations: fixtureOperations,
};
