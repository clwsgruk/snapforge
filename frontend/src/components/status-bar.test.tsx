import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { StatusBar } from "@monitor/components/status-bar";

afterEach(cleanup);

test.each([
  ["79c85cc3377406ceb0bceff9065a1c0276dc32d1", "79c85cc3"],
  ["dev", "dev"],
])("displays at most the first eight characters of %s", (version, expected) => {
  render(<StatusBar version={version} />);
  expect(screen.getByRole("contentinfo", { name: "Application version" }).textContent).toBe(expected);
});

test("leaves the bar empty until the version is available", () => {
  render(<StatusBar />);
  expect(screen.getByRole("contentinfo", { name: "Application version" })).toBeEmptyDOMElement();
});
