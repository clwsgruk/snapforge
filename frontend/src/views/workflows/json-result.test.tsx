import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { JSONResult } from "@monitor/views/workflows/json-result";

afterEach(cleanup);

test("syntax highlights structured JSON without changing its content", () => {
  const { container } = render(<JSONResult value={{ branch: "main", attempts: 2, valid: true, reason: null }} />);

  expect(container.querySelectorAll(".json-line")).toHaveLength(6);
  expect(container.querySelectorAll(".json-token--key")).toHaveLength(4);
  expect(container.querySelector(".json-token--string")).toHaveTextContent('"main"');
  expect(container.querySelector(".json-token--number")).toHaveTextContent("2");
  expect(container.querySelector(".json-token--boolean")).toHaveTextContent("true");
  expect(container.querySelector(".json-token--null")).toHaveTextContent("null");
});
