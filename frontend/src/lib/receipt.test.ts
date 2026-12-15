import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import { receiptURL } from "./receipt";

const recorded_at = "2026-11-30T12:00:00Z";
const positive = gs.integers({ minValue: 1, maxValue: Number.MAX_SAFE_INTEGER });
const repoPart = gs.fromRegex("[A-Za-z0-9][A-Za-z0-9_.-]*");

test("a pull request or comment must link to the exact recorded repository, type and number", () =>
  hegel.test(
    (tc) => {
      const repository = `${tc.draw(repoPart)}/${tc.draw(repoPart)}`;
      const number = tc.draw(positive);
      const suffix = tc.draw(gs.text());
      const root = `https://github.com/${repository}`;
      const url = `${root}/pull/${number}`;
      const issue = `${root}/issues/${number}`;
      const receipt = { effect: "pull-request", repository, number, url, recorded_at };
      const comment = { ...receipt, effect: "comment" };

      expect(receiptURL(receipt)).toBe(url);
      expect(receiptURL({ ...receipt, url: issue })).toBeUndefined();
      expect(receiptURL(comment)).toBe(url);
      expect(receiptURL({ ...comment, url: issue })).toBe(issue);

      for (const wrong of [
        `${root}/pull/0${number}`,
        `${url}?${suffix}`,
        `${url}#${suffix}`,
        `${root}-other/pull/${number}`,
        `https://example.org/${repository}/pull/${number}`,
      ]) {
        expect(receiptURL({ ...receipt, url: wrong })).toBeUndefined();
      }

      expect(receiptURL({ ...receipt, number: number === 1 ? 2 : number - 1 })).toBeUndefined();
      expect(receiptURL({ ...receipt, number: 0, url: `${root}/pull/0` })).toBeUndefined();
    },
    { testCases: 1000 },
  ));

test("rerun and cancellation receipts must agree with all three target coordinates", () =>
  hegel.test(
    (tc) => {
      const repository = `owner/${tc.draw(repoPart)}`;
      const run_id = tc.draw(positive);
      const run_attempt = tc.draw(positive);
      const target_run = { repository, run_id, run_attempt };
      const url = `https://github.com/${repository}/actions/runs/${run_id}/attempts/${run_attempt}`;

      for (const effect of ["rerun", "cancel"]) {
        const receipt = { effect, repository, url, recorded_at, target_run };

        expect(receiptURL(receipt)).toBe(url);
        expect(receiptURL({ ...receipt, repository: repository + "-other" })).toBeUndefined();
        expect(receiptURL({ ...receipt, target_run: undefined })).toBeUndefined();
        expect(receiptURL({ ...receipt, target_run: { ...target_run, run_id: run_id + 1 } })).toBeUndefined();
        expect(receiptURL({ ...receipt, target_run: { ...target_run, run_attempt: run_attempt + 1 } })).toBeUndefined();
        expect(receiptURL({ ...receipt, url: url + "/job/5" })).toBeUndefined();
      }
    },
    { testCases: 1000 },
  ));

test("workflow enablement receipts keep the producer's workflow link", () => {
  const receipt = { effect: "enable-workflow", repository: "org/repo", recorded_at, workflow_id: 23 };

  for (const path of ["actions/workflows/check.yml", "blob/main/.github/workflows/check.yaml"]) {
    const url = `https://github.com/org/repo/${path}`;

    expect(receiptURL({ ...receipt, url })).toBe(url);
    expect(receiptURL({ ...receipt, url, workflow_id: 0 })).toBeUndefined();
  }
});
