import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { afterEach, expect, test, vi } from "vitest";

import { submitAction, type ActionRequest } from "./submit-action";

afterEach(() => vi.unstubAllGlobals());

test("only accepts acknowledgements for exactly the submitted request, action and subject", () =>
  hegel.testAsync(async (tc) => {
    const id = tc.draw(gs.fromRegex("[a-z0-9-]+"));

    const request: ActionRequest = tc.draw(gs.booleans())
      ? { request_id: `req-${id}`, action: "scan-now" }
      : { request_id: `req-${id}`, action: "approve", subject_id: `action-${id}` };

    const acknowledgement = { ...request, state: "submitted", submitted_at: "2026-12-15T11:00:00Z" };
    const field = tc.draw(gs.sampledFrom(["action", "request_id", "subject_id", "state", "submitted_at"]));
    const changed = field === "submitted_at" ? null : `other-${id}`;

    const read = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(Response.json(acknowledgement))
      .mockResolvedValueOnce(Response.json({ ...acknowledgement, [field]: changed }));

    vi.stubGlobal("fetch", read);
    await expect(submitAction(request, "token")).resolves.toBeUndefined();

    const mismatch = submitAction(request, "token");

    await expect(mismatch).rejects.toThrow("Action submission response was invalid.");
  }));
