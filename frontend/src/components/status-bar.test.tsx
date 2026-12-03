import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { StatusBar } from "@monitor/components/status-bar";

afterEach(cleanup);

test("shows only the complete application version", () => {
  const version = "2026.11.30-9680a94";

  render(<StatusBar version={version} />);
  expect(screen.getByRole("contentinfo", { name: "Application version" }).textContent).toBe(version);
});

test("leaves the bar empty until the version is available", () => {
  render(<StatusBar />);
  expect(screen.getByRole("contentinfo", { name: "Application version" })).toBeEmptyDOMElement();
});
