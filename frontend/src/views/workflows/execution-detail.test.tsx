import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test } from "vitest";

import { ExecutionDetailView } from "@monitor/views/workflows/execution-detail";

const DetailJourney = (): React.JSX.Element => {
  const [open, setOpen] = useState(false);

  return (
    <>
      <button onClick={() => setOpen(true)}>Inspect run</button>
      {open && (
        <ExecutionDetailView
          actions={[]}
          busy={false}
          classifications={[]}
          detail={null}
          error={null}
          executions={[]}
          expanded={false}
          findings={[]}
          onCancel={() => {}}
          onClose={() => setOpen(false)}
          onRerun={() => {}}
          onRetryRemediation={() => {}}
          returnID="parent"
          selectedID="child"
          executionHref={(id, expanded) => (expanded ? `/audit-log/runs/${id}` : `/audit-log?execution=${id}`)}
        />
      )}
    </>
  );
};

afterEach(cleanup);

test("focuses the non-modal fly-out and restores its opener on close", () => {
  render(<DetailJourney />);

  const opener = screen.getByRole("button", { name: "Inspect run" });

  opener.focus();
  fireEvent.click(opener);
  expect(screen.getByRole("heading", { name: "Execution details" })).toHaveFocus();
  expect(screen.getByRole("dialog")).not.toHaveAttribute("aria-modal", "true");
  expect(screen.getByRole("link", { name: "Expand run" })).toHaveAttribute(
    "href",
    "/audit-log/runs/child?return=parent",
  );
  fireEvent.click(screen.getByRole("button", { name: "Close execution details" }));
  expect(opener).toHaveFocus();
});
