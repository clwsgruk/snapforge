import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { RepairEvidence } from "@monitor/views/workflows/repair-evidence";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("fetches durable evidence only when opened and treats markup as text", async () => {
  const text = '<script>alert("example")</script>';
  const fetchEvidence = vi.fn<typeof fetch>(async () => new Response(text));

  const operation: SnapshotOperation = {
    id: "op-repair-test",
    kind: "repair",
    label: "Validated",
    status: "succeeded",
    created_at: "",
    updated_at: "",
    phases: [],
    operator_retry_allowed: false,
    public_evidence: [
      {
        event_id: "validation",
        member: "public/agent.log",
        ref: { name: "agent.log", kind: "log", iteration: 1, size: text.length, digest: "sha256:example" },
      },
    ],
  };

  vi.stubGlobal("fetch", fetchEvidence);

  const { container } = render(<RepairEvidence operation={operation} revision={"a".repeat(40)} />);
  const details = container.querySelector("details");

  expect(details).not.toBeNull();
  expect(fetchEvidence).not.toHaveBeenCalled();

  if (!details) return;

  details.open = true;
  fireEvent(details, new Event("toggle"));
  await screen.findByText(text);

  expect(fetchEvidence).toHaveBeenCalledWith(
    `/api/v1/evidence/op-repair-test/sha256%3Aexample?revision=${"a".repeat(40)}`,
  );
  expect(container.querySelector("script")).toBeNull();
});
