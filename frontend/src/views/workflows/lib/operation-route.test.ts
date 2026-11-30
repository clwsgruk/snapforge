import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import { expandedOperationID } from "@monitor/views/workflows/lib/operation-route";

test("expanded operation routes round-trip generated IDs and never throw on arbitrary paths", () =>
  hegel.test((tc) => {
    const id = tc.draw(gs.text({ maxSize: 80 }));
    const arbitraryPath = tc.draw(gs.text({ maxSize: 100 }));
    const encoded = encodeURIComponent(id);

    for (const prefix of ["/workflows/operations/", "/workflows/runs/"]) {
      expect(expandedOperationID(`${prefix}${encoded}/details`)).toBe(id || null);
    }

    expect(() => expandedOperationID(arbitraryPath)).not.toThrow();
    expect(expandedOperationID("/workflows/operations/%E0%A4%A")).toBeNull();
  }));
