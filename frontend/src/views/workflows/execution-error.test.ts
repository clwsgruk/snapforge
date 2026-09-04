import { expect, test } from "vitest";

import { conciseExecutionError } from "@monitor/views/workflows/execution-error";

test("explains a stale GitHub rerun without DBOS details or repeated causes", () => {
  const error =
    "DBOS Error MaxStepRetriesExceeded: Step rerun-failed-jobs has exceeded its maximum of 2 retries: " +
    "workflow run is no longer the observed failed attempt: attempt=1 status=completed conclusion=cancelled\n" +
    "workflow run is no longer the observed failed attempt: attempt=1 status=completed conclusion=cancelled";

  expect(conciseExecutionError(error)).toBe(
    "Snapforge tried to request a GitHub rerun 3 times, but the workflow was already cancelled. No GitHub rerun was started.",
  );
});

test("explains a missing fork and removes the DBOS error wrapper", () => {
  expect(
    conciseExecutionError(
      "DBOS Error MaxStepRetriesExceeded: Step stage-remediation-1 has exceeded its maximum of 2 retries: " +
        "authenticated GitHub actor did not create expected fork clwsgruk/code",
    ),
  ).toBe(
    "Stage remediation 1 failed after 2 attempts. The authenticated GitHub account could not create the expected fork.",
  );
});
