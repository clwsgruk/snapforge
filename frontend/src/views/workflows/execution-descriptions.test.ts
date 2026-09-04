import { expect, test } from "vitest";

import { executionOutcomeText } from "@monitor/views/workflows/execution-descriptions";

test.each([
  [{ kind: "github-fyi", outcome: "disabled", status: "succeeded" }, "skipped — GitHub writes were disabled"],
  [{ kind: "github-fyi", outcome: "not-needed", status: "succeeded" }, "not needed"],
  [{ kind: "github-fyi", outcome: "comment-sent", status: "succeeded" }, "comment sent"],
  [{ kind: "github-fyi", status: "succeeded" }, "check complete"],
  [{ kind: "finding", outcome: "remediation-disabled", status: "succeeded" }, "remediation disabled"],
  [{ kind: "repository-scan", status: "running" }, "in progress"],
] as const)("presents execution outcome %#", (execution, expected) => {
  expect(executionOutcomeText(execution)).toBe(expected);
});
