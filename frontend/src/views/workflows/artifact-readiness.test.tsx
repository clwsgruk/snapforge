import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import type { ActionItem, ExecutionArtifact } from "@monitor/lib/dashboard-types";
import { ArtifactReadiness } from "@monitor/views/workflows/artifact-readiness";

afterEach(cleanup);

const patch: ExecutionArtifact = {
  id: "patch-1",
  kind: "patch",
  label: "Patch",
  size: 100,
  created_at: "2026-09-04T11:00:00Z",
  url: "/patch",
};

test("links a staged patch to its pending dashboard approval", () => {
  const approval: ActionItem = {
    id: "approve:proposal-1",
    kind: "remediation-approval",
    repository: "snapcrafters/example",
    execution_id: "remediation-1",
    title: "Approve pull request",
    summary: "Validated and staged.",
    state: "pending",
    binding_hash: "binding",
    nonce: "nonce",
    created_at: "2026-09-04T11:00:00Z",
  };

  render(
    <ArtifactReadiness
      actions={[approval]}
      artifacts={[patch]}
      execution={{ id: "remediation-1", status: "running" }}
    />,
  );

  expect(screen.getByText("Ready for your approval")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Review and decide on the Dashboard" })).toHaveAttribute(
    "href",
    "/?action=approve%3Aproposal-1",
  );
});

test("marks a patch from failed snap validation as diagnostic only", () => {
  render(
    <ArtifactReadiness
      actions={[]}
      artifacts={[patch]}
      execution={{ id: "remediation-1", status: "failed", error: "snap build exited with status 1" }}
    />,
  );

  expect(screen.getByText("Patch is not ready for approval")).toBeTruthy();
  expect(screen.getByText(/It was not staged/)).toBeTruthy();
  expect(screen.queryByRole("link")).toBeNull();
});
