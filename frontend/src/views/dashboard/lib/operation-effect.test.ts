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
  const typed = operation("pull request opened or reused: https://github.com/snapcrafters/example/pull/11");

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
    const digits = tc.draw(gs.integers({ minValue: 0, maxValue: 999999 }));
    const invalid = tc.draw(gs.sampledFrom(["/", "%2F", " ", "?", "#", "９", "x"]));
    const trailing = tc.draw(gs.text({ maxSize: 40 }));
    const prefix = "pull request opened or reused: ";
    const base = "https://github.com/snapcrafters/example/pull/17";

    expect(pullRequestEffectURL(operation(`${prefix}${base}${digits}`))).toBe(`${base}${digits}`);
    expect(pullRequestEffectURL(operation(`${prefix}${base}${digits}${invalid}${trailing}`))).toBeUndefined();
  }));
