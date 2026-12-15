import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import { expandedOperationID } from "@monitor/app/operation-route";

const prefixes = ["/workflows/operations/", "/workflows/runs/", "/audit-log/runs/"];

test("each expanded route decodes exactly the first ID segment once", () =>
  hegel.test((tc) => {
    const id = tc.draw(gs.text());
    const segment = tc.draw(gs.sampledFrom([id, `résumé/💾%${id}`, `%2F${id}`]));
    const encoded = encodeURIComponent(segment);

    for (const prefix of prefixes) {
      expect(expandedOperationID(`${prefix}${encoded}/details`)).toBe(segment || null);
    }
  }));

test("a malformed escape in an otherwise valid operation ID yields no selection", () =>
  hegel.test((tc) => {
    const prefix = tc.draw(gs.sampledFrom(prefixes));
    const start = encodeURIComponent(tc.draw(gs.text()));
    const malformed = tc.draw(gs.sampledFrom(["%", "%b", "%X0", "%80", "%ED%A0%80"]));

    expect(expandedOperationID(`${prefix}${start}${malformed}/details`)).toBeNull();
  }));

test.each(["/workflows/operation/id", "/audit-log/operations/id", "/workflows/runs/%E0%A4%A"])(
  "ignores unsupported or malformed path %s",
  (path) => expect(expandedOperationID(path)).toBeNull(),
);
