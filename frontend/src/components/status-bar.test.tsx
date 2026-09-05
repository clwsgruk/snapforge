import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { StatusBar } from "@monitor/components/status-bar";

afterEach(cleanup);

test("shows the deployed revision and latest dashboard refresh time", () => {
  const view = render(<StatusBar lastUpdatedAt={Date.UTC(2026, 8, 5, 10, 15, 30)} version="1234567890abcdef" />);

  expect(view.getByText("Version: 1234567890ab")).toHaveAttribute("title", "1234567890abcdef");
  expect(view.getByText("Last Updated:")).toHaveTextContent("10:15:30");
});

test("shows placeholders before dashboard data loads", () => {
  const view = render(<StatusBar lastUpdatedAt={null} version={undefined} />);

  expect(view.getByText("Version: —")).toBeVisible();
  expect(view.getByText("Last Updated:")).toHaveTextContent("—");
});
