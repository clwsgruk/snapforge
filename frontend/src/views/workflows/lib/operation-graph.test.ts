import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import type {
  OperationAttempt,
  OperationEvidence,
  OperationPhase,
  OperationReceipt,
  SnapshotOperation,
} from "@monitor/lib/dashboard-types";
import { defaultControllerRepository } from "@monitor/lib/repository";
import {
  actionsJobURL,
  actionsRunURL,
  evidenceURL,
  latestActionsRunURL,
  phasesForAttempt,
  receiptRunURL,
  receiptURL,
  retryLineage,
} from "@monitor/views/workflows/lib/operation-graph";

import { repairRounds } from "./repair-rounds";

const controller = defaultControllerRepository;

const iso = (seconds: number): string => new Date(seconds * 1000).toISOString();

const phase = (
  runID: number,
  startedAt: number,
  completedAt: number,
  iteration?: number,
  repository = controller,
): OperationPhase => ({
  name: "repair",
  job: "repair",
  status: "success",
  run: { repository, workflow: "repair.yml", run_id: runID, run_attempt: 1, job_id: runID + 1000 },
  iteration,
  started_at: iso(startedAt),
  completed_at: iso(completedAt),
});

const attempt = (iteration: number, startedAt: number, completedAt: number): OperationAttempt => ({
  iteration,
  status: "rejected",
  started_at: iso(startedAt),
  completed_at: iso(completedAt),
});

const operation = (id: string, phases: OperationPhase[] = [], retryOf?: string): SnapshotOperation => ({
  id,
  kind: "repair",
  status: "failed",
  outcome: "validation-exhausted",
  label: "",
  lineage: { retry_of: retryOf },
  created_at: "2026-11-30T11:00:00Z",
  updated_at: "2026-11-30T12:00:00Z",
  operator_retry_allowed: true,
  phases,
});

const receipt = (repository: string, url?: string): OperationReceipt => ({
  effect: "comment",
  repository,
  url,
  target_run: { repository, run_id: 1, run_attempt: 1 },
  recorded_at: "2026-11-30T12:00:00Z",
});

const evidencePhases = (
  scenario: "controller" | "cross" | "missing" | "both" | "duplicate",
  controllerPhase: OperationPhase,
  crossRepositoryPhase: OperationPhase,
): OperationPhase[] => {
  if (scenario === "controller" || scenario === "duplicate") {
    return scenario === "duplicate" ? [controllerPhase, controllerPhase] : [controllerPhase];
  }

  if (scenario === "cross") return [crossRepositoryPhase];

  if (scenario === "both") return [crossRepositoryPhase, controllerPhase];

  return [];
};

test("attempt phase association is complete and correct for generated multi-phase operations", () =>
  hegel.test((tc) => {
    const runID = tc.draw(gs.integers({ minValue: 1, maxValue: 1000 }));
    const firstStart = tc.draw(gs.integers({ minValue: 100, maxValue: 1000 }));
    const firstDuration = tc.draw(gs.integers({ minValue: 20, maxValue: 200 }));
    const gap = tc.draw(gs.integers({ minValue: 11, maxValue: 100 }));
    const secondDuration = tc.draw(gs.integers({ minValue: 20, maxValue: 200 }));
    const explicitIteration = tc.draw(gs.sampledFrom([undefined, 1]));
    const firstEnd = firstStart + firstDuration;
    const secondStart = firstEnd + gap;
    const secondEnd = secondStart + secondDuration;

    const touching = phase(runID + 6, secondEnd, secondEnd);
    const missingStart = { ...touching, started_at: undefined };
    const wrongIteration = phase(runID + 7, secondStart, secondEnd, 3);

    const phases = [
      phase(runID + 1, firstStart - 10, firstEnd + 10, explicitIteration),
      phase(runID + 2, firstStart, firstEnd),
      phase(runID + 3, firstStart - 100, firstStart - 50),
      phase(runID + 4, secondStart, secondEnd),
      phase(runID + 5, secondEnd + 50, secondEnd + 100),
      touching,
      missingStart,
      wrongIteration,
    ];

    const item = {
      ...operation("op-phases", phases),
      attempts: [attempt(1, firstStart, firstEnd), attempt(2, secondStart, secondEnd)],
    };

    const expectedFirst = explicitIteration ? [phases[0]] : phases.slice(0, 2);

    expect(phasesForAttempt(item, item.attempts[0])).toEqual(expectedFirst);
    expect(phasesForAttempt(item, item.attempts[1])).toEqual([phases[3], touching]);
  }));

test("retry lineage is cycle-safe and independent of generated input order", () =>
  hegel.test((tc) => {
    const count = tc.draw(gs.integers({ minValue: 1, maxValue: 8 }));
    const ids = Array.from({ length: count }, (_item, index) => `op-${index}`);

    const operations = ids.map((id) => {
      const retryOf = tc.draw(gs.sampledFrom([undefined, ...ids, "op-missing"]));

      return operation(id, [], retryOf);
    });

    const selected = tc.draw(gs.sampledFrom(operations));
    const shuffled = tc.draw(gs.permutations(operations));
    const lineage = retryLineage(selected.id, operations);

    expect(retryLineage(selected.id, shuffled)).toEqual(lineage);
    expect(lineage).toContain(selected);
    expect(new Set(lineage.map((item) => item.id)).size).toBe(lineage.length);
    expect(lineage.length).toBeLessThanOrEqual(operations.length);

    for (const [index, item] of lineage.slice(1).entries()) {
      expect(item.lineage?.retry_of).toBe(lineage[index]?.id);
    }
  }));

test("retry lineage is maximal and deterministic through generated branches", () =>
  hegel.test((tc) => {
    const count = tc.draw(gs.integers({ minValue: 2, maxValue: 7 }));
    const includeBranchChild = tc.draw(gs.booleans());

    const main = Array.from({ length: count }, (_item, index) =>
      operation(`op-${index}`, [], index === 0 ? undefined : `op-${index - 1}`),
    );

    const selected = main.at(-1);

    if (!selected) throw new Error("Generated lineage is empty");

    const branchA = { ...operation("branch-a", [], selected.id), created_at: "2026-11-30T11:01:00Z" };
    const branchB = { ...operation("branch-b", [], selected.id), created_at: "2026-11-30T11:02:00Z" };
    const branchChild = { ...operation("branch-a-child", [], branchA.id), created_at: "2026-11-30T11:03:00Z" };
    const operations = [...main, branchA, branchB, ...(includeBranchChild ? [branchChild] : [])];
    const shuffled = tc.draw(gs.permutations(operations));
    const expected = [...main.map((item) => item.id), branchA.id, ...(includeBranchChild ? [branchChild.id] : [])];

    expect(retryLineage(selected.id, shuffled).map((item) => item.id)).toEqual(expected);
    expect(retryLineage(selected.id, operations).map((item) => item.id)).toEqual(expected);
  }));

test("evidence links require a fresh redacted artifact and a controller phase", () =>
  hegel.test((tc) => {
    const runID = tc.draw(gs.integers({ minValue: 1, maxValue: 999999 }));
    const artifactID = tc.draw(gs.integers({ minValue: 1, maxValue: 999999 }));
    const artifact = tc.draw(gs.sampledFrom([undefined, 0, artifactID]));
    const matchingRun = tc.draw(gs.booleans());
    const matchingAttempt = tc.draw(gs.booleans());
    const redacted = tc.draw(gs.booleans());
    const expiryDelta = tc.draw(gs.integers({ minValue: -10, maxValue: 10 }));
    const now = new Date(1_000_000_000);
    const controllerPhase = phase(runID, 0, 100);
    const crossRepositoryPhase = phase(runID, 0, 100, undefined, "snapcrafters/audacity");
    const scenarios = ["controller", "cross", "missing", "both", "duplicate"] as const;

    for (const scenario of scenarios) {
      const phases = evidencePhases(scenario, controllerPhase, crossRepositoryPhase);

      const evidence: OperationEvidence = {
        name: "validation-log",
        digest: "sha256:abcd",
        run_id: matchingRun ? runID : runID + 1,
        run_attempt: matchingAttempt ? 1 : 2,
        artifact_id: artifact,
        expires_at: new Date(now.getTime() + expiryDelta * 1000).toISOString(),
        redacted,
      };

      const hasController = scenario !== "cross" && scenario !== "missing";

      const eligible =
        hasController && matchingRun && matchingAttempt && artifact === artifactID && redacted && expiryDelta > 0;

      const expected = eligible
        ? `https://github.com/clwsgruk/snapforge/actions/runs/${runID}/artifacts/${artifactID}`
        : undefined;

      const href = evidenceURL(evidence, operation("op-evidence", phases), now);

      expect(href).toBe(expected);
    }

    const customRepository = "example/controller";

    const customEvidence: OperationEvidence = {
      name: "validation-log",
      digest: "sha256:abcd",
      run_id: runID,
      run_attempt: 1,
      artifact_id: artifactID,
      expires_at: new Date(now.getTime() + 1000).toISOString(),
      redacted: true,
    };

    const customOperation = operation("op-custom", [phase(runID, 0, 100, undefined, customRepository)]);

    expect(evidenceURL(customEvidence, customOperation, now, customRepository)).toBe(
      `https://github.com/example/controller/actions/runs/${runID}/artifacts/${artifactID}`,
    );
    expect(evidenceURL(customEvidence, customOperation, now)).toBeUndefined();
  }));

test("artifact links preserve controller repositories containing the attempt path segment", () => {
  const run = phase(27, 0, 100, undefined, "attempts/1");

  const artifact: OperationEvidence = {
    name: "log",
    digest: "sha256:abcd",
    run_id: 27,
    run_attempt: 1,
    artifact_id: 42,
    redacted: true,
    expires_at: iso(100),
  };

  expect(evidenceURL(artifact, operation("op", [run]), new Date(0), "attempts/1")).toBe(
    "https://github.com/attempts/1/actions/runs/27/artifacts/42",
  );
});

test("generated repository coordinates produce only HTTPS GitHub run links", () =>
  hegel.test((tc) => {
    const suffix = tc.draw(gs.integers({ minValue: 1, maxValue: 1000 }));
    const validRepository = tc.draw(gs.booleans());
    const invalid = tc.draw(gs.sampledFrom(["", "/repo", "-owner/repo", "owner/.repo", "owner/repo/sub"]));
    const repository = validRepository ? `owner-${suffix}/repo_${suffix}.test` : invalid;
    const coordinates = [0, -1, 0.5, Number.MAX_SAFE_INTEGER + 1, suffix];
    const runID = tc.draw(gs.sampledFrom(coordinates));
    const runAttempt = tc.draw(gs.sampledFrom(coordinates));
    const jobID = tc.draw(gs.sampledFrom(coordinates));

    const linkedPhase: OperationPhase = {
      name: "repair",
      job: "repair",
      status: "success",
      run: { repository, workflow: "repair.yml", run_id: runID, run_attempt: runAttempt, job_id: jobID },
    };

    const runURL = actionsRunURL(linkedPhase.run);
    const jobURL = actionsJobURL(linkedPhase);

    const targetReceipt = {
      ...receipt(repository),
      target_run: { repository, run_id: runID, run_attempt: runAttempt },
    };

    const validCoordinates = {
      ...linkedPhase.run,
      repository: `org/r-${suffix}`,
      run_id: suffix,
      run_attempt: 1,
      job_id: suffix + 1,
    };

    expect(actionsJobURL({ ...linkedPhase, run: validCoordinates })).toBe(
      `https://github.com/org/r-${suffix}/actions/runs/${suffix}/job/${suffix + 1}`,
    );

    const validRun = validRepository && runID === suffix && runAttempt === suffix;
    const root = `https://github.com/${repository}/actions/runs/${runID}`;
    const expectedRun = validRun ? `${root}/attempts/${runAttempt}` : undefined;

    expect(runURL).toBe(expectedRun);
    expect(jobURL).toBe(validRun && jobID === suffix ? `${root}/job/${jobID}` : undefined);
    expect(receiptRunURL(targetReceipt)).toBe(expectedRun);
    expect(receiptRunURL({ ...targetReceipt, target_run: undefined })).toBeUndefined();
  }));

test("receipt URLs require generated repository paths on GitHub HTTPS", () =>
  hegel.test((tc) => {
    const number = tc.draw(gs.integers({ minValue: 1, maxValue: 999999 }));
    const name = `repo-${number}`;
    const repo = `owner/${name}`;
    const root = `https://github.com/${repo}`;
    const arbitrary = tc.draw(gs.text({ maxSize: 80 }));

    expect(receiptURL(receipt(repo, root))).toBe(root);
    expect(receiptURL(receipt(repo, `${root}/issues/${number}`))).toBe(`${root}/issues/${number}`);

    for (const url of [
      `javascript:${arbitrary}`,
      `http://github.com/${repo}`,
      `https://evil.example/${repo}`,
      `${root}-other/issues/1`,
      `https://github.com/another/${name}/issues/1`,
    ]) {
      expect(receiptURL(receipt(repo, url))).toBeUndefined();
    }
  }));

test("links a pending operation to its reserved run", () => {
  const pending: SnapshotOperation = {
    id: "op-repair-pending",
    kind: "repair",
    label: "Pending",
    status: "pending",
    created_at: iso(0),
    updated_at: iso(0),
    operator_retry_allowed: false,
    phases: [],
    owner: {
      ref: "refs/heads/main",
      run: { repository: controller, workflow: "monitor.yaml", run_id: 42, run_attempt: 2 },
    },
  };

  expect(latestActionsRunURL(pending)).toBe(`https://github.com/${controller}/actions/runs/42/attempts/2`);
});

test("only copied revision attempts use the original operation's evidence", () => {
  const subject = { repository: "owner/app", finding_id: "finding" };
  const original = { ...operation("original"), subject, attempts: [attempt(1, 10, 20)] };

  const revision = {
    ...operation("revision"),
    subject,
    attempts: [attempt(1, 10, 20)],
    lineage: { parent_operation_id: original.id },
  };

  const retry = { ...revision, lineage: { ...revision.lineage, retry_of: original.id } };
  const unrelated = { ...original, subject: { ...subject, finding_id: "another" } };
  const differentRound = { ...original, attempts: [attempt(1, 1, 5)] };

  expect(repairRounds(revision, [original])[0].source).toBe(original);
  expect(repairRounds(retry, [original])[0].source).toBe(retry);
  expect(repairRounds(revision, [unrelated])[0].source).toBe(revision);
  expect(repairRounds(revision, [differentRound])[0].source).toBe(revision);
});
