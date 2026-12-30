import { describe, expect, test } from "bun:test";
import { anchorTop, COLUMNS, feedAnchor, feedBlocks, feedColumns, feedDay, feedLayout, feedSeats, feedShape, textLines, tilesBetween, WORDS, type FeedBlock, type FeedTile } from "./columns";
import { feedRows, readFeed, type FeedCard } from "./feed";

const card = (id: string, more: Partial<FeedCard> = {}): FeedCard => ({ id, headline: `A kettle that rests at any degree, number ${id}`, why: "The maker gives a price for the first time.", url: "https://example.com", source: "example.com", published: "", pictures: [], film: null, read: false, saved: false, from: "", less: false, ...more });
/** Sizes as pages have them, the same each run. */
const sizes = [[1200, 630], [1000, 562], [800, 800], [600, 1100], [1280, 380], [900, 1200]] as const;
const many = (name: string, count: number) => Array.from({ length: count }, (_, i) => card(`${name}${i}`, i % 4 === 3 ? {} : { pictures: [{ path: `/${name}${i}`, width: sizes[(i * 5) % 6]![0], height: sizes[(i * 5) % 6]![1] }] }));
const block = (id: string, cards: FeedCard[], heading = id): FeedBlock => ({ id, heading, rows: cards.map((one) => ({ kind: "card", id: one.id, round: id, at: "", card: one, read: false })) });
const at = (layout: ReturnType<typeof feedLayout>) => Object.fromEntries(layout.tiles.map(({ id, x, y, width, height }) => [id, [x, y, width, height]]));

describe("the Feed's columns", () => {
  test("as many as cards read well in: two on a phone, more on a wider window, one for very large text", () => {
    expect([320, 360, 390, 430, 673, 820, 1024, 1180, 1400, 2400].map((width) => feedColumns(width))).toEqual([2, 2, 2, 2, 3, 4, 4, 5, 6, 6]);
    expect([1, 1.15, 1.3, 1.5, 2].map((scale) => feedColumns(390, scale))).toEqual([2, 2, 2, 1, 1]);
    expect([feedColumns(320, 1.15), feedColumns(820, 2)]).toEqual([1, 2]);
  });

  test("from top to bottom is from new to old, and no two cards touch", () => {
    for (const width of [320, 390, 820, 1400]) {
      const layout = feedLayout([block("a", many("a", 23)), block("b", many("b", 9))], width);
      expect(layout.tiles.map((one) => one.id)).toEqual([...many("a", 23), ...many("b", 9)].map((one) => one.id));
      layout.tiles.reduce((before, one) => { expect(one.y).toBeGreaterThanOrEqual(before.y); return one; });
      for (const one of layout.tiles) {
        expect(one.x >= COLUMNS.side && one.x + one.width <= width - COLUMNS.side + 0.01 && one.y + one.height <= layout.height).toBe(true);
        for (const other of layout.tiles) if (other !== one && other.x === one.x && other.y >= one.y) expect(other.y).toBeGreaterThanOrEqual(one.y + one.height + COLUMNS.gap);
      }
      const older = layout.headings[1]!;
      expect(layout.tiles.every((one) => (one.id.startsWith("a") ? one.y + one.height <= older.y : one.y >= older.y + WORDS.heading.line))).toBe(true);
    }
  });

  test("a card that comes to the round on top, or a round over it, moves none of the others to another column", () => {
    const old = block("old", many("o", 11), "");
    const before = feedLayout([block("new", many("n", 2)), old], 390);
    const after = feedLayout([block("new", many("n", 5)), old], 390);
    const over = feedLayout([block("newer", many("m", 4)), block("new", many("n", 2), ""), old], 390);
    for (const next of [after, over]) {
      const [was, is] = [at(before), at(next)];
      const by = new Set(before.tiles.filter((one) => one.id.startsWith("o")).map((one) => is[one.id]![1]! - was[one.id]![1]!));
      expect(before.tiles.every((one) => is[one.id]![0] === was[one.id]![0])).toBe(true);
      expect(by.size).toBe(1);
    }
    expect(at(after).n0).toEqual(at(before).n0);
  });

  test("a picture keeps its shape; only one taller than 3:4 or wider than 2:1 is trimmed", () => {
    expect([[1200, 630], [900, 1200], [600, 1100], [1280, 380]].map(([width, height]) => Number(feedShape({ path: "", width: width!, height: height! }).toFixed(2)))).toEqual([1.9, 0.75, 0.75, 2]);
  });

  test("what is asked for less, read or kept keeps its place and size", () => {
    const cards = many("a", 9);
    const changed = cards.map((one, i) => (i % 2 ? { ...one, less: true, saved: true, read: true } : one));
    expect(at(feedLayout([block("a", changed)], 390))).toEqual(at(feedLayout([block("a", cards)], 390)));
  });

  test("what the writer writes stands whole, the headline and what it means; a card has room for its words and no line besides", () => {
    const long = card("long", { headline: "A kettle that rests at any degree you set and holds it for the hour, with the price", why: "You asked last week for one that stops at eighty degrees. This one holds the temperature for an hour, the maker names a price for the first time, and the first ones go out in the spring of next year." });
    const picture = { pictures: [{ path: "/a", width: 1200, height: 630 }] };
    for (const width of [320, 390, 1180]) {
      const [seen, cover, bare] = feedLayout([block("a", [{ ...long, ...picture }, long, { ...long, id: "bare", why: "" }])], width).tiles as [FeedTile, FeedTile, FeedTile];
      const room = seen.width - 2 * WORDS.pad;
      expect([seen.title, seen.why]).toEqual([textLines(long.headline, 15, room), textLines(long.why, 13, room)]);
      expect(seen.height).toBe(seen.face + 2 * WORDS.pad + seen.title * 20 + WORDS.gaps.why + seen.why * 18);
      expect([cover.title, cover.height, bare.height]).toEqual([textLines(long.headline, 20, cover.width - 2 * WORDS.cover.pad), cover.face + 2 * WORDS.pad + cover.why * 18, bare.face]);
    }
    // Only a text far over that is cut.
    expect(feedLayout([block("a", [card("endless", { why: "word ".repeat(900) })])], 390).tiles[0]!.why).toBe(WORDS.why.most);
  });

  test("words take the lines they need: whole words, wide characters anywhere, a closing mark never first", () => {
    expect(textLines("", 15, 160)).toBe(1);
    expect(textLines("一二三四五六七八九十", 15, 150)).toBe(1);
    expect(textLines("一二三四五六七八九十甲", 15, 150)).toBe(2);
    expect(textLines("一二三四五六七八九十。", 15, 150)).toBe(2);
    expect(textLines("Kettle", 15, 160)).toBe(1);
    expect(textLines("Kettles that rest at any degree you set, and hold it", 15, 160)).toBeGreaterThanOrEqual(3);
    expect(textLines("Donaudampfschifffahrtsgesellschaftskapitän", 15, 160)).toBeGreaterThanOrEqual(2);
  });

  test("only the cards near the screen are drawn, and a turn finds the card that was on top", () => {
    const blocks = [block("a", many("a", 300))];
    const [narrow, wide] = [feedLayout(blocks, 390), feedLayout(blocks, 844)];
    expect(tilesBetween(narrow, 9000, 9844).length).toBeLessThan(14);
    const anchor = feedAnchor(narrow, 9000)!;
    const top = anchorTop(wide, anchor)!;
    expect(tilesBetween(wide, top, top + 1).some((one) => one.id === anchor.id)).toBe(true);
    expect([feedAnchor(narrow, 0), anchorTop(wide, { id: "gone", past: 0 })]).toEqual([null, null]);
  });

  test("scrolling makes no card anew: what shows keeps its seat, what comes takes one of its kind that went by", () => {
    const layout = feedLayout([block("a", many("a", 300))], 390);
    let seats = feedSeats([], layout, tilesBetween(layout, 0, 2500));
    let most = seats.length;
    let changed = 0;
    for (let y = 0; y < layout.height; y += 160) {
      const near = tilesBetween(layout, y - 1000, y + 1900);
      const next = feedSeats(seats, layout, near);
      for (const one of near) {
        expect(next.filter((other) => other?.id === one.id)).toEqual([one]);
        const seat = seats.findIndex((other) => other?.id === one.id);
        if (seat >= 0) expect(next[seat]).toBe(one);
      }
      if (y > 3000) changed += next.filter((one, i) => one && seats[i] && !!(one.row as { card: FeedCard }).card.pictures.length !== !!(seats[i]!.row as { card: FeedCard }).card.pictures.length).length;
      seats = next;
      most = Math.max(most, next.length);
    }
    expect(most).toBeLessThan(40);
    expect(changed).toBeLessThan(6);
    // A card that is gone leaves its seat empty.
    expect(feedSeats(seats, feedLayout([], 390), []).every((one) => one === null)).toBe(true);
  });

  test("a card marked read makes only itself anew", () => {
    const cards = many("a", 40);
    const before = feedLayout([block("a", cards)], 390);
    const after = feedLayout([block("a", cards.map((one, i) => (i === 5 ? { ...one, read: true } : one)))], 390, 1, before);
    expect(after.tiles.flatMap((one, i) => (one === before.tiles[i] ? [] : [one.id]))).toEqual(["a5"]);
  });

  test("days have names; a round that came while the page is open stands on its own under its day", () => {
    const now = new Date(2030, 2, 5, 12).getTime();
    const ago = (hours: number) => new Date(now - hours * 3_600_000).toISOString();
    expect([1, 13, 30, 80, 24 * 100].map((hours) => feedDay(ago(hours), now))).toEqual(["Today", "Yesterday", "Yesterday", "Mar 2", "Nov 25, 2029"]);
    const made = (id: string, hours: number) => ({ id, made_at: ago(hours), cards: [{ id: `${id}-1`, headline: "A", url: "https://example.com" }] });
    const rows = feedRows(readFeed({ enabled: true, rounds: [made("r4", 1), made("r3", 3), made("r2", 6), made("r1", 30)] }));
    const told = (apart?: ReadonlySet<string>) => feedBlocks(rows, { now, apart }).map((one) => [one.heading, one.rows.length]);
    expect(told()).toEqual([["Today", 3], ["Yesterday", 1]]);
    expect(told(new Set(["r4"]))).toEqual([["Today", 1], ["", 2], ["Yesterday", 1]]);
    expect(feedBlocks(rows, { now, plain: true }).map((one) => one.heading)).toEqual([""]);
  });
});
