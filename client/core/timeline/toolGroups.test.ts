import { expect, test } from "bun:test";
import { PROVIDER_ACTIVITY_ITEM_PREFIX } from "./model";
import { ABOVE, BELOW, sameNeighbours, toolNeighbours } from "./toolGroups";

const row = (id: string, type = "activity") => ({ id, type });

test("tool rows next to each other share no message gap; a message or the Working line ends the group", () => {
  const sides = toolNeighbours([row("m1", "message"), row("a"), row("b"), row("c"), row("m2", "message"), row("alone"), row(`${PROVIDER_ACTIVITY_ITEM_PREFIX}t`)]);
  expect([...sides]).toEqual([["a", BELOW], ["b", ABOVE | BELOW], ["c", ABOVE]]);
  expect(sameNeighbours(sides, new Map(sides))).toBe(true);
  expect(sameNeighbours(sides, toolNeighbours([row("a"), row("b")]))).toBe(false);
});
