import { coverOf, designOf, em, fitCover, type CoverFit, type Design } from "./cover";
import type { FeedCard, FeedPicture, FeedRow } from "./feed";

/**
 * Where every card of the Feed stands: columns of cards of uneven height, each at an exact place known before anything of it is drawn
 * (a picture's size comes with its card, words are counted into lines here). So nothing moves as pictures load, the columns end level
 * at a day's heading, and a turned phone or a wider window finds the same card again (NSH's List measures its rows as they come in: two
 * of them side by side stood 425 pt apart after a turn).
 */

/** Points at the default text size. `ideal`: the width a card reads well at; `least`: the narrowest, for text at its default size. */
export const COLUMNS = { side: 5, gap: 5, ideal: 232, least: 138, most: 6 } as const;
/**
 * What a cover's shape stays between, width by height. A picture between them stands whole, in its own shape (owner 12-30: most pages
 * give wide ones, and cut they look strange); an upright one loses a little above and below, one still wider stands on its own ground.
 */
export const SHAPES = { tall: 2 / 3, wide: 2.2 } as const;
/**
 * A good wide picture across two columns, with its title large: the first of a day, then after every so many cards, where two columns
 * end about level. One of the next few cards may come first for it. `level`: how far apart the two may end, more for each card it
 * waits; the cards over it take up the rest. `near`: a plain drawing stands so only when none of so many next cards has a photograph.
 */
export const SPREAD = { from: 1.45, to: 2.4, pixels: 800, every: 5, ahead: 4, near: 8, level: { from: 30, each: 6, to: 60 }, late: 260 } as const;
/** The words' sizes and lines: the classes in ui/feed/Tile.tsx draw them so. */
export const WORDS = {
  title: { size: 15, line: 21, pad: 10, over: 8, under: 10 },
  spread: { size: 19, line: 26, pad: 12, over: 10, under: 13 },
  heading: { line: 24, over: 14, under: 8 },
} as const;

export function feedColumns(width: number, scale = 1): number {
  const room = (count: number) => (width - 2 * COLUMNS.side - (count - 1) * COLUMNS.gap) / count;
  let count = Math.min(COLUMNS.most, Math.max(2, Math.round(width / COLUMNS.ideal)));
  while (count > 1 && room(count) < COLUMNS.least * scale) count -= 1;
  return count;
}

/** The shape a picture's cover has, width by height: its own. */
export const feedShape = (picture: FeedPicture): number => Math.min(SHAPES.wide, Math.max(SHAPES.tall, picture.width / picture.height));
/** Whether a cover shows all of a picture with room left beside it, on its own ground: one too wide for any cover. */
export const feedWhole = (picture: FeedPicture): boolean => picture.width / picture.height > SHAPES.wide;

/**
 * Where a picture stands behind its cover (CSS's `object-position`, whose percentages share out what is cut away), so that what
 * matters in it is in the middle of what is left, or as near to it as its edges allow.
 */
export function facePosition(picture: FeedPicture, shape: number): string {
  if (!picture.look) return "50% 50%";
  const own = picture.width / picture.height;
  const share = (middle: number, left: number) => (left >= 0.999 ? 50 : Math.round(Math.min(1, Math.max(0, (middle - left / 2) / (1 - left))) * 100));
  return `${share(picture.look.x, shape / own)}% ${share(picture.look.y, own / shape)}%`;
}

/** What a card shows: its video's still, else its first picture that is one and no page of text; null: its words are its cover. */
export const feedFace = (card: FeedCard): FeedPicture | null => card.film?.still ?? card.pictures.find((one) => one.look?.kind !== "words") ?? null;
/** All its page shows of it, that one first. */
export function feedGallery(card: FeedCard): FeedPicture[] {
  const face = feedFace(card);
  return [...(face ? [face] : []), ...card.pictures.filter((one) => one !== face)];
}

/** How many lines a text takes: words stay whole, wide characters break anywhere but before a closing mark. */
export function textLines(text: string, size: number, room: number): number {
  const parts = text.trim().match(/[\u0021-\u024F\u0370-\u052F\u2010-\u2027]+|\s+|[^]/gu) ?? [];
  const full = room / size;
  let lines = 1;
  let at = 0;
  for (const part of parts) {
    const wide = [...part].reduce((sum, char) => sum + em(char), 0);
    if (!part.trim()) {
      at += wide;
      continue;
    }
    if (at + wide > full && at > 0) {
      lines += 1;
      // A closing mark never begins a line: it takes the character before it along.
      at = /^[，。、；：！？）》」』”’…]/.test(part) ? 1 : 0;
    }
    at += wide;
    while (at > full) {
      lines += 1;
      at -= full;
    }
  }
  return lines;
}

export type FeedTile = {
  id: string;
  row: FeedRow;
  x: number;
  y: number;
  width: number;
  height: number;
  /** The cover's height. */
  face: number;
  /** The lines its title stands in, all of it. */
  title: number;
  /** It stands across two columns. */
  spread: boolean;
  /** The cover of words, on a card with no picture to show. */
  cover: CoverFit | null;
};
export type FeedHeading = { id: string; y: number; text: string };
/** `width` is the page's it was made for. */
export type FeedLayout = { tiles: FeedTile[]; headings: FeedHeading[]; width: number; height: number; columns: number };
/** Cards that stand together: a day's, under its name. */
export type FeedBlock = { id: string; heading: string; rows: FeedRow[] };

type Room = Pick<FeedTile, "width" | "height" | "face" | "title" | "spread" | "cover">;
/** The room each card was counted to take, by width, text size and design: marked read, the others' words are not counted again. */
const rooms = new WeakMap<FeedCard, Map<string, Room>>();
function roomOf(row: FeedRow, width: number, scale: number, design: Design | null, spread = false): Room {
  if (row.kind === "more") return measure(row, width, scale, design, spread);
  const known = rooms.get(row.card) ?? new Map<string, Room>();
  const key = `${width} ${scale} ${design ?? ""} ${spread}`;
  const room = known.get(key) ?? measure(row, width, scale, design, spread);
  // A window that is being drawn wider asks for every width on its way.
  if (known.size > 8) known.clear();
  rooms.set(row.card, known.set(key, room));
  return room;
}

function measure(row: FeedRow, width: number, scale: number, design: Design | null, spread: boolean): Room {
  if (row.kind === "more") {
    const title = textLines(moreWords(row), MORE.size * scale, width - MORE.beside);
    return { width, height: moreHeight(title, scale), face: 0, title, spread, cover: null };
  }
  const { size, line, pad, over, under } = spread ? WORDS.spread : WORDS.title;
  const cover = design ? fitCover(coverOf(row.card), design, width) : null;
  const face = cover?.height ?? Math.round(width / feedShape(feedFace(row.card)!));
  const title = textLines(row.card.headline, size * scale, width - 2 * pad);
  return { width, face, title, spread, cover, height: Math.round(face + title * line * scale + over + under) };
}

/** That room with as many lines as the title turned out to take. */
function drawnRoom(row: FeedRow, room: Room, scale: number, lines: number | undefined): Room {
  if (!lines || lines === room.title) return room;
  return { ...room, title: lines, height: row.kind === "more" ? moreHeight(lines, scale) : Math.round(room.height + (lines - room.title) * (room.spread ? WORDS.spread : WORDS.title).line * scale) };
}
const moreHeight = (lines: number, scale: number): number => Math.round(Math.max(44, lines * MORE.line * scale + 16));

/** What the row of a result's other things says, its size and line, and the room beside it. */
export const moreWords = (row: Extract<FeedRow, { kind: "more" }>): string => `${row.count} more in ${row.from.title}`;
export const MORE = { size: 13, line: 18, beside: 38 } as const;

const sameRow = (a: FeedTile["row"], b: FeedTile["row"]): boolean =>
  a.kind === "card" ? b.kind === "card" && a.card === b.card && a.read === b.read : b.kind === "more" && a.count === b.count && a.from === b.from;

const wordy = (row: FeedBlock["rows"][number] | undefined): boolean => row?.kind === "card" && !feedFace(row.card);
/** A cover of words goes this far below the shortest column rather than under or beside another one. */
const SHY = { under: 260, beside: 110 } as const;
/** So many cards may step in before one. */
const STEP_IN = 3;

/** A picture that carries two columns: wide, and with enough to show there. */
function carries(row: FeedRow): boolean {
  const face = row.kind === "card" ? feedFace(row.card) : null;
  const shape = face ? face.width / face.height : 0;
  return face !== null && face.width >= SPREAD.pixels && shape >= SPREAD.from && shape <= SPREAD.to;
}

/** A drawing, a chart or a logo on one colour: large, it has little more to show. */
const plain = (row: FeedRow): boolean => row.kind === "card" && feedFace(row.card)?.look?.plain === true;

/** Where a card goes: its column, the first of two for one that stands across them. */
type Seat = { row: FeedRow; column: number; room: Room };

/**
 * The cards of a block, the newest first and each in the column that is shortest there. Only covers of words stand apart: one
 * would sooner take the next column, or let the next picture go first, than stand under or beside another. Now and then
 * a picture stands across two columns (SPREAD). It goes by the lines as they are counted, not as they were drawn: no card changes its
 * column once it is there.
 */
function seatsOf(rows: readonly FeedRow[], columns: number, wide: number, scale: number): Seat[] {
  const { gap } = COLUMNS;
  const ends = Array.from({ length: columns }, () => 0);
  /** Each column's last card, if its cover is words: where that cover begins and ends. */
  const last: ({ from: number; to: number } | null)[] = ends.map(() => null);
  /** Whether a column has cards since a picture last stood across it, to take up what it lacks. */
  const bare = ends.map(() => true);
  const designs: Design[] = [];
  const seats: Seat[] = [];
  const left = [...rows];
  let waited = 0;
  let since: number = SPREAD.every;
  const place = (row: FeedRow) => {
    const low = Math.min(...ends);
    if (!wordy(row)) return { column: ends.indexOf(low), crowded: false };
    const costs = ends.map((end, column) => {
      const beside = [column - 1, column + 1].some((other) => last[other] && last[other]!.to > end + 40);
      return { column, crowded: Boolean(last[column]) || beside, cost: end - low + (last[column] ? SHY.under : 0) + (beside ? SHY.beside : 0) };
    });
    return costs.reduce((best, one) => (one.cost < best.cost ? one : best));
  };
  /** The next few; the first alone once it let enough others go first. */
  const near = (count: number) => left.slice(0, waited < STEP_IN ? count : 1);
  const heightOf = (row: FeedRow) => roomOf(row, wide, scale, wordy(row) ? "tint" : null).height + gap;
  const level = () => Math.min(SPREAD.level.to, SPREAD.level.from + SPREAD.level.each * Math.max(0, since - SPREAD.every));
  /** Of the next few, the one to begin with so that two columns are level soonest: after it alone, or with one or two more. */
  const leveller = (): number => {
    const few = near(SPREAD.ahead);
    let best = { index: -1, steps: 9, off: 0 };
    const go = (some: readonly FeedRow[], at: number, off: number, steps: number, index: number) => {
      const next = Math.abs(off - heightOf(some[at]!));
      if (next <= level() && (steps < best.steps || (steps === best.steps && next < best.off))) best = { index, steps, off: next };
      if (steps < 3 && steps < best.steps) {
        const rest = some.filter((_, i) => i !== at);
        rest.forEach((_, i) => go(rest, i, next, steps + 1, index));
      }
    };
    few.forEach((row, i) => (wordy(row) && place(row).crowded) || go(few, i, Math.abs(ends[0]! - ends[1]!), 1, i));
    return best.index;
  };
  while (left.length) {
    const due = columns > 1 && since >= SPREAD.every;
    // A photograph rather than a plain drawing: that one only with no photograph a little further on.
    const few = due && left.length > 1 ? near(SPREAD.ahead) : [];
    const photograph = few.findIndex((row) => carries(row) && !plain(row));
    const wider = photograph < 0 && !left.slice(0, SPREAD.near).some((row) => carries(row) && !plain(row)) ? few.findIndex(carries) : photograph;
    if (wider >= 0) {
      const low = Math.min(...ends);
      const pair = ends.slice(1).map((end, column) => ({ column, top: Math.max(end, ends[column]!), off: Math.abs(end - ends[column]!) }))
        .filter((one) => one.off <= level() && [one.column, one.column + 1].every((column) => !bare[column] || ends[column] === one.top) && one.top - low <= SPREAD.late).sort((a, b) => a.top - b.top)[0];
      if (pair) {
        const [row] = left.splice(wider, 1) as [FeedRow];
        const room = roomOf(row, wide * 2 + gap, scale, null, true);
        seats.push({ row, column: pair.column, room });
        ends[pair.column] = ends[pair.column + 1] = pair.top + room.height + gap;
        last[pair.column] = last[pair.column + 1] = null;
        bare[pair.column] = bare[pair.column + 1] = true;
        since = 0;
        waited = wider ? waited + 1 : 0;
        continue;
      }
    }
    let at = 0;
    // A picture waits for two columns to be level: the next card is one that makes them so.
    if (columns === 2 && since >= SPREAD.every - 2 && left.slice(1, 2 + SPREAD.ahead).some(carries)) at = Math.max(0, leveller());
    let seat = place(left[at]!);
    if (!at && seat.crowded && waited < STEP_IN) {
      const next = near(STEP_IN + 1).findIndex((row, i) => i > 0 && row.kind === "card" && !wordy(row));
      if (next > 0) {
        at = next;
        seat = place(left[at]!);
      }
    }
    waited = at ? waited + 1 : 0;
    const [row] = left.splice(at, 1) as [FeedRow];
    const design = row.kind === "card" && wordy(row) ? designOf(coverOf(row.card), designs) : null;
    if (design) designs.push(design);
    const { column } = seat;
    const room = roomOf(row, wide, scale, design);
    seats.push({ row, column, room });
    last[column] = design ? { from: ends[column]!, to: ends[column]! + room.face } : null;
    ends[column] = ends[column]! + room.height + gap;
    bare[column] = false;
    since += 1;
  }
  return seats;
}

/**
 * Every card at its place. A heading stands across all columns, and so does a wide picture across its two: what the shorter one lacks
 * its cards since the last such picture take up between them. A card that is as it was in `before` is the same object: nothing of it is
 * drawn anew. `drawn` are the lines a title turned out to take, by card, where the system's font did not break it as it was counted here.
 */
export function feedLayout(blocks: readonly FeedBlock[], width: number, scale = 1, before?: FeedLayout, drawn?: ReadonlyMap<string, number>): FeedLayout {
  const was = new Map(before?.tiles.map((one) => [one.id, one]));
  const columns = feedColumns(width, scale);
  const { side, gap } = COLUMNS;
  const wide = Math.floor((width - 2 * side - (columns - 1) * gap) / columns);
  const tiles: FeedTile[] = [];
  const headings: FeedHeading[] = [];
  let top = 0;
  for (const block of blocks) {
    if (!block.rows.length) continue;
    if (block.heading) {
      const { over, line, under } = WORDS.heading;
      headings.push({ id: block.id, y: top + over, text: block.heading });
      top += Math.round(over + line * scale + under);
    }
    const ends = Array.from({ length: columns }, () => top);
    /** Each column's cards since a picture last stood across it. */
    const runs: FeedTile[][] = ends.map(() => []);
    for (const { row, column, room: counted } of seatsOf(block.rows, columns, wide, scale)) {
      const room = drawnRoom(row, counted, scale, drawn?.get(row.id));
      const y = room.spread ? Math.max(ends[column]!, ends[column + 1]!) : ends[column]!;
      const tile: FeedTile = { id: row.id, row, x: side + column * (wide + gap), y, ...room };
      if (room.spread) {
        for (const one of [column, column + 1]) {
          const run = runs[one]!;
          const lacks = y - ends[one]!;
          run.forEach((over, i) => {
            over.y += Math.round((lacks * i) / run.length);
            over.height += Math.round((lacks * (i + 1)) / run.length) - Math.round((lacks * i) / run.length);
          });
          runs[one] = [];
          ends[one] = y + room.height + gap;
        }
      } else {
        runs[column]!.push(tile);
        ends[column] = y + room.height + gap;
      }
      tiles.push(tile);
    }
    top = Math.max(...ends);
  }
  const kept = tiles.map((next) => {
    const old = was.get(next.id);
    return old && old.x === next.x && old.y === next.y && old.width === next.width && old.height === next.height && old.title === next.title && old.cover === next.cover && sameRow(old.row, next.row) ? old : next;
  });
  return { tiles: kept, headings, width, height: top, columns };
}

/** The cards between two heights of the page. */
export const tilesBetween = (layout: FeedLayout, from: number, to: number): FeedTile[] => layout.tiles.filter((one) => one.y < to && one.y + one.height > from);

const kindOf = (tile: FeedTile): string => (tile.row.kind === "more" ? "more" : tile.row.card.less ? "less" : tile.row.card.film ? "film" : tile.spread ? "spread" : feedFace(tile.row.card) ? "picture" : "words");
/** So many seats more than show, for each kind of card to find one of its own. */
const SPARE = 8;
/**
 * The cards that are drawn, by their seats: one that shows keeps its seat, one that comes takes the seat of one gone by, of its own
 * kind if there is one, so that scrolling makes no card anew. A seat nobody needs keeps its card where it stands.
 */
export function feedSeats(before: readonly (FeedTile | null)[], layout: FeedLayout, near: readonly FeedTile[]): (FeedTile | null)[] {
  const wanted = new Set(near.map((one) => one.id));
  const known = new Map(layout.tiles.map((one) => [one.id, one]));
  const seats = before.map((one) => (one && known.get(one.id)) || null);
  const seated = new Set(seats.flatMap((one) => (one ? [one.id] : [])));
  for (const one of near) {
    if (seated.has(one.id)) continue;
    const free = seats.flatMap((other, seat) => (other && wanted.has(other.id) ? [] : [seat]));
    const seat = free.find((at) => seats[at] && kindOf(seats[at]!) === kindOf(one)) ?? free.find((at) => !seats[at]) ?? (seats.length < near.length + SPARE ? seats.length : (free[0] ?? seats.length));
    seats[seat] = one;
  }
  return seats;
}

/** What is held on to when the columns change (a turn, a wider window): the first card that shows, and how much of it had gone by. */
export function feedAnchor(layout: FeedLayout, y: number): { id: string; past: number } | null {
  const first = layout.tiles.filter((one) => one.y + one.height > y).sort((a, b) => a.y - b.y || a.x - b.x)[0];
  return first && y > 0 ? { id: first.id, past: Math.min(1, Math.max(0, (y - first.y) / first.height)) } : null;
}
export function anchorTop(layout: FeedLayout, anchor: { id: string; past: number }): number | null {
  const one = layout.tiles.find((tile) => tile.id === anchor.id);
  return one ? one.y + one.height * anchor.past : null;
}

const dayOf = (at: string): string => {
  const day = new Date(at);
  return Number.isNaN(day.getTime()) ? "" : `${day.getFullYear()}-${day.getMonth() + 1}-${day.getDate()}`;
};
/** "Today", "Yesterday", "Dec 28". */
export function feedDay(at: string, now: number): string {
  const day = new Date(at);
  if (Number.isNaN(day.getTime())) return "";
  const today = new Date(now);
  const days = Math.round((new Date(today.getFullYear(), today.getMonth(), today.getDate()).getTime() - new Date(day.getFullYear(), day.getMonth(), day.getDate()).getTime()) / 86_400_000);
  if (days <= 0) return "Today";
  return days === 1 ? "Yesterday" : day.toLocaleDateString("en-US", { month: "short", day: "numeric", ...(day.getFullYear() === today.getFullYear() ? {} : { year: "numeric" }) });
}

/**
 * The stream's rows as blocks: a day's cards under its name. A round in `apart` (it came while the page was open) stands in a block of
 * its own over the day's others: what is there already keeps its column.
 */
export function feedBlocks(rows: readonly FeedRow[], options: { now: number; apart?: ReadonlySet<string>; plain?: boolean }): FeedBlock[] {
  const blocks: (FeedBlock & { day: string; round: string })[] = [];
  for (const row of rows) {
    const day = options.plain ? "" : dayOf(row.at);
    const round = options.apart?.has(row.round) ? row.round : "";
    const last = blocks.at(-1);
    if (last && last.day === day && last.round === round) last.rows.push(row);
    else blocks.push({ id: `${day}|${round}`, day, round, heading: options.plain || last?.day === day ? "" : feedDay(row.at, options.now), rows: [row] });
  }
  return blocks.map(({ id, heading, rows: held }) => ({ id, heading, rows: held }));
}
