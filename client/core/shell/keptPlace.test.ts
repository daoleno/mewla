import { describe, expect, test } from "bun:test";
import { KEPT_PLACE_MS, readKeptPlace, reopensWhole } from "./keptPlace";

const place = { serverId: "s1", at: 1_000, routes: [{ name: "home" }, { name: "session", workerId: "mh-1" }], beside: [], tray: false, cat: true, thread: "t-old" };
const raw = JSON.stringify(place);

describe("the place kept over a restart of the app's code", () => {
  test("comes back as it was, on the same computer, right after", () => {
    expect(readKeptPlace(raw, 1_900, "s1")).toEqual(place);
    for (const thread of [undefined, "", 3]) expect(readKeptPlace(JSON.stringify({ ...place, thread }), 1_900, "s1")).toEqual({ ...place, thread: null });
  });

  test("is not used later, on another computer, with none, or when it is not whole", () => {
    expect(readKeptPlace(raw, 1_001 + KEPT_PLACE_MS, "s1")).toBeNull();
    expect(readKeptPlace(raw, 999, "s1")).toBeNull();
    expect(readKeptPlace(raw, 1_900, "s2")).toBeNull();
    expect(readKeptPlace(raw, 1_900, undefined)).toBeNull();
    for (const broken of [null, "", "{", "null", "[]", JSON.stringify({ ...place, routes: [] }), JSON.stringify({ ...place, routes: [{ name: "home" }, null] }), JSON.stringify({ ...place, beside: "x" })])
      expect(readKeptPlace(broken, 1_900, "s1")).toBeNull();
  });

  test("pages that come back whole; a terminal's, a screen's or a form's page does not", () => {
    expect(reopensWhole(place.routes)).toBe(true);
    for (const name of ["screen", "pair", "settings-provider-editor", "extensions", "unknown"]) expect(reopensWhole([{ name: "home" }, { name }])).toBe(false);
  });
});
