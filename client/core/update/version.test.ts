import { describe, expect, test } from "bun:test";
import { effectiveMinComputerVersion } from "./version";

describe("effectiveMinComputerVersion", () => {
  test("an app never asks for a computer newer than itself", () => {
    expect(effectiveMinComputerVersion("0.2.88", "0.2.87")).toBe("0.2.87");
    expect(effectiveMinComputerVersion("0.2.88", "0.2.88-beta.2")).toBe("0.2.88-beta.2");
  });

  test("an unreadable app version (a dev build) keeps the minimum", () => {
    expect(effectiveMinComputerVersion("0.2.88", "dev")).toBe("0.2.88");
  });
});
