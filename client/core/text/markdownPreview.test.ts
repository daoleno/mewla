import { expect, test } from "bun:test";
import { markdownPreview } from "./markdownPreview";

test("the first readable paragraph as plain words, capped", () => {
  expect(markdownPreview("```sh\nls\n```\n\n## Title\n\nbody", 50)).toBe("Title");
  expect(markdownPreview("x".repeat(30), 10)).toBe(`${"x".repeat(9)}…`);
});
