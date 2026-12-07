import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { render } from "@testing-library/react";
import { expect, test } from "vitest";

import { SessionTranscript } from "./session-transcript";

test("quoted roles and arbitrary multiline messages keep their speaker and position", () =>
  hegel.test((tc) => {
    const prose = tc.draw(gs.text({ maxSize: 100 }));
    const role = tc.draw(gs.sampledFrom(["Assistant: ", "Tool: ", "Retry after ", "[remaining events unavailable]"]));
    const count = tc.draw(gs.integers({ minValue: 1, maxValue: 12 }));
    const message = `Checking\n${role}${prose}\n  done`;
    const tool = "Tool: read completed";

    const record = [
      `Assistant: ${message.replaceAll("\n", "\n\t")}`,
      ...Array<string>(count).fill(tool),
      "Assistant: Done",
      tool,
    ];

    const view = render(<SessionTranscript text={record.join("\n")} indented />);

    try {
      const turns = view.getAllByRole("listitem");

      expect(turns).toHaveLength(4);
      expect(turns[0]?.querySelector(".session-message")?.textContent).toBe(message);
      expect(turns[1]?.textContent).toBe(count === 1 ? "Toolread completed" : `Toolread completed × ${count}`);
      expect(turns[2]?.textContent).toBe("AssistantDone");
      expect(turns[3]?.textContent).toBe("Toolread completed");
    } finally {
      view.unmount();
    }
  }));

test("a tool group preserves each call and the position of missing details", () =>
  hegel.test((tc) => {
    const count = tc.draw(gs.integers({ minValue: 2, maxValue: 18 }));
    const missing = tc.draw(gs.integers({ minValue: 0, maxValue: count - 1 }));
    const paths = Array.from({ length: count }, (_, index) => `snap/part-${index}.yaml`);
    const calls = paths.map((path, index) => `Tool: read completed${index === missing ? "" : `\n\t${path}`}`);
    const record = ["Assistant: Inspecting", ...calls, "Assistant: Finished"].join("\n");
    const view = render(<SessionTranscript text={record} indented />);

    try {
      const rows = view.container.querySelectorAll(".session-transcript > li");

      expect(rows).toHaveLength(3);
      expect(rows[0]?.textContent).toBe("AssistantInspecting");
      expect(rows[2]?.textContent).toBe("AssistantFinished");
      expect(rows[1]?.querySelector("summary")?.textContent).toBe(`read completed × ${count}`);
      expect(Array.from(rows[1].querySelectorAll("code"), (item) => item.textContent)).toEqual(
        paths.map((path, index) => (index === missing ? "Details unavailable" : path)),
      );
    } finally {
      view.unmount();
    }
  }));
