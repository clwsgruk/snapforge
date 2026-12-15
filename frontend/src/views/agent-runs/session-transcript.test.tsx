import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { SessionTranscript } from "./session-transcript";

afterEach(cleanup);

test("discloses the recorded diff and identifies edits with no published patch", () => {
  const file = "snap/snapcraft.yaml";
  const diff = "@@ -1 +1 @@\n-old\n+new\n";

  render(
    <SessionTranscript
      session={{
        transcript: "Tool: edit completed\nTool: edit completed\n\tsnap/snapcraft.yaml",
        transcript_format: "indented-v1",
        status: "completed",
        result: "",
        patches: [{ call: 2, file, diff }],
      }}
    />,
  );

  fireEvent.click(screen.getByText("2 calls"));
  expect(screen.getByText("No diff in the published record.")).toBeVisible();
  fireEvent.click(screen.getByText("View diff"));
  expect(screen.getByLabelText(`Diff for ${file}`)).toBeVisible();
});

test("tool-only historical records distinguish a stored result from assistant speech", () => {
  render(
    <SessionTranscript
      session={{
        transcript: "Tool: shell completed\nAssistant: \n\t\nTool: write completed",
        transcript_format: "indented-v1",
        status: "completed",
        result: "Installed the corrected entry.",
      }}
    />,
  );

  expect(screen.getByText("No assistant message was recorded in this transcript.")).toBeVisible();
  expect(screen.queryByText("Assistant", { exact: true })).toBeNull();
  expect(screen.getByText("Recorded result")).toBeVisible();
  expect(screen.getByText("Installed the corrected entry.")).toBeVisible();
});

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
});
