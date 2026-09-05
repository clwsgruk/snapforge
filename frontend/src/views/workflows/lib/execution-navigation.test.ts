import { expect, test } from "vitest";

import { withReturnContext } from "@monitor/views/workflows/lib/execution-navigation";

test.each([
  ["/audit-log/runs/child", "/audit-log/runs/child?return=parent%3Aone"],
  ["/workflows?view=all&execution=child", "/workflows?view=all&execution=child&return=parent%3Aone"],
  ["/audit-log/runs/child?repository=a%2Fb#steps", "/audit-log/runs/child?repository=a%2Fb&return=parent%3Aone#steps"],
  ["/audit-log?execution=child&return=old", "/audit-log?execution=child&return=parent%3Aone"],
])("preserves route and query context for %s", (href, expected) => {
  expect(withReturnContext(href, "parent:one")).toBe(expected);
});
