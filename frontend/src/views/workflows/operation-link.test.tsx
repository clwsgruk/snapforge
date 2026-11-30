import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { OperationLink } from "@monitor/views/workflows/operation-link";

const expectedSafeURL = (value: string): boolean => {
  try {
    const url = new URL(value);

    return url.protocol === "https:" && url.host === "github.com" && !url.username && !url.password;
  } catch {
    return false;
  }
};

afterEach(cleanup);

test("every rendered operation href is HTTPS on github.com for generated strings", () =>
  hegel.test((tc) => {
    const arbitrary = tc.draw(gs.text({ maxSize: 100 }));

    const candidates = [
      arbitrary,
      `javascript:${arbitrary}`,
      `https://evil.example/${arbitrary}`,
      `https://github.com/${arbitrary}`,
      `https://github.com@evil.example/${arbitrary}`,
      `https://github.com.evil.example/${arbitrary}`,
    ];

    for (const url of candidates) {
      const { container, unmount } = render(<OperationLink url={url}>Recorded result</OperationLink>);
      const anchor = container.querySelector("a");

      expect(anchor !== null).toBe(expectedSafeURL(url));

      for (const link of anchor ? [anchor] : []) {
        const parsed = new URL(link.href);

        expect(parsed.protocol).toBe("https:");
        expect(parsed.host).toBe("github.com");
        expect(
          [...parsed.searchParams].every(
            ([key, value]) =>
              (key === "pr" && /^[0-9]{1,10}$/.test(value)) || (key === "check_suite_focus" && value === "true"),
          ),
        ).toBe(true);
      }

      unmount();
    }
  }));

test("keeps only allowlisted GitHub query parameters", () => {
  const { container } = render(
    <OperationLink url="https://github.com/o/r/pull/1?pr=42&token=abc&check_suite_focus=true&pr=no">
      Pull request
    </OperationLink>,
  );

  expect(container.querySelector("a")).toHaveAttribute(
    "href",
    "https://github.com/o/r/pull/1?pr=42&check_suite_focus=true",
  );
});
