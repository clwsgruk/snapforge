import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import type { OperationReceipt, SnapshotOperation, SnapshotProposalReview } from "@monitor/lib/dashboard-types";
import { proposalStagingReceipt, pullRequestEffectURL } from "@monitor/views/dashboard/lib/operation-effect";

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

type ReviewSample = {
  review: SnapshotProposalReview;
  receipt: OperationReceipt;
  action: Parameters<typeof proposalStagingReceipt>[0];
  repair: NonNullable<Parameters<typeof proposalStagingReceipt>[1]>;
};

const repoPart = gs.fromRegex("[A-Za-z0-9][A-Za-z0-9_.-]*");
const sha = gs.fromRegex("[0-9a-f]{40}");

const stagedSample = (tc: hegel.TestCase): ReviewSample => {
  const name = tc.draw(repoPart);
  const repository = `upstream/${name}`;
  const fork = `${tc.draw(repoPart)}/${name}`;
  const base = tc.draw(sha);
  const head = tc.draw(sha);
  const id = `op-repair-${tc.draw(repoPart)}`;
  const url = `https://github.com/${fork}/compare/${base}...${head}`;
  const receipt = { effect: "staging", repository: fork, url, recorded_at: "" };

  const review = {
    base_sha: base,
    staging_commit_sha: head,
    staging_repository: fork,
    staging_branch: "maintenance/fix",
    patch_digest: "",
  };

  return {
    review,
    receipt,
    action: { kind: "proposal-approval", operation_id: id, repository, review },
    repair: { kind: "repair", id, subject: { repository }, receipts: [receipt] },
  };
};

test("selects the recorded proposal comparison among other staging receipts", () =>
  hegel.test((tc) => {
    const { action, repair, receipt } = stagedSample(tc);
    const other = { ...receipt, url: `${receipt.url}/files` };
    const legacy = { ...receipt, url: `https://github.com/${receipt.repository}/tree/maintenance/fix` };

    expect(proposalStagingReceipt(action, { ...repair, receipts: [other, receipt, legacy] })).toBe(receipt);
    expect(proposalStagingReceipt(action, { ...repair, receipts: [legacy, other] })).toBeUndefined();
  }));

test("only a matching repair and bound proposal can supply the comparison", () =>
  hegel.test((tc) => {
    const { action, review, repair, receipt } = stagedSample(tc);

    for (const changed of [
      { ...action, review: undefined },
      { ...action, kind: "notify" },
      { ...action, repository: action.repository + "-other" },
      { ...action, operation_id: repair.id + "-other" },
      { ...action, review: { ...review, staging_repository: receipt.repository + "-other" } },
    ])
      expect(proposalStagingReceipt(changed, repair)).toBeUndefined();

    for (const changed of [
      undefined,
      { ...repair, kind: "apply" as const },
      { ...repair, receipts: undefined },
      { ...repair, receipts: [{ ...receipt, effect: "pull-request" }] },
      { ...repair, receipts: [{ ...receipt, repository: receipt.repository + "-other" }] },
    ])
      expect(proposalStagingReceipt(action, changed)).toBeUndefined();
  }));

test("withholds altered or noncanonical staging comparison URLs", () =>
  hegel.test((tc) => {
    const { action, review, repair, receipt } = stagedSample(tc);
    const { staging_repository: fork, base_sha: base, staging_commit_sha: head } = review;
    const path = `https://github.com/${fork}/compare/`;
    const href = `${path}${base}...${head}`;
    const differentHead = head.endsWith("0") ? head.slice(0, -1) + "1" : head.slice(0, -1) + "0";

    for (const url of [
      undefined,
      href + "?pr=12",
      href + "#files",
      href + "/",
      href + tc.draw(gs.text({ minSize: 1 })),
      href.replace("https:", "http:"),
      href.replace("github.com", "github.com:443"),
      href.replace("github.com", "example.com"),
      href.replace("github.com", "guest@github.com"),
      href.replace("/compare/", "/compare%2F"),
      `${path}${base}..${head}`,
      `${path}${base}....${head}`,
      `${path}${base}...${differentHead}`,
      ...(base === head ? [] : [`${path}${head}...${base}`]),
      `${path}${base.slice(1)}...${head}`,
    ])
      expect(proposalStagingReceipt(action, { ...repair, receipts: [{ ...receipt, url }] })).toBeUndefined();
  }));

test("two matching records with a malformed commit still cannot supply an approval comparison", () =>
  hegel.test((tc) => {
    const { action, review, repair, receipt } = stagedSample(tc);

    const invalid = tc.draw(
      gs.sampledFrom(["", review.base_sha.slice(1), review.base_sha + "0", "main", "f".repeat(39) + "g"]),
    );

    for (const key of ["base_sha", "staging_commit_sha"]) {
      const malformed = { ...review, [key]: invalid };
      const url = `https://github.com/${receipt.repository}/compare/${malformed.base_sha}...${malformed.staging_commit_sha}`;

      expect(
        proposalStagingReceipt({ ...action, review: malformed }, { ...repair, receipts: [{ ...receipt, url }] }),
      ).toBeUndefined();
    }
  }));
