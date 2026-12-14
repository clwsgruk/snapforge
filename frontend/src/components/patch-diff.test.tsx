import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { PatchDiff } from "./patch-diff";

afterEach(cleanup);

test("highlighting preserves every character of the published patch as inert text", () => {
  const { container, rerender } = render(<PatchDiff text="" label="Patch" />);

  return hegel.test(
    (tc) => {
      const payload = tc.draw(gs.text());

      const marker = tc.draw(
        gs.sampledFrom(["", "\t", "\r\n\r\n", "\n-", "\n+", "\n@@", "<script>alert(1)</script>", "&lt;", "\0"]),
      );

      const text = payload + marker + tc.draw(gs.text());

      rerender(<PatchDiff text={text} label="Patch" />);
      expect(container.querySelector("pre > code")?.textContent).toBe(text);
      expect(container.querySelector("code :not(span)")).toBeNull();
    },
    { testCases: 1000 },
  );
});

test("the outer hunk determines the colour of nested patches until the next file", () => {
  const { container, rerender } = render(<PatchDiff text="" label="Patch" />);

  return hegel.test(
    (tc) => {
      const count = tc.draw(gs.integers({ minValue: 1, maxValue: 25 }));
      const added = tc.draw(gs.booleans());
      const context = tc.draw(gs.booleans());

      const inside = tc.draw(
        gs.sampledFrom(["-- old", "++ new", "--- a/file", "+++ b/file", "@@ -1 +1 @@", "diff --git a b"]),
      );

      const changes = ((added ? "+" : "-") + inside + "\n").repeat(count);
      const common = Number(context);
      const oldRange = common + (added ? 0 : count);
      const newRange = common + (added ? count : 0);
      const hunk = `@@ -1,${oldRange} +1,${newRange} @@\n`.replaceAll(",1 ", " ");
      const paths = "--- a/next\n+++ b/next\n";

      const text =
        "@@bogus\n" + hunk + (context ? " unchanged\n" : "") + changes + "\\ No newline at end of file\n" + paths;

      rerender(<PatchDiff text={text} label="Patch" />);
      expect(container.querySelector(".diff-hunk")?.textContent).toBe(hunk);
      expect(container.querySelector(added ? ".diff-add" : ".diff-remove")?.textContent).toBe(changes);
      expect(container.querySelector(".diff-path")?.textContent).toBe(paths);
    },
    { testCases: 1000 },
  );
});

test("a large contiguous addition shares a single highlight", () => {
  const text = "+added\n".repeat(200_000);
  const { container } = render(<PatchDiff text={text} label="Large patch" />);

  expect(container.querySelector(".diff-add")?.textContent).toBe(text);
});
