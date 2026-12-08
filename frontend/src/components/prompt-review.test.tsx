import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { fireEvent, render } from "@testing-library/react";
import { expect, test } from "vitest";

import { PromptReview } from "./prompt-review";

test("task fields preserve recorded text and highlight only complete selected regions", () =>
  hegel.test((tc) => {
    const prose = tc.draw(gs.text({ maxSize: 80 }));
    const marker = tc.draw(gs.sampledFrom(["\nTASK JSON:\n", "\n\nRESULT JSON SCHEMA:\n", '<b>"quoted"</b>']));
    const shared = "Review the supplied job.";
    const schema = { type: "object" };
    const task = { repository: "example/project", context: [prose, marker], flags: { context: "outside" } };
    const raw = " " + JSON.stringify(task) + "\n ";

    const view = render(
      <PromptReview text={shared + "\n\nRESULT JSON SCHEMA:\n" + JSON.stringify(schema) + "\nTASK JSON:\n" + raw} />,
    );

    try {
      const code = view.getByLabelText("Task JSON");

      expect(code.textContent).toBe(JSON.stringify(task, null, 2));
      expect(Array.from(code.querySelectorAll(".json-line--focus"), (el) => el.textContent).join("")).toBe(
        JSON.stringify({ context: task.context }, null, 2).slice(2, -2) + ",\n",
      );
      expect(view.container.querySelector("details pre")?.textContent).toBe(shared);
      expect(view.getByLabelText("JSON Schema").textContent).toBe(JSON.stringify(schema, null, 2));
      fireEvent.click(view.getByRole("button", { name: "Original JSON" }));
      expect(view.container.querySelector(".review-json pre")?.textContent).toBe(raw);
    } finally {
      view.unmount();
    }
  }));

test.each(["historical plain text", "shared\nTASK JSON:\n[1]", "shared\nTASK JSON:\n{truncated"])(
  "keeps unstructured evidence verbatim",
  (text) => {
    const view = render(<PromptReview text={text} />);

    try {
      expect(view.container.textContent).toBe(text);
    } finally {
      view.unmount();
    }
  },
);
