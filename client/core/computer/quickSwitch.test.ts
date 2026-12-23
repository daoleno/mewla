import { describe, expect, test } from "bun:test";
import { computerKey, HOLD, holdFrame, holdRow, parseRecent, switchesComputer, switchTargets, usedNow, walk, type SwitchInput } from "./quickSwitch";

const pc = (id: string, more: Partial<SwitchInput> = {}): SwitchInput => ({ id, name: id, needsYou: false, away: false, ...more });
const six = [pc("a"), pc("b"), pc("c", { away: true }), pc("d"), pc("e", { needsYou: true }), pc("f")];
const ids = (list: { id: string }[]) => list.map((x) => x.id).join("");

describe("the computers a switch offers", () => {
  test("the last one used is first, the never used follow as paired, the away ones are last, the current one is not there", () => {
    expect(ids(switchTargets(six, "a", ["a", "d", "f"]))).toBe("dfbec");
    // Away is last even when it was the last one used: a hold let go at once never goes to a computer that cannot answer.
    expect(ids(switchTargets(six, "a", ["a", "c", "d"]))).toBe("dbefc");
  });

  test("back and forth: each switch makes the one left the first", () => {
    let recent = usedNow(usedNow([], "a"), "b");
    expect(switchTargets(six, "b", recent)[0]!.id).toBe("a");
    recent = usedNow(recent, "a");
    expect(switchTargets(six, "a", recent)[0]!.id).toBe("b");
  });

  test("the number keys follow the order of pairing, whatever was used last", () => {
    const numbers = (recent: string[]) => Object.fromEntries(switchTargets(six, "a", recent).map((x) => [x.id, x.number]));
    expect(numbers(["a", "f", "b"])).toEqual({ b: 2, c: 3, d: 4, e: 5, f: 6 });
    expect(numbers(["d"])).toEqual(numbers(["a", "f", "b"]));
    const twelve = Array.from({ length: 12 }, (_, i) => pc(`p${i}`));
    expect(switchTargets(twelve, "p0", []).at(-1)!.number).toBeUndefined();
  });

  test("a number key exists on Apple's keyboards only: Ctrl+Alt is AltGr elsewhere", () => {
    expect(computerKey(2, true)).toBe("cmd+alt+2");
    expect(computerKey(2, false)).toBeNull();
    expect(computerKey(undefined, true)).toBeNull();
  });

  test("what was kept is read back, and nonsense is nothing", () => {
    expect(parseRecent('["b","a","b",3]')).toEqual(["b", "a"]);
    expect(parseRecent("{")).toEqual([]);
    expect(parseRecent(null)).toEqual([]);
  });
});

describe("the list under the finger", () => {
  const phone = { width: 390, height: 844, top: 47, bottom: 34 };
  const cat = { x: 32, y: 78 };

  test("it opens with the first row under the finger, on the screen", () => {
    const frame = holdFrame(cat, 5, phone);
    expect(holdRow(cat, frame, 5)).toBe(0);
    expect(frame.left).toBeGreaterThanOrEqual(HOLD.margin);
    expect(frame.top).toBeGreaterThanOrEqual(phone.top);
  });

  test("a finger down one row is on the next, past the last row or off a side on none", () => {
    const frame = holdFrame(cat, 5, phone);
    expect(holdRow({ x: 60, y: cat.y + HOLD.row }, frame, 5)).toBe(1);
    expect(holdRow({ x: 60, y: cat.y + HOLD.row * 4 }, frame, 5)).toBe(4);
    expect(holdRow({ x: 60, y: frame.top + frame.height + HOLD.slack + 1 }, frame, 5)).toBeNull();
    expect(holdRow({ x: frame.left + frame.width + HOLD.slack + 1, y: cat.y }, frame, 5)).toBeNull();
  });

  test("held sideways, a short window keeps the whole list on the screen", () => {
    const frame = holdFrame({ x: 60, y: 30 }, 5, { width: 844, height: 390, top: 0, bottom: 21 });
    expect(frame.top + frame.height).toBeLessThanOrEqual(390 - 21);
  });
});

test("the held key walks through the list and around, either way", () => {
  expect([walk(0, 1, 3), walk(2, 1, 3), walk(0, -1, 3), walk(0, 1, 0)]).toEqual([1, 0, 2, 0]);
});

describe("the keys Mewla keeps from a remote screen", () => {
  const key = (code: string, held = "") => ({ code, ctrlKey: held.includes("c"), altKey: held.includes("a"), metaKey: held.includes("m"), shiftKey: held.includes("s") });
  test("the last computer's, both ways, and on Apple's keyboards the numbers", () => {
    for (const k of [key("Backquote", "c"), key("Backquote", "cs"), key("Digit1", "ma"), key("Digit9", "ma")]) expect(switchesComputer(k, true)).toBe(true);
  });
  test("every other key is the remote's", () => {
    for (const k of [key("Backquote"), key("Backquote", "m"), key("Tab", "c"), key("KeyC", "c"), key("Digit1", "m"), key("Digit1", "c"), key("Digit0", "ma"), key("Digit1", "mas"), key("KeyV", "ma")]) expect(switchesComputer(k, true)).toBe(false);
    // Ctrl+Alt types characters on many keyboards there (AltGr).
    expect(switchesComputer(key("Digit1", "ma"), false)).toBe(false);
    expect(switchesComputer(key("Digit1", "ca"), false)).toBe(false);
  });
});
