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

const controller = defaultControllerRepository;
const repositoryPattern = /^[A-Za-z0-9][A-Za-z0-9_.-]*\/[A-Za-z0-9][A-Za-z0-9_.-]*$/;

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

const expectedAttemptPhases = (item: SnapshotOperation, candidate: OperationAttempt): OperationPhase[] => {
  const explicit = item.phases.filter((entry) => entry.iteration === candidate.iteration);

  if (explicit.length > 0) return explicit;

  const attemptStart = Date.parse(candidate.started_at ?? "");
  const attemptEnd = Date.parse(candidate.completed_at ?? candidate.started_at ?? "");

  return item.phases.filter((entry) => {
    if (entry.iteration) return false;

    const phaseStart = Date.parse(entry.started_at ?? "");
    const phaseEnd = Date.parse(entry.completed_at ?? entry.started_at ?? "");

    return phaseStart <= attemptEnd && phaseEnd >= attemptStart;
  });
};

test("attempt phase association is complete and correct for generated multi-phase operations", () =>
  hegel.test((tc) => {
    const runID = tc.draw(gs.integers({ minValue: 1, maxValue: 1000 }));
    const firstStart = tc.draw(gs.integers({ minValue: 100, maxValue: 1000 }));
    const firstDuration = tc.draw(gs.integers({ minValue: 20, maxValue: 200 }));
    const gap = tc.draw(gs.integers({ minValue: 10, maxValue: 100 }));
    const secondDuration = tc.draw(gs.integers({ minValue: 20, maxValue: 200 }));
    const explicitIteration = tc.draw(gs.sampledFrom([undefined, 1]));
    const firstEnd = firstStart + firstDuration;
    const secondStart = firstEnd + gap;
    const secondEnd = secondStart + secondDuration;

    const phases = [
      phase(runID + 1, firstStart - 10, firstEnd + 10, explicitIteration),
      phase(runID + 2, firstStart, firstEnd),
      phase(runID + 3, firstStart - 100, firstStart - 50),
      phase(runID + 4, secondStart, secondEnd),
      phase(runID + 5, secondEnd + 50, secondEnd + 100),
    ];

    const item = {
      ...operation("op-phases", phases),
      attempts: [attempt(1, firstStart, firstEnd), attempt(2, secondStart, secondEnd)],
    };

    for (const candidate of item.attempts ?? []) {
      const expected = expectedAttemptPhases(item, candidate);
      const actual = phasesForAttempt(item, candidate);

      expect(actual).toEqual(expected);
      expect(actual.length).toBe(expected.length);
      expect(actual.length).toBeGreaterThan(0);

      for (const linked of actual) {
        expect(actionsJobURL(linked)).toBe(
          `https://github.com/clwsgruk/snapforge/actions/runs/${linked.run.run_id}/job/${linked.run.job_id}`,
        );
      }
    }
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
    const missingArtifact = tc.draw(gs.booleans());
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
        run_id: runID,
        run_attempt: 1,
        artifact_id: missingArtifact ? undefined : artifactID,
        expires_at: new Date(now.getTime() + expiryDelta * 1000).toISOString(),
        redacted,
      };

      const hasController = scenario !== "cross" && scenario !== "missing";
      const eligible = hasController && !missingArtifact && redacted && expiryDelta > 0;

      const expected = eligible
        ? `https://github.com/clwsgruk/snapforge/actions/runs/${runID}/artifacts/${artifactID}`
        : undefined;

      const href = evidenceURL(evidence, operation("op-evidence", phases), now);

      expect(href).toBe(expected);

      for (const valid of href ? [href] : []) {
        expect(new URL(valid).protocol).toBe("https:");
        expect(new URL(valid).host).toBe("github.com");
      }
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

test("generated repository coordinates produce only HTTPS GitHub run links", () =>
  hegel.test((tc) => {
    const owner = tc.draw(gs.text({ maxSize: 24 }));
    const name = tc.draw(gs.text({ maxSize: 24 }));
    const repository = `${owner}/${name}`;
    const runID = tc.draw(gs.integers({ minValue: -2, maxValue: 1000 }));
    const runAttempt = tc.draw(gs.integers({ minValue: -2, maxValue: 3 }));
    const jobID = tc.draw(gs.integers({ minValue: -2, maxValue: 1000 }));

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

    const targetURL = receiptRunURL(targetReceipt);
    const validRepository = repositoryPattern.test(repository);

    expect(runURL !== undefined).toBe(validRepository && runID > 0 && runAttempt > 0);
    expect(jobURL !== undefined).toBe(validRepository && runID > 0 && runAttempt > 0 && jobID > 0);
    expect(targetURL !== undefined).toBe(validRepository && runID > 0 && runAttempt > 0);
    expect(receiptRunURL({ ...targetReceipt, target_run: undefined })).toBeUndefined();

    for (const href of [runURL, jobURL, targetURL].filter((value) => value !== undefined)) {
      const parsed = new URL(href);

      expect(parsed.protocol).toBe("https:");
      expect(parsed.host).toBe("github.com");
    }
  }));

test("receipt URLs require generated repository paths on GitHub HTTPS", () =>
  hegel.test((tc) => {
    const owner = tc.draw(gs.text({ maxSize: 24 }));
    const name = tc.draw(gs.text({ maxSize: 24 }));
    const repository = `${owner}/${name}`;
    const arbitrary = tc.draw(gs.text({ maxSize: 80 }));
    const valid = `https://github.com/${repository}/issues/1`;

    const candidates = [
      arbitrary,
      `javascript:${arbitrary}`,
      `https://evil.example/${repository}`,
      valid,
      `https://github.com/${repository}-evil/x`,
    ];

    for (const url of candidates) {
      const href = receiptURL(receipt(repository, url));
      const expected = repositoryPattern.test(repository) && url === valid;

      expect(href !== undefined).toBe(expected);

      for (const safe of href ? [href] : []) {
        const parsed = new URL(safe);

        expect(parsed.protocol).toBe("https:");
        expect(parsed.host).toBe("github.com");
        expect(parsed.pathname.startsWith(`/${repository}/`)).toBe(true);
      }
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
      ref: "refs/heads/gha",
      run: { repository: controller, workflow: "monitor.yaml", run_id: 42, run_attempt: 2 },
    },
  };

  expect(latestActionsRunURL(pending)).toBe(`https://github.com/${controller}/actions/runs/42/attempts/2`);
});
