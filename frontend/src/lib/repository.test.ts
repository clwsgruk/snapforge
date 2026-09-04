import { expect, test } from "vitest";

import { repositoryName } from "@monitor/lib/repository";

test.each([
  ["snapcrafters/terraform", "terraform"],
  ["another-owner/example", "example"],
  ["example", "example"],
  ["", ""],
])("displays %s as %s", (repository, expected) => {
  expect(repositoryName(repository)).toBe(expected);
});
