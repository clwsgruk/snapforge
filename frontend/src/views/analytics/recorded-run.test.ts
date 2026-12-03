import * as hegel from "@hegeldev/hegel";
import * as gs from "@hegeldev/hegel/generators";
import { expect, test } from "vitest";

import { recordedRun } from "./recorded-run";

const coordinate = gs.oneOf(
  gs.sampledFrom([1, Number.MAX_SAFE_INTEGER]),
  gs.integers({ minValue: 1, maxValue: Number.MAX_SAFE_INTEGER }),
);

const ownerName = gs.fromRegex("[a-zA-Z0-9][a-zA-Z0-9_.-]*");
const repoName = gs.oneOf(gs.sampledFrom([".github", "_project", "-build"]), ownerName);

test("recorded run links preserve the exact repository, ID and optional attempt", () =>
  hegel.test(
    (tc) => {
      const repository = `${tc.draw(ownerName)}/${tc.draw(repoName)}`;
      const id = tc.draw(coordinate);
      const attempt = tc.draw(coordinate);
      const base = `https://github.com/${repository}/actions/runs/${id}`;
      const url = `${base}/attempts/${attempt}`;

      expect(recordedRun(repository, base)).toEqual({ url: base, label: `Run #${id}` });
      expect(recordedRun(repository, url)).toEqual({ url, label: `Run #${id} · attempt ${attempt}` });
    },
    { testCases: 1000 },
  ));

test("rejects altered origins, repositories, paths and noncanonical coordinates", () =>
  hegel.test(
    (tc) => {
      const owner = tc.draw(ownerName);
      const repo = tc.draw(repoName);
      const repository = `${owner}/${repo}`;
      const run = tc.draw(coordinate);
      const attempt = tc.draw(coordinate);
      const root = `https://github.com/${repository}/actions/runs/`;
      const base = `${root}${run}`;
      const url = tc.draw(gs.booleans()) ? base : `${base}/attempts/${attempt}`;

      const extra = tc.draw(
        gs.sampledFrom(["\n", " ", "/", "#fragment", "?", "?token=x", "/attempts/2/attempts/2", "/../3", "%20"]),
      );

      const invalidID = tc.draw(
        gs.sampledFrom([
          "",
          "0",
          `0${run}`,
          `-${run}`,
          `${run}.0`,
          "1e3",
          "9007199254740992",
          `${Number.MAX_SAFE_INTEGER}${attempt}`,
        ]),
      );

      for (const altered of [
        url + extra,
        url.replace("https:", "http:"),
        url.replace("github.com", "github.com.example"),
        url.replace("github.com", "github.com:443"),
        url.replace("github.com", "guest@github.com"),
        root + invalidID,
        `${base}/attempts/${invalidID}`,
        url.replace("/actions/", "/%61ctions/"),
      ]) {
        expect(recordedRun(repository, altered)).toBeUndefined();
      }

      expect(recordedRun(`other-${owner}/${repo}`, url)).toBeUndefined();
      expect(recordedRun(`${owner}/other-${repo}`, url)).toBeUndefined();

      for (const name of [".", ".."]) {
        expect(
          recordedRun(`${owner}/${name}`, `https://github.com/${owner}/${name}/actions/runs/${run}`),
        ).toBeUndefined();
      }
    },
    { testCases: 1000 },
  ));
