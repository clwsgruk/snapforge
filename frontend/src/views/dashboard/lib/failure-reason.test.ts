import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import type { ClassificationRevision, Finding, WorkflowRun } from "@monitor/lib/dashboard-types";
import { emptyDashboard } from "@monitor/test-dashboard";
import { failureReason } from "@monitor/views/dashboard/lib/failure-reason";

const repo = "snapcrafters/example";
const run: WorkflowRun = { repo, id: 1, name: "Build", role: "build", conclusion: "timed_out" };
const base = `https://github.com/${repo}/actions/runs/1`;

const finding: Finding = {
  id: "finding",
  repository: repo,
  kind: "failed-run",
  status: "open",
  summary: "Failed to compile.",
  source_url: base,
  first_seen_at: "",
  last_seen_at: "",
};

const revision: ClassificationRevision = {
  id: "classifier",
  repository: repo,
  finding_id: "finding",
  revision: 0,
  classifier_id: "build",
  disposition: "blocked",
  confidence: 1,
  authoritative: true,
  summary: "Current diagnosis.",
  evidence: [],
  created_at: "2026-12-02T17:00:01Z",
};

test("matches only the displayed failed attempt regardless of other findings or the order they arrive", () =>
  hegel.test(
    (tc) => {
      const attempt = tc.draw(gs.integers({ minValue: 2, maxValue: Number.MAX_SAFE_INTEGER }));
      const id = tc.draw(gs.integers({ minValue: 1, maxValue: Number.MAX_SAFE_INTEGER }));
      const root = `https://github.com/${repo}/actions/runs/${id}`;
      const exact = `${root}/attempts/${attempt}`;

      const findings: Finding[] = [
        { ...finding, summary: "Previous attempt.", source_url: `${root}/attempts/${attempt - 1}` },
        { ...finding, summary: "Base link.", source_url: root },
        { ...finding, summary: "Different repo.", source_url: exact, repository: "another/repo" },
        { ...finding, summary: "Resolved.", source_url: exact, status: "resolved" },
        { ...finding, summary: "Another kind.", source_url: exact, kind: "testing-issue" },
      ];

      const observed = tc.draw(gs.booleans());

      if (observed) findings.push({ ...finding, source_url: exact });

      if (tc.draw(gs.booleans())) findings.reverse();

      const row = { ...run, id, run_attempt: attempt, html_url: tc.draw(gs.sampledFrom([root, exact, undefined])) };

      const classification_history = [
        { ...revision, source_url: `${root}/attempts/${attempt - 1}` },
        { ...revision, source_url: root },
      ];

      expect(failureReason({ ...emptyDashboard, findings, classification_history }, row)).toBe(
        observed ? finding.summary : "The run exceeded its GitHub Actions time limit.",
      );
    },
    { testCases: 1000 },
  ));

test("uses the highest classification revision and breaks revision ties by timestamp", () =>
  hegel.test(
    (tc) => {
      const rev = tc.draw(gs.integers({ minValue: 1, maxValue: Number.MAX_SAFE_INTEGER - 1 }));

      const history = [
        { ...revision, revision: rev, summary: "Older assessment.", created_at: "2026-12-02T17:00:00Z" },
        { ...revision, revision: rev - 1, summary: "Lower revision.", created_at: "2026-12-03T17:00:00Z" },
        { ...revision, revision: rev + 1, summary: "Later attempt.", source_url: base + "/attempts/2" },
        { ...revision, revision: rev + 1, summary: "Unrelated.", repository: "another/repo" },
        { ...revision, revision: rev + 1, summary: "Unrelated.", finding_id: "another-finding" },
      ];

      const summary = tc.draw(gs.sampledFrom(["Current diagnosis.", "", "   "]));

      history.splice(tc.draw(gs.integers({ minValue: 0, maxValue: history.length })), 0, {
        ...revision,
        revision: rev,
        source_url: tc.draw(gs.sampledFrom([base, base + "/attempts/1", undefined])),
        summary,
      });

      if (tc.draw(gs.booleans())) history.reverse();

      expect(
        failureReason(
          { ...emptyDashboard, findings: [finding], classification_history: history },
          { ...run, run_attempt: 1, html_url: base + "/attempts/1" },
        ),
      ).toBe(summary.trim() || finding.summary);
    },
    { testCases: 1000 },
  ));
