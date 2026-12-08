import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { GitHubLink } from "./github-link";

afterEach(cleanup);

test.each([undefined, "Open workflow for Snapforge"])("announces a new tab with link label %s", (label) => {
  const { getByRole } = render(
    <GitHubLink url="https://github.com/o/r/pull/12?tab=files" aria-label={label}>
      Workflow
    </GitHubLink>,
  );

  const link = getByRole("link", { name: `${label ?? "Workflow"} (opens in a new tab)` });

  expect(link).toHaveAttribute("href", "https://github.com/o/r/pull/12");
  expect(link).toHaveAttribute("target", "_blank");
  expect(link).toHaveAttribute("rel", "noopener noreferrer");
});

test.each([
  [undefined, null, "Workflow"],
  ["https://example.com", undefined, "Workflow (unavailable)"],
] as const)("shows plain text for unavailable destination %s", (url, unavailable, text) => {
  const { container, queryByRole } = render(
    <GitHubLink url={url} unavailable={unavailable}>
      Workflow
    </GitHubLink>,
  );

  expect(queryByRole("link")).toBeNull();
  expect(container.textContent).toBe(text);
});
