import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import { dashboardDetailURL } from "@monitor/views/dashboard/lib/dashboard-detail-url";

test("dashboard detail URLs preserve selections on the dashboard and require an explicit full-screen choice", () =>
  hegel.test(
    (tc) => {
      const origin = "https://dashboard.example";
      const text = tc.draw(gs.text());
      const other = tc.draw(gs.text());
      const card = tc.draw(gs.sampledFrom([null, "", text, `💾/#&operation=other +%2F${text}`]));
      const operation = tc.draw(gs.sampledFrom([undefined, "", other, `&display=full?/#=${other}`]));

      for (const full of [false, true]) {
        const path = dashboardDetailURL(card, operation, full);
        const url = new URL(path, origin);
        const expected: Record<string, string> = {};

        if (card) expected.action = card;

        if (operation) expected.operation = operation;

        if (operation && full) expected.display = "full";

        expect(url.origin + url.pathname + url.hash).toBe(`${origin}/`);
        expect(url.searchParams.size).toBe(Object.keys(expected).length);
        expect(Object.fromEntries(url.searchParams)).toEqual(expected);

        expect(path === "/").toBe(!card && !operation);

        expect(path === dashboardDetailURL(card, operation)).toBe(!full || !operation);
      }
    },
    { testCases: 1000 },
  ));
