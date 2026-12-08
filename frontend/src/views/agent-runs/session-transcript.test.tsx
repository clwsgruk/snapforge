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

    const view = render(
      <SessionTranscript
        session={{ transcript: record.join("\n"), transcript_format: "indented-v1", result: "", status: "completed" }}
      />,
    );

    try {
      const turns = view.container.querySelectorAll(".session-transcript > li");

      expect(turns).toHaveLength(4);
      expect(turns[0]?.querySelector(".session-message")?.textContent).toBe(message);
      expect(turns[1]?.querySelector("strong")?.textContent).toBe("Read file");
      expect(turns[1]?.querySelectorAll("ol > li")).toHaveLength(count === 1 ? 0 : count);
      expect(turns[2]?.textContent).toBe("AssistantDone");
      expect(turns[3]?.querySelector(".transcript-status")?.textContent).toBe("completed");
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

    const view = render(
      <SessionTranscript
        session={{ transcript: record, transcript_format: "indented-v1", result: "", status: "completed" }}
      />,
    );

    try {
      const rows = view.container.querySelectorAll(".session-transcript > li");

      expect(rows).toHaveLength(3);
      expect(rows[0]?.textContent).toBe("AssistantInspecting");
      expect(rows[2]?.textContent).toBe("AssistantFinished");
      expect(rows[1]?.querySelector(".transcript-count")?.textContent).toBe(`${count} calls`);
      expect(Array.from(rows[1].querySelectorAll("ol li"), (item) => item.textContent)).toEqual(
        paths.map((path, index) => (index === missing ? "Arguments unavailable in this record." : path)),
      );
    } finally {
      view.unmount();
    }
  }));

test("tool-only historical records distinguish a stored result from assistant speech", () => {
  const view = render(
    <SessionTranscript
      session={{
        transcript: "Tool: shell completed\nAssistant: \n\t\nTool: write completed",
        transcript_format: "indented-v1",
        status: "completed",
        result: "Installed the corrected entry.",
      }}
    />,
  );

  try {
    expect(view.getByText("No assistant message was recorded in this transcript.")).toBeVisible();
    expect(view.queryByText("Assistant", { exact: true })).toBeNull();
    expect(view.getByText("Recorded result")).toBeVisible();
    expect(view.getByText("Installed the corrected entry.")).toBeVisible();
  } finally {
    view.unmount();
  }
});

test("each diff stays with its recorded tool occurrence across grouped and quoted calls", () =>
  hegel.test((tc) => {
    const position = tc.draw(gs.integers({ minValue: 1, maxValue: 12 }));
    const calls = Array.from({ length: 12 }, (_, i) => `Tool: edit completed\n\tsnap/part-${i + 1}.yaml`);
    const file = `snap/part-${position}.yaml`;
    const diff = "@@ -1 +1 @@\n-old\n+new\n";

    const view = render(
      <SessionTranscript
        session={{
          transcript: ["Assistant: Inspect\n\tTool: edit completed", ...calls].join("\n"),
          transcript_format: "indented-v1",
          status: "completed",
          result: "",
          patches: [{ call: position, file, diff }],
        }}
      />,
    );

    try {
      const items = view.container.querySelectorAll(".session-tool ol > li");

      expect(items).toHaveLength(12);
      expect(items[position - 1]?.querySelector("summary")?.textContent).toContain(file);
      expect(items[position - 1]?.querySelector("pre")?.textContent).toBe(diff);
      expect(view.container.querySelectorAll(".transcript-diff")).toHaveLength(1);
    } finally {
      view.unmount();
    }
  }));

test("unrelated assistant JSON leaves the separately recorded answer visible", () => {
  const view = render(
    <SessionTranscript
      session={{
        transcript: "Assistant: {}",
        status: "completed",
        result: "Completed.",
        answer: { status: "completed", summary: "Updated the entry." },
      }}
    />,
  );

  try {
    expect(view.getByText("Recorded result")).toBeVisible();
    expect(view.getByText("Updated the entry.")).toBeVisible();
    view.rerender(
      <SessionTranscript
        session={{
          transcript: 'Assistant: {"summary":"Updated the entry.","status":"completed"}',
          status: "completed",
          result: "Completed.",
          answer: { status: "completed", summary: "Updated the entry." },
        }}
      />,
    );
    expect(view.queryByText("Recorded result")).toBeNull();
  } finally {
    view.unmount();
  }
});
