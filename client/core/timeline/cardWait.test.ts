import { expect, test } from "bun:test";
import { cardWaitWords } from "./cardWait";

test("a card waits with the composer's words: Connecting… first, offline once the link is away", () => {
  expect(cardWaitWords("connecting", "workbench")).toBe("Connecting…");
  expect(cardWaitWords("away", "workbench")).toBe("workbench is offline");
  expect(cardWaitWords("away", undefined)).toBe("Your computer is offline");
});
