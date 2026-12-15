import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import { transcriptEntries } from "./transcript-entries";

test("indented quotes stay with the assistant and notices break tool groups", () =>
  hegel.test(
    (tc) => {
      const notice = tc.draw(gs.sampledFrom(["Retry after 10s", "[remaining events unavailable]", "[truncated]"]));
      const message = `Checking\nAssistant: ${tc.draw(gs.text())}\nTool: read completed\n${notice}\n  done`;
      const tool = "Tool: read completed";
      const record = [`Assistant: ${message.replaceAll("\n", "\n\t")}`, tool, notice, tool, "Assistant: Done"];
      const read = { role: "Tool", text: "read completed", calls: [{ detail: "", patches: [] }] };

      expect(transcriptEntries(record.join("\n"), true, [])).toEqual([
        { role: "Assistant", text: message },
        read,
        { role: "Session", text: notice },
        read,
        { role: "Assistant", text: "Done" },
      ]);
    },
    { testCases: 1000 },
  ));

test("identical tools preserve missing arguments and start a new group when status changes", () =>
  hegel.test(
    (tc) => {
      const calls = tc.draw(gs.arrays(gs.booleans(), { minSize: 1 })).map((known, index) => ({
        detail: known ? `snap/part-${index}.yaml` : "",
        patches: [],
      }));

      const record = calls.map(({ detail }) => `Tool: read completed${detail ? "\n\t" + detail : ""}`);

      record.push("Tool: read failed");

      expect(transcriptEntries(record.join("\n"), true, [])).toEqual([
        { role: "Tool", text: "read completed", calls },
        { role: "Tool", text: "read failed", calls: [{ detail: "", patches: [] }] },
      ]);
    },
    { testCases: 1000 },
  ));

test("diffs bind to absolute tool positions across quoted, unrelated and grouped calls", () =>
  hegel.test(
    (tc) => {
      const edits = tc.draw(gs.arrays(gs.text(), { minSize: 1 }));
      const position = tc.draw(gs.integers({ minValue: 0, maxValue: edits.length - 1 }));
      const paths = edits.map((_, index) => `snap/part-${index}.yaml`);
      const patch = { call: position + 2, file: paths[position], diff: edits[position] };

      const record = [
        "Assistant: Inspect\n\tTool: edit completed",
        "Tool: read completed",
        ...paths.map((path) => `Tool: edit completed\n\t${path}`),
      ];

      expect(transcriptEntries(record.join("\n"), true, [patch])).toEqual([
        { role: "Assistant", text: "Inspect\nTool: edit completed" },
        { role: "Tool", text: "read completed", calls: [{ detail: "", patches: [] }] },
        {
          role: "Tool",
          text: "edit completed",
          calls: paths.map((detail, index) => ({ detail, patches: index === position ? [patch] : [] })),
        },
      ]);
    },
    { testCases: 1000 },
  ));
