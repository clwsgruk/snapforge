import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { StatusBar } from "@monitor/components/status-bar";

afterEach(cleanup);

test("shows the deployed revision and latest dashboard refresh time", () => {
  const view = render(<StatusBar lastUpdatedAt={Date.UTC(2026, 8, 5, 10, 15, 30)} version="1234567890abcdef" />);

  expect(view.getByText("Version: 1234567890ab")).toHaveAttribute("title", "1234567890abcdef");
  expect(view.getByText("Browser refresh:")).toHaveTextContent("10:15:30 UTC");
});

test("keeps observation, generation and browser refresh times separate", () => {
  const view = render(
    <StatusBar
      generatedAt="2026-11-30T12:05:00Z"
      lastUpdatedAt={Date.UTC(2026, 10, 30, 12, 6, 30)}
      observedAt="2026-11-30T11:22:31Z"
      version="revision"
    />,
  );

  expect(view.getByText("Observation:")).toHaveTextContent("2026-11-30T11:22:31Z");
  expect(view.getByText("Snapshot generated:")).toHaveTextContent("2026-11-30T12:05:00Z");
  expect(view.getByText("Browser refresh:")).toHaveTextContent("12:06:30 UTC");
  expect(view.queryByText(/next collection/i)).not.toBeInTheDocument();
});

test("shows placeholders before dashboard data loads", () => {
  const view = render(<StatusBar lastUpdatedAt={null} version={undefined} />);

  expect(view.getByText("Version: —")).toBeVisible();
  expect(view.getByText("Browser refresh:")).toHaveTextContent("—");
});
