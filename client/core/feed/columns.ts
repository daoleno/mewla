import type { FeedCard, FeedPicture, FeedRow } from "./feed";

/**
 * Where every card of the Feed stands: columns of cards of uneven height, each at an exact place known before anything of it is drawn
 * (a picture's size comes with its card, words are counted into lines here). So nothing moves as pictures load, the columns end level
 * at a day's heading, and a turned phone or a wider window finds the same card again (NSH's List measures its rows as they come in: two
 * of them side by side stood 425 pt apart after a turn).
 */

/** Points at the default text size. `ideal`: the width a card reads well at; `least`: the narrowest, for text at its default size. */
export const COLUMNS = { side: 6, gap: 6, ideal: 232, least: 138, most: 6 } as const;
/** A picture keeps its own shape between these, width by height; only a taller or a wider one is trimmed to them. */
export const SHAPES = { tall: 3 / 4, wide: 2 } as const;
/** The words' sizes and lines: the classes in ui/feed/Tile.tsx draw them so. */
export const WORDS = {
  pad: 10,
  // `most` is for a text far over what the writer keeps to (daemon/feed/writer.md); what it writes stands whole.
  title: { size: 15, line: 20, most: 10 },
  why: { size: 13, line: 18, most: 20 },
  /** A card without a picture: its headline is the cover, clear of the marks in its corner by `over`, and high enough for a card taken away (`least`). */
  cover: { size: 20, line: 26, most: 14, pad: 14, over: 22, least: 72 },
  /** Between the title and the description. */
  gaps: { why: 3 },
  heading: { line: 24, over: 14, under: 8 },
} as const;

export function feedColumns(width: number, scale = 1): number {
  const room = (count: number) => (width - 2 * COLUMNS.side - (count - 1) * COLUMNS.gap) / count;
  let count = Math.min(COLUMNS.most, Math.max(2, Math.round(width / COLUMNS.ideal)));
  while (count > 1 && room(count) < COLUMNS.least * scale) count -= 1;
  return count;
}

/** The shape a picture is drawn in, width by height. */
export const feedShape = (picture: FeedPicture): number => Math.min(SHAPES.wide, Math.max(SHAPES.tall, picture.width / picture.height));

/** What a card shows first: its video's still, else its first picture. */
export const feedFace = (card: FeedCard): FeedPicture | null => card.film?.still ?? card.pictures[0] ?? null;

const FULL = /[\u1100-\u115F\u2E80-\u303E\u3041-\uA4CF\uAC00-\uD7A3\uF900-\uFAFF\uFE30-\uFE6F\uFF00-\uFF60\uFFE0-\uFFE6]|[\uD83C-\uDBFF]/;
/** A character's width in its text's size, on the generous side of the system fonts: too few lines would cut words, one too many only leaves a gap. */
function em(char: string): number {
  if (FULL.test(char)) return 1;
  if (/[“”‘’…—]/.test(char)) return 1;
  if (/[ .,:;'|!ijl]/.test(char)) return 0.31;
  if (/[frtI()[\]/-]/.test(char)) return 0.42;
  if (/[mwMW%@]/.test(char)) return 0.94;
  if (/[A-Z&]/.test(char)) return 0.72;
  return 0.6;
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
  row: Extract<FeedRow, { kind: "card" | "more" }>;
  x: number;
  y: number;
  width: number;
  height: number;
  /** The picture's height, or the text cover's. */
  face: number;
  /** The lines its title and its description stand in. */
  title: number;
  why: number;
};
export type FeedHeading = { id: string; y: number; text: string };
export type FeedLayout = { tiles: FeedTile[]; headings: FeedHeading[]; height: number; columns: number };
/** Cards that stand together: a day's, under its name. */
export type FeedBlock = { id: string; heading: string; rows: Extract<FeedRow, { kind: "card" | "more" }>[] };

type Room = Pick<FeedTile, "width" | "height" | "face" | "title" | "why">;
/** The room each card takes at the width it was last asked for: marked read, the others' words are not counted again. */
const rooms = new WeakMap<FeedCard, { scale: number; room: Room }>();
function roomOf(row: FeedBlock["rows"][number], width: number, scale: number): Room {
  const known = row.kind === "card" ? rooms.get(row.card) : undefined;
  if (known && known.room.width === width && known.scale === scale) return known.room;
  const room = measure(row, width, scale);
  if (row.kind === "card") rooms.set(row.card, { scale, room });
  return room;
}

function measure(row: FeedBlock["rows"][number], width: number, scale: number): Room {
  const own = { width };
  if (row.kind === "more") return { ...own, height: Math.round(Math.max(44, 2 * WORDS.why.line * scale + 16)), face: 0, title: 2, why: 0 };
  const { pad, title, why, cover, gaps } = WORDS;
  const picture = feedFace(row.card);
  const lines = (text: string, words: { size: number; most: number }, inset: number) => (text ? Math.min(words.most, textLines(text, words.size * scale, width - 2 * inset)) : 0);
  const titled = picture ? lines(row.card.headline, title, pad) : lines(row.card.headline, cover, cover.pad);
  const told = lines(row.card.why, why, pad);
  const face = Math.round(picture ? width / feedShape(picture) : Math.max(cover.least, titled * cover.line * scale + 2 * cover.over));
  const words = (picture ? titled * title.line * scale : 0) + (told ? told * why.line * scale + (picture ? gaps.why : 0) : 0);
  return { ...own, face, title: titled, why: told, height: Math.round(face + (words ? words + 2 * pad : 0)) };
}

const sameRow = (a: FeedTile["row"], b: FeedTile["row"]): boolean =>
  a.kind === "card" ? b.kind === "card" && a.card === b.card && a.read === b.read : b.kind === "more" && a.count === b.count && a.from === b.from;

/**
 * The cards of each block, the newest first and each in the column that is shortest there, so no card begins above one that came after
 * it. A heading stands across all columns, level. A card that is as it was in `before` is the same object: nothing of it is drawn anew.
 */
export function feedLayout(blocks: readonly FeedBlock[], width: number, scale = 1, before?: FeedLayout): FeedLayout {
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
    for (const row of block.rows) {
      const column = ends.indexOf(Math.min(...ends));
      const room = roomOf(row, wide, scale);
      const next: FeedTile = { id: row.id, row, x: side + column * (wide + gap), y: ends[column]!, ...room };
      const old = was.get(row.id);
      tiles.push(old && old.x === next.x && old.y === next.y && old.width === next.width && old.height === next.height && sameRow(old.row, row) ? old : next);
      ends[column] = ends[column]! + room.height + gap;
    }
    top = Math.max(...ends);
  }
  return { tiles, headings, height: top, columns };
}

/** The cards between two heights of the page. */
export const tilesBetween = (layout: FeedLayout, from: number, to: number): FeedTile[] => layout.tiles.filter((one) => one.y < to && one.y + one.height > from);

const kindOf = (tile: FeedTile): string => (tile.row.kind === "more" ? "more" : tile.row.card.less ? "less" : tile.row.card.film ? "film" : feedFace(tile.row.card) ? "picture" : "words");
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
    if (row.kind === "line") continue;
    const day = options.plain ? "" : dayOf(row.at);
    const round = options.apart?.has(row.round) ? row.round : "";
    const last = blocks.at(-1);
    if (last && last.day === day && last.round === round) last.rows.push(row);
    else blocks.push({ id: `${day}|${round}`, day, round, heading: options.plain || last?.day === day ? "" : feedDay(row.at, options.now), rows: [row] });
  }
  return blocks.map(({ id, heading, rows: held }) => ({ id, heading, rows: held }));
}
