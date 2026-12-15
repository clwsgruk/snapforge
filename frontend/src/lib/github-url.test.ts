import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import { githubURL } from "./github-url";

test("keeps the GitHub destination and the order and multiplicity of allowed query pairs", () =>
  hegel.test(
    (tc) => {
      const segment = tc.draw(gs.fromRegex("[a-zA-Z0-9_-]+"));
      const base = `https://github.com/o/r/blob/main/${segment}%2Ffile%23`;
      const fragment = tc.draw(gs.sampledFrom(["", "#L2", "#file%20name"]));
      const pr = tc.draw(gs.fromRegex("[0-9]{1,10}"));

      const allowed = [`pr=${pr}`, "pr=0", "pr=0000000000", "check_suite_focus=true"];
      const rejected = ["pr=12345678901", "pr=", "pr=-1", "pr=x", "check_suite_focus=false", "tab=files"];

      const pairs = tc.draw(gs.arrays(gs.sampledFrom([...allowed, ...rejected])));
      const retained = pairs.filter((pair) => allowed.includes(pair));
      const expected = base + (retained.length ? `?${retained.join("&")}` : "") + fragment;
      const result = githubURL(`${base}?${pairs.join("&")}${fragment}`);

      expect(result).toBe(expected);
      expect(githubURL(result)).toBe(expected);
    },
    { testCases: 1000 },
  ));

test.each([
  "http://github.com",
  "https://github.com:444",
  "https://github.com.evil.example",
  "https://github.com@evil.example",
  "https://user:password@github.com",
  "//github.com",
])("rejects %s even with a valid repository path", (prefix) => {
  expect(githubURL(prefix + "/o/r/pull/1")).toBeUndefined();
});

test("rejects credentials, subdomains, suffixes and non-default ports on otherwise valid URLs", () =>
  hegel.test((tc) => {
    const name = tc.draw(gs.fromRegex("[a-z][a-z0-9]{0,20}"));
    const port = tc.draw(gs.integers({ minValue: 444, maxValue: 65535 }));

    const authority = tc.draw(
      gs.sampledFrom([
        `${name}@github.com`,
        `:${name}@github.com`,
        `${name}.github.com`,
        `github.com.${name}`,
        `github.com:${port}`,
      ]),
    );

    const suffix = `/${name}/repo/actions/runs/1?pr=4#job`;

    expect(githubURL("https://github.com" + suffix)).toBe("https://github.com" + suffix);
    expect(githubURL("https://" + authority + suffix)).toBeUndefined();
  }));
