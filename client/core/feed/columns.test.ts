import { describe, expect, test } from "bun:test";
import { anchorTop, COLUMNS, facePosition, feedAnchor, feedBlocks, feedColumns, feedDay, feedFace, feedGallery, feedLayout, feedSeats, feedShape, feedWhole, SPREAD, textLines, tilesBetween, WORDS, type FeedBlock, type FeedTile } from "./columns";
import { feedRows, readFeed, type FeedCard } from "./feed";

const card = (id: string, more: Partial<FeedCard> = {}): FeedCard => ({ id, headline: `A kettle that rests at any degree, number ${id}`, why: "The maker gives a price for the first time.", cover: null, url: "https://example.com", source: "example.com", published: "", pictures: [], film: null, read: false, saved: false, from: "", less: false, ...more });
/** Sizes as pages have them, the same each run. */
const sizes = [[1200, 630], [1000, 562], [800, 800], [600, 1100], [1280, 380], [900, 1200]] as const;
const many = (name: string, count: number) => Array.from({ length: count }, (_, i) => card(`${name}${i}`, i % 4 === 3 ? {} : { pictures: [{ path: `/${name}${i}`, width: sizes[(i * 5) % 6]![0], height: sizes[(i * 5) % 6]![1], look: null }] }));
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
      const order = [...many("a", 23), ...many("b", 9)].map((one) => one.id);
      expect(layout.tiles.map((one) => one.id).sort()).toEqual([...order].sort());
      // Only a picture may step in before a cover of words, by three places at most.
      layout.tiles.forEach((one, i) => expect(Math.abs(order.indexOf(one.id) - i)).toBeLessThanOrEqual(3));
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

  const look = (more: object = {}) => ({ kind: "cut" as const, x: 0.5, y: 0.5, shape: 1, ground: "#ffffff", ...more });
  const picture = (width: number, height: number, seen: ReturnType<typeof look> | null = null) => ({ path: `/${width}`, width, height, look: seen });

  /** How much of a picture its cover cuts away. */
  const lost = (own: number, cover: number) => 1 - Math.min(own, cover) / Math.max(own, cover);
  test("a picture stands whole in its own shape; only an upright one loses a little, and one too wide stands on its ground", () => {
    expect([feedShape(picture(600, 1100, look({ shape: 0.4 }))), feedShape(picture(2400, 700)), feedShape(picture(1200, 630, look({ shape: 1.16 }))).toFixed(2)]).toEqual([2 / 3, 2.2, "1.90"]);
    expect([feedWhole(picture(2400, 700)), feedWhole(picture(1200, 630)), feedWhole(picture(600, 1100))]).toEqual([true, false, false]);
    // At every width, with titles drawn longer than counted: from 2:3 to 2.2 none loses more than 2 % of its area.
    const shapes = Array.from({ length: 154 }, (_, i) => 0.67 + ((i * 37) % 154) / 100);
    const cards = shapes.map((shape, i) => card(`s${i}`, { pictures: [picture(i % 2 ? 1000 : 640, Math.round((i % 2 ? 1000 : 640) / shape), look({ shape: 1 }))] }));
    for (const width of [320, 360, 390, 430, 844, 1180]) {
      const layout = feedLayout([block("a", cards)], width, 1, undefined, new Map(cards.filter((_, i) => i % 3 === 0).map((one) => [one.id, 4])));
      expect(layout.tiles.length).toBe(cards.length);
      for (const one of layout.tiles) {
        const face = (one.row as { card: FeedCard }).card.pictures[0]!;
        expect(lost(face.width / face.height, one.width / one.face)).toBeLessThan(0.02);
      }
    }
  });

  const good = (id: string, more: Partial<FeedCard> = {}) => card(id, { pictures: [picture(1200, 675)], ...more });
  test("a good wide picture opens a day across two columns, then one about every sixth card, never two in a row, the columns level at it", () => {
    const small = [[640, 420], [600, 800], [700, 700], [640, 360]] as const;
    const cards = Array.from({ length: 80 }, (_, i) => (i % 3 === 0 ? good(`g${i}`) : i % 7 === 1 ? card(`g${i}`) : card(`g${i}`, { pictures: [picture(small[i % 4]![0], small[i % 4]![1])] })));
    for (const width of [320, 390, 430, 844, 1180]) {
      const { tiles, columns } = feedLayout([block("a", cards)], width);
      const spreads = tiles.flatMap((one, i) => (one.spread ? [i] : []));
      expect(spreads[0]).toBe(0);
      const between = spreads.slice(1).map((at, i) => at - spreads[i]! - 1);
      expect(Math.min(...between)).toBeGreaterThanOrEqual(SPREAD.every);
      if (columns === 2) expect(between.reduce((sum, one) => sum + one, 0) / between.length).toBeLessThan(9);
      for (const at of spreads.slice(1)) {
        const one = tiles[at]!;
        const over = [one.x, one.x + (one.width + COLUMNS.gap) / 2].map((x) => tiles.filter((other) => other.y < one.y && other.x <= x + 1 && other.x + other.width > x + 1).map((other) => other.y + other.height));
        for (const ends of over) expect(Math.max(...ends)).toBe(one.y - COLUMNS.gap);
      }
    }
    // One alone, a small one, and very large text: no card across.
    expect([feedLayout([block("a", [good("a")])], 390), feedLayout([block("a", cards.filter((one) => one.pictures[0]?.width !== 1200))], 390), feedLayout([block("a", cards)], 390, 2)].some((layout) => layout.tiles.some((one) => one.spread))).toBe(false);
  });

  test("a photograph is chosen for it before a plain drawing or a logo, which has the place when there is no other near", () => {
    const drawing = (id: string) => card(id, { pictures: [picture(1200, 675, look({ plain: true }))] });
    const small = (id: string) => card(id, { pictures: [picture(640, 420)] });
    const across = (cards: FeedCard[]) => feedLayout([block("a", cards)], 390).tiles.filter((one) => one.spread).map((one) => one.id);
    expect(across([drawing("d"), small("s1"), good("g"), small("s2")])).toEqual(["g"]);
    expect(across([drawing("d"), small("s1"), small("s2"), small("s3")])).toEqual(["d"]);
    // One comes a little later: it waits for that.
    expect(across([drawing("d"), small("s1"), small("s2"), small("s3"), small("s4"), good("g"), small("s5"), small("s6")])).not.toContain("d");
  });

  test("the lines a system draws move no card to another column", () => {
    const cards = Array.from({ length: 40 }, (_, i) => (i % 3 === 0 ? good(`g${i}`) : card(`g${i}`, i % 7 === 1 ? {} : { pictures: [picture(640, 420)] })));
    const counted = feedLayout([block("a", cards)], 390);
    const drawn = feedLayout([block("a", cards)], 390, 1, counted, new Map(cards.filter((_, i) => i % 4 === 1).map((one) => [one.id, 4])));
    expect(drawn.tiles.map((one) => [one.id, one.x, one.spread])).toEqual(counted.tiles.map((one) => [one.id, one.x, one.spread]));
  });

  test("what matters in a picture is in the middle of its cover, or as near as the edges allow", () => {
    const at = (x: number, y: number, width: number, height: number, shape: number) => facePosition(picture(width, height, look({ x, y })), shape);
    // Half of the width stays: 0.25 to 0.75 of it can be the middle.
    expect([at(0.5, 0.5, 2000, 1000, 1), at(0.25, 0.5, 2000, 1000, 1), at(0.1, 0.5, 2000, 1000, 1), at(0.9, 0.5, 2000, 1000, 1), at(0.4, 0.5, 2000, 1000, 1)]).toEqual(["50% 50%", "0% 50%", "0% 50%", "100% 50%", "30% 50%"]);
    expect(at(0.5, 0.2, 1000, 2000, 1)).toBe("50% 0%");
    expect(facePosition(picture(2000, 1000), 1)).toBe("50% 50%");
  });

  test("a page of text is no cover: the next picture is, or the card's words; its page shows them all", () => {
    const [words, seen] = [picture(1200, 630, look({ kind: "words" })), picture(800, 800, look())];
    const both = card("a", { pictures: [words, seen] });
    expect([feedFace(both), feedGallery(both)]).toEqual([seen, [seen, words]]);
    const only = card("b", { pictures: [words] });
    expect([feedFace(only), feedGallery(only)]).toEqual([null, [words]]);
    expect(feedLayout([block("a", [both, only])], 390).tiles.map((one) => Boolean(one.cover))).toEqual([false, true]);
  });

  test("covers of words stand apart where pictures can come between them, and none looks like the two before it", () => {
    const mixed = Array.from({ length: 60 }, (_, i) => card(`m${i}`, (i * 7) % 5 < 2 ? {} : { pictures: [picture(sizes[(i * 5) % 6]![0], sizes[(i * 5) % 6]![1])] }));
    for (const width of [390, 820]) {
      const { tiles } = feedLayout([block("m", mixed)], width);
      const covers = tiles.filter((one) => one.cover);
      covers.forEach((one, i) => { if (i) expect(covers.slice(Math.max(0, i - 2), i).map((other) => other.cover!.design)).not.toContain(one.cover!.design); });
      const under = covers.filter((one) => tiles.some((other) => other.cover && other.x === one.x && other.y < one.y && one.y - (other.y + other.height) <= COLUMNS.gap));
      expect(under.length).toBeLessThanOrEqual(1);
    }
    // With nothing but words they stand under one another all the same, and none is lost.
    expect(feedLayout([block("w", Array.from({ length: 9 }, (_, i) => card(`w${i}`)))], 390).tiles.length).toBe(9);
  });

  test("what is asked for less, read or kept keeps its place and size", () => {
    const cards = many("a", 9);
    const changed = cards.map((one, i) => (i % 2 ? { ...one, less: true, saved: true, read: true } : one));
    expect(at(feedLayout([block("a", changed)], 390))).toEqual(at(feedLayout([block("a", cards)], 390)));
  });

  test("a title stands there whole, in the lines it needs, and the card has room for them and no line besides", () => {
    const { pad, over, under, line } = WORDS.title;
    for (const width of [320, 390, 1180]) {
      for (const headline of ["A kettle", "A kettle that rests at any degree you set and holds it for the hour, with the price"]) {
        const one = feedLayout([block("a", [card("long", { headline, pictures: [picture(1200, 630)] })])], width).tiles[0]!;
        expect(one.title).toBe(textLines(headline, 15, one.width - 2 * pad));
        expect(one.height).toBe(one.face + over + under + one.title * line);
      }
    }
  });

  test("where a system's font breaks a title otherwise, the card makes room for the lines it drew, and what stands under it moves", () => {
    const cards = many("a", 9);
    const counted = feedLayout([block("a", cards)], 390);
    const first = counted.tiles[0]!;
    const drawn = feedLayout([block("a", cards)], 390, 1, counted, new Map([[first.id, first.title + 2]]));
    expect(drawn.tiles[0]!.title).toBe(first.title + 2);
    expect(drawn.tiles[0]!.height).toBe(first.height + 2 * (first.spread ? WORDS.spread : WORDS.title).line);
    for (const one of drawn.tiles) for (const other of drawn.tiles) if (other !== one && other.x === one.x && other.y >= one.y) expect(other.y).toBeGreaterThanOrEqual(one.y + one.height + COLUMNS.gap);
    // The one beside it is as it was, and is not drawn anew.
    expect(drawn.tiles[1]!.x === first.x || first.spread || drawn.tiles[1] === counted.tiles[1]).toBe(true);
    expect(feedLayout([block("a", cards)], 390).tiles[0]!.title).toBe(first.title);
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
