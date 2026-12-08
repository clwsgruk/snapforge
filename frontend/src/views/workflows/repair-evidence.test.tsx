import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { RepairEvidence } from "@monitor/views/workflows/repair-evidence";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test.each(["repair", "classify"] as const)(
  "fetches %s evidence only when opened and treats markup as text",
  async (kind) => {
    const text = '<script>alert("example")</script>';

    const fetchEvidence = vi
      .fn<typeof fetch>(async () => new Response(text))
      .mockResolvedValueOnce(new Response(null, { status: 503 }));

    const isJob = kind === "classify";
    const name = isJob ? "job-42-prompt.txt" : "round-1-agent.log";

    const operation: SnapshotOperation = {
      id: `op-${kind}-test`,
      kind,
      label: "Validated",
      status: "succeeded",
      created_at: "",
      updated_at: "",
      phases: [],
      operator_retry_allowed: false,
      public_evidence: [
        {
          event_id: "validation",
          member: `public/${name}`,
          ref: {
            name,
            kind: isJob ? "prompt" : "log",
            iteration: isJob ? 0 : 1,
            size: text.length,
            digest: "sha256:example",
          },
        },
      ],
    };

    vi.stubGlobal("fetch", fetchEvidence);

    const { container } = render(<RepairEvidence operation={operation} revision={"a".repeat(40)} />);

    expect(
      screen.getByRole("heading", { name: isJob ? "Classification prompts and logs" : "Repair patches and logs" }),
    ).toBeVisible();

    const details = container.querySelector("details");

    expect(details).not.toBeNull();
    expect(fetchEvidence).not.toHaveBeenCalled();

    if (!details) return;

    details.open = true;
    fireEvent(details, new Event("toggle"));
    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
    await screen.findByText(text);

    details.open = false;
    fireEvent(details, new Event("toggle"));
    details.open = true;
    fireEvent(details, new Event("toggle"));
    expect(fetchEvidence).toHaveBeenCalledTimes(2);

    expect(fetchEvidence).toHaveBeenCalledWith(
      `/api/v1/evidence/op-${kind}-test/sha256%3Aexample?revision=${"a".repeat(40)}`,
      { signal: expect.any(AbortSignal) },
    );
    expect(container.querySelector("script")).toBeNull();
  },
);
