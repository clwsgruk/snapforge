import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { afterEach, expect, test, vi } from "vitest";

import type { JsonObject } from "@monitor/lib/json";

import { type Session, type SessionPatch, readSession } from "./session-record";

afterEach(() => vi.unstubAllGlobals());

const purposes = [
  { kind: "classify", validated_for: "classify", status: "completed" },
  { kind: "repair", validated_for: "remediate", status: "completed" },
  { kind: "repair", validated_for: "remediate", status: "no-change" },
] as const;

type SessionSample = {
  kind: "classify" | "repair";
  record: Session & { patches: SessionPatch[] };
};

function sessionRecord(tc: hegel.TestCase): SessionSample {
  const { kind, validated_for, status } = tc.draw(gs.sampledFrom(purposes));
  const cost_usd = tc.draw(gs.oneOf<number | null>(gs.none(), gs.floats({ minValue: 0, allowInfinity: false })));
  const patch = { call: tc.draw(gs.integers({ minValue: 1 })), file: tc.draw(gs.text()), diff: tc.draw(gs.text()) };

  const record = {
    model: tc.draw(gs.text()),
    cost_usd,
    status,
    result: tc.draw(gs.text()),
    transcript: tc.draw(gs.text()),
    transcript_format: "indented-v1",
    patches: [patch],
    validated_for,
    answer: { status, summary: tc.draw(gs.text()) },
  };

  return { kind, record };
}

const read = (kind: "classify" | "repair", record: JsonObject): Promise<Session> => {
  vi.stubGlobal("fetch", async () => Response.json(record));

  return readSession("/session.json", new AbortController().signal, kind);
};

test("preserves public answers, validated withheld answers and unvalidated legacy records distinctly", () =>
  hegel.testAsync(
    async (tc) => {
      const { kind, record } = sessionRecord(tc);
      const { answer: _answer, ...withheld } = record;
      const { model, cost_usd, status, result, transcript } = record;
      const legacy = { model, cost_usd, status, result, transcript };

      for (const valid of [record, withheld, legacy]) {
        expect(await read(kind, valid)).toStrictEqual(valid);
      }
    },
    { testCases: 1000 },
  ));

test("rejects a session when a single field breaks the evidence contract", () =>
  hegel.testAsync(
    async (tc) => {
      const { kind, record } = sessionRecord(tc);
      const call = tc.draw(gs.sampledFrom([0, -1, 0.5, Number.MAX_SAFE_INTEGER + 1]));

      const change = tc.draw(
        gs.sampledFrom([
          { validated_for: kind === "classify" ? "remediate" : "classify" },
          { validated_for: undefined },
          { status: "failed", answer: { status: "failed" } },
          { answer: { status: "different" } },
          { transcript_format: undefined },
          { transcript_format: "indented-v2", patches: undefined },
          { patches: [{ ...record.patches[0], call }] },
          { transcript: null },
          { cost_usd: tc.draw(gs.floats({ maxValueExclusive: 0, allowInfinity: false })) },
        ]),
      );

      await expect(read(kind, { ...record, ...change })).rejects.toThrow("Invalid session record");
    },
    { testCases: 1000 },
  ));

test("a classification cannot validate the repair-only no-change outcome", async () => {
  await expect(
    read("classify", {
      model: "agent",
      cost_usd: null,
      transcript: "",
      result: "",
      status: "no-change",
      validated_for: "classify",
    }),
  ).rejects.toThrow("Invalid session record");
});
