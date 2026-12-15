import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { afterEach, expect, test, vi } from "vitest";

import type { ActionEvent, ActionEventPage } from "@monitor/lib/dashboard-types";
import type { JsonValue } from "@monitor/lib/json";
import { actionEventsURL, getActionEvents } from "@monitor/views/audit-log/lib/get-action-events";

const event: ActionEvent = {
  id: "evt-scan",
  execution_id: "op-scan",
  action: "requested-scan",
  occurred_at: "2026-09-04T12:00:00Z",
  actor_type: "operator",
  actor_identity: "alex",
};

const page: ActionEventPage = {
  events: [event],
  page: 1,
  page_size: 25,
  has_next: false,
  has_previous: false,
  facets: { actions: [event.action], actors: [event.actor_identity], repositories: [] },
};

afterEach(() => vi.unstubAllGlobals());

const read = (payload: JsonValue): Promise<ActionEventPage> => {
  vi.stubGlobal("fetch", async () => Response.json(payload));

  return getActionEvents("/api/v1/action-events", new AbortController().signal);
};

test("preserves both actor types, distinct identities and optional recorded effects", () =>
  hegel.testAsync(async (tc) => {
    const id = tc.draw(gs.text({ minSize: 1 }));
    const execution_id = tc.draw(gs.text({ minSize: 1 }));
    const actor_type = tc.draw(gs.sampledFrom(["operator", "snapforge"]));
    const external_url = tc.draw(gs.oneOf(gs.text(), gs.just(undefined)));
    const payload = { ...page, events: [{ ...event, id, execution_id, actor_type, external_url }] };

    await expect(read(payload)).resolves.toEqual(payload);
  }));

test("rejects a malformed event among valid events", () =>
  hegel.testAsync(async (tc) => {
    const field = tc.draw(
      gs.sampledFrom([
        "id",
        "execution_id",
        "action",
        "actor_identity",
        "actor_type",
        "occurred_at",
        "repository",
        "external_url",
        "external_label",
      ]),
    );

    const invalid = tc.draw(gs.oneOf<JsonValue>(gs.integers(), gs.sampledFrom<JsonValue>([null, false, [], {}])));
    const row = tc.draw(gs.sampledFrom([null, { ...event, [field]: invalid }]));

    await expect(read({ ...page, events: [event, row] })).rejects.toThrow(/invalid/);
  }));

test.each(["repositories", "actors", "actions"])("rejects a non-string %s facet", async (field) => {
  await expect(read({ ...page, facets: { ...page.facets, [field]: [null] } })).rejects.toThrow(/invalid/);
});

test("the audit URL preserves filters, page and pinned revision once, including the full UTC day", () =>
  hegel.test((tc) => {
    const actor = tc.draw(gs.text());
    const revision = tc.draw(gs.sampledFrom([null, "a".repeat(40)]));
    const day = tc.draw(gs.integers({ minValue: 1, maxValue: 31 }));
    const date = `2026-12-${String(day).padStart(2, "0")}`;
    const index = tc.draw(gs.integers({ minValue: 1, maxValue: 100 }));
    const filters = { repository: "org/project", actor, action: "", actor_type: "operator", from: date, to: date };
    const url = new URL(actionEventsURL(filters, index, revision), "https://example.org");

    const expected = new URLSearchParams({
      page: String(index),
      page_size: "25",
      repository: "org/project",
      actor_type: "operator",
      from: date + "T00:00:00Z",
      to: date + "T23:59:59.999999999Z",
    });

    if (actor) expected.set("actor", actor);

    if (revision) expected.set("revision", revision);

    expect(url.pathname).toBe("/api/v1/action-events");
    expect(Object.fromEntries(url.searchParams)).toEqual(Object.fromEntries(expected));
    expect(url.searchParams.size).toBe(expected.size);
  }));
