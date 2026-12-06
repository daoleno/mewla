import { describe, expect, test } from "bun:test";
import { countsForm, countsWidth, countText, measuredForm, type CountPart } from "./counts";

const part = (kind: CountPart["kind"], n: number): CountPart => ({ kind, n, words: kind === "needs" ? (n === 1 ? "1 needs you" : `${n} need you`) : kind === "fresh" ? `${n} new` : `${n} running` });
// Text size and dot per surface: the Mac pane 13/7, the wide pane 17/8, the phone's tray 20/8.
const MAC = [13, 7] as const;
const PANE = [17, 8] as const;
const PHONE = [20, 8] as const;
const owner = [part("needs", 1), part("fresh", 1), part("running", 3)];
const busy = [part("needs", 12), part("fresh", 14), part("running", 17)];

describe("the tray's counts form", () => {
  test("the words stay while they fit, and an unmeasured line is the fullest", () => {
    expect(countsForm(owner, null, ...MAC)).toBe(0);
    expect(countsForm([part("running", 3)], 160, ...MAC)).toBe(0);
    expect(countsForm(owner, 600, ...PHONE)).toBe(0);
  });

  test("the owner's three counts on the Mac's narrowest column give way to dots and numbers", () => {
    // 240 less the pane's padding and its two 28 buttons.
    expect(countsForm(owner, 160, ...MAC)).toBe(3);
    expect(countsForm(owner, 250, ...MAC)).toBe(0);
  });

  test("running gives way before needs you does: the red count keeps its noun (craft V08)", () => {
    const room = (countsWidth(owner, 0, ...PHONE) + countsWidth(owner, 1, ...PHONE)) / 2;
    expect(countsForm(owner, room, ...PHONE)).toBe(1);
    expect(countText(owner[0]!, 1)).toBe("1 needs you");
    expect(countText(owner[2]!, 1)).toBe("3");
    expect(countText(owner[0]!, 2)).toBe("1");
    expect(countText(owner[2]!, 2)).toBe("3 running");
    expect(countText(owner[2]!, 3)).toBe("3");
    // The fixture's home (3 need you, 11 running) keeps "need you" in the wide pane at its least and on a 390 phone.
    const home = [part("needs", 3), part("running", 11)];
    expect(countsForm(home, 280 - 24 - 80 - 4, ...PANE)).toBe(1);
    expect(countsForm(home, 390 - 32 - 88 - 16, ...PHONE)).toBe(1);
    expect(countText(owner[1]!, 3)).toBe("1 new");
  });

  test("the shortest form of the busiest tray fits every column the app has", () => {
    // Room is the column less its padding and the two buttons: Mac 240, wide pane 280, phone 320 (the least).
    expect(countsWidth(busy, 3, ...MAC)).toBeLessThanOrEqual(240 - 20 - 56 - 4);
    expect(countsWidth(busy, 3, ...PANE)).toBeLessThanOrEqual(280 - 24 - 80 - 4);
    expect(countsWidth(busy, 3, ...PHONE)).toBeLessThanOrEqual(320 - 32 - 88 - 16);
  });
});

describe("the counts priced as drawn (craft wave 4, designer veto at 320)", () => {
  const parts: CountPart[] = [
    { kind: "needs", n: 3, words: "3 need you" },
    { kind: "running", n: 11, words: "11 running" },
  ];
  // As a phone draws them at 20 pt: about 10.4 pt a character, under the estimate's 11.2.
  const drawn = new Map([["3 need you", 130], ["11 running", 116]]);

  test("the red count keeps its noun where the drawn words leave room for it, though the estimate would drop it", () => {
    expect(countsForm(parts, 186, 20, 8)).toBe(3);
    expect(measuredForm(parts, 186, 20, 8, drawn)).toBe(1);
  });

  test("every word when they fit as drawn; both short only when nothing else does", () => {
    expect(measuredForm(parts, 250, 20, 8, drawn)).toBe(0);
    expect(measuredForm(parts, 90, 20, 8, drawn)).toBe(3);
  });

  test("nothing drawn yet: the estimate", () => {
    for (const room of [90, 186, 220, 300]) expect(measuredForm(parts, room, 20, 8, new Map())).toBe(countsForm(parts, room, 20, 8));
  });
});
