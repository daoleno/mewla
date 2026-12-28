import { describe, expect, test } from "bun:test";
import { lyingPose, newsBeside, PAWS_AT } from "./lying";
import { PET_MANIFEST } from "./manifest";

describe("the cat on the message box", () => {
  test("asleep it lies over the edge with its paws; at work it stands in front of it; reading back it goes down behind it", () => {
    expect(lyingPose("idle")).toMatchObject({ paws: true });
    expect(lyingPose("laptop")).toMatchObject({ paws: false });
    for (const state of ["idle", "laptop", "attention", "offline"] as const) {
      expect(lyingPose(state, true).edge).toBeLessThan(lyingPose(state).edge);
      expect(lyingPose(state, true).paws).toBe(true);
    }
  });

  test("every pet's paws have their place", () => {
    expect(Object.keys(PAWS_AT).sort()).toEqual(PET_MANIFEST.map((pet) => pet.id).sort());
  });

  test("the newspaper waits for a quiet moment", () => {
    const quiet = { news: true, state: "idle", asks: false, typing: false, reading: false } as const;
    expect(newsBeside(quiet)).toBe(true);
    expect(newsBeside({ ...quiet, news: false })).toBe(false);
    for (const state of ["laptop", "attention", "offline", "waking"] as const) expect(newsBeside({ ...quiet, state })).toBe(false);
    for (const busy of ["asks", "typing", "reading"] as const) expect(newsBeside({ ...quiet, [busy]: true })).toBe(false);
  });
});
