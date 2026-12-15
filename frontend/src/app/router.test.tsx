import { Tabs } from "@canonical/react-ds-global";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { AppLink } from "@monitor/app/router";

afterEach(cleanup);

test("a disabled Pragma tab has no navigation target", () => {
  render(
    <Tabs
      aria-label="Views"
      LinkComponent={AppLink}
      currentUrl="/audit-log"
      navigationRoot={{
        key: "views",
        items: [
          { url: "/audit-log", label: "Audit log" },
          { url: "/agent-runs", label: "Agent Runs", disabled: true },
        ],
      }}
    />,
  );
  expect(screen.getByRole("link", { name: "Audit log" })).toHaveAttribute("href", "/audit-log");
  expect(screen.queryByRole("link", { name: "Agent Runs" })).toBeNull();
});
