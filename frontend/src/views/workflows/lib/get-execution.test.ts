import { afterEach, expect, test, vi } from "vitest";

import { getExecution } from "@monitor/views/workflows/lib/get-execution";

const detail = {
  id: "run",
  kind: "repository-scan",
  repository: "snapcrafters/example",
  status: "running",
  attempts: 1,
  created_at: "2026-09-05T00:00:00Z",
  updated_at: "2026-09-05T00:00:00Z",
  workflow_name: "maintenance.repository-scan",
  steps: [{ id: 1, name: "collect-repository" }],
};

afterEach(() => vi.unstubAllGlobals());

test("accepts typed execution steps including arbitrary JSON output", async () => {
  const expected = { ...detail, steps: [{ ...detail.steps[0], output: { nested: [null, true, 1] } }] };

  vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify(expected))));
  await expect(getExecution("run")).resolves.toEqual(expected);
});

test.each([
  { steps: [null] },
  { steps: [{ id: 1, name: 5 }] },
  { steps: [{ id: "1", name: "step" }] },
  { steps: [{ id: 1, name: "step", child_execution_id: {} }] },
  { steps: [{ id: 1, name: "step", error: 42 }] },
  { steps: [{ id: 1, name: "step", completed_at: false }] },
  { artifacts: [null] },
  { related_artifacts: {} },
  { github_run: {} },
  { remediations: {} },
  { remediations: [{ execution: {}, attempts: [] }] },
  {
    remediations: [
      { execution: detail, attempts: [{ number: 1, status: "passed", artifacts: [], validation: [null] }] },
    ],
  },
  { status: "invented" },
])("rejects malformed nested execution data: %j", async (invalid) => {
  vi.stubGlobal(
    "fetch",
    vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify({ ...detail, ...invalid }))),
  );
  await expect(getExecution("run")).rejects.toThrow("Execution response was invalid.");
});
