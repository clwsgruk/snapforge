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
