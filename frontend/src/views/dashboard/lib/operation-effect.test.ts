import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { pullRequestEffectURL } from "@monitor/views/dashboard/lib/operation-effect";

const operation = (reason: string): SnapshotOperation => ({
  id: "op-apply-req-one",
  kind: "apply",
  status: "succeeded",
  label: "completed",
  reason,
  subject: { repository: "snapcrafters/example" },
  created_at: "2026-11-30T12:00:00Z",
  updated_at: "2026-11-30T12:00:00Z",
  operator_retry_allowed: false,
  phases: [],
});

test("prefers a typed pull request receipt", () => {
  const typed = operation("");

  typed.receipts = [
    {
      effect: "pull-request",
      repository: "snapcrafters/example",
      url: "https://github.com/snapcrafters/example/pull/23",
      number: 23,
      recorded_at: "2026-11-30T12:00:00Z",
    },
  ];

  expect(pullRequestEffectURL(typed)).toBe("https://github.com/snapcrafters/example/pull/23");
});

test("accepts only a numeric PR URL for generated suffixes", () =>
  hegel.test((tc) => {
    const suffix = tc.draw(gs.text({ maxSize: 40 }));
    const base = "pull request opened or reused: https://github.com/snapcrafters/example/pull/17";
    const expected = /^[0-9]*$/.test(suffix) ? `https://github.com/snapcrafters/example/pull/17${suffix}` : undefined;

    expect(pullRequestEffectURL(operation(base + suffix))).toBe(expected);
  }));
