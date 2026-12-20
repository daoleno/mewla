import { describe, expect, open, test, type App } from "nsh/test";

// The owner's card put six 150-point tiles in `flex-row flex-wrap` with Each and got one column: inside a card on
// their phone (331 points, 299 inside the shell's padding) two such tiles and the gap need 308. Wrapping itself works:
// these are the guide's tiles (`grow basis-32`), fixed 130-point tiles and pattern 3's chips, laid out in that card.
// Headless here; `nsh test --target android|ios|macos chat/genui/CardWrap.test.tsx` lays it out on each platform.
const APP = "../../fixture/CardWrapApp.tsx";
const TILES = ["Computers 21", "Apps 19", "Accounts 10", "Installs 30", "Stars 20", "Downloads 12k"];

function at(app: App, id: string) {
  const place = app.layout(`id:${id}`);
  if (!place) throw new Error(`${id} is not on screen`);
  return place;
}

describe("a card's tiles in a wrapping row (Each in flex-row flex-wrap)", () => {
  test("two to a row inside a phone's card, the guide's grow tiles filling it; the chips on one row", async () => {
    const app = await open(APP);
    const card = at(app, "card-331");
    const inner = { left: card.x + 16, right: card.x + card.width - 16 };
    for (const kind of ["grow", "fixed"]) {
      const places = TILES.map((t) => at(app, `${kind} ${t}`));
      places.forEach((p, i) => {
        const left = places[i - (i % 2)]!;
        // Two to a row: the second of each pair beside the first, the next pair under them.
        expect({ kind, i, row: Math.round(p.y) }).toEqual({ kind, i, row: Math.round(left.y) });
        if (i % 2 === 1) expect(p.x).toBeGreaterThan(left.x + left.width);
        if (i >= 2) expect(p.y).toBeGreaterThan(places[i - 2]!.y + places[i - 2]!.height);
        expect(p.x).toBeGreaterThanOrEqual(inner.left - 0.5);
        expect(p.x + p.width).toBeLessThanOrEqual(inner.right + 0.5);
      });
      // The guide's tiles grow to fill the row (two of them and the 8-point gap: the card's inside).
      if (kind === "grow") expect(Math.round(places[1]!.x + places[1]!.width - places[0]!.x)).toBe(Math.round(inner.right - inner.left));
      if (kind === "fixed") expect(Math.round(places[0]!.width)).toBe(130);
    }
    const chips = ["18:30", "19:00", "19:45"].map((t) => at(app, `time ${t}`));
    expect(chips.map((c) => Math.round(c.y))).toEqual(chips.map(() => Math.round(chips[0]!.y)));
    expect(chips[1]!.x).toBeGreaterThan(chips[0]!.x + chips[0]!.width);
    expect(chips[2]!.x).toBeGreaterThan(chips[1]!.x + chips[1]!.width);
  });
});
