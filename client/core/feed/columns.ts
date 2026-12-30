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
/** What a cover's shape stays between, width by height: from upright to a little wide. */
export const SHAPES = { tall: 3 / 4, wide: 4 / 3 } as const;
/** The words' sizes and lines: the classes in ui/feed/Tile.tsx draw them so. */
export const WORDS = {
  title: { size: 15, line: 21, pad: 10, over: 8, under: 10 },
  heading: { line: 24, over: 14, under: 8 },
} as const;

export function feedColumns(width: number, scale = 1): number {
  const room = (count: number) => (width - 2 * COLUMNS.side - (count - 1) * COLUMNS.gap) / count;
  let count = Math.min(COLUMNS.most, Math.max(2, Math.round(width / COLUMNS.ideal)));
  while (count > 1 && room(count) < COLUMNS.least * scale) count -= 1;
  return count;
}

/** The shape a picture's cover has, width by height. */
export const feedShape = (picture: FeedPicture): number => Math.min(SHAPES.wide, Math.max(SHAPES.tall, picture.look?.shape ?? picture.width / picture.height));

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
  /** The cover of words, on a card with no picture to show. */
  cover: CoverFit | null;
};
export type FeedHeading = { id: string; y: number; text: string };
export type FeedLayout = { tiles: FeedTile[]; headings: FeedHeading[]; height: number; columns: number };
/** Cards that stand together: a day's, under its name. */
export type FeedBlock = { id: string; heading: string; rows: FeedRow[] };

type Room = Pick<FeedTile, "width" | "height" | "face" | "title" | "cover">;
/** The room each card takes at the width it was last asked for: marked read, the others' words are not counted again. */
const rooms = new WeakMap<FeedCard, { scale: number; drawn: number | undefined; room: Room }>();
function roomOf(row: FeedBlock["rows"][number], width: number, scale: number, design: Design | null, drawn?: number): Room {
  const known = row.kind === "card" ? rooms.get(row.card) : undefined;
  if (known && known.room.width === width && known.scale === scale && known.drawn === drawn && (known.room.cover?.design ?? null) === design) return known.room;
  const room = measure(row, width, scale, design, drawn);
  if (row.kind === "card") rooms.set(row.card, { scale, drawn, room });
  return room;
}

function measure(row: FeedBlock["rows"][number], width: number, scale: number, design: Design | null, drawn?: number): Room {
  if (row.kind === "more") {
    const title = drawn ?? textLines(moreWords(row), MORE.size * scale, width - MORE.beside);
    return { width, height: Math.round(Math.max(44, title * MORE.line * scale + 16)), face: 0, title, cover: null };
  }
  const { size, line, pad, over, under } = WORDS.title;
  const cover = design ? fitCover(coverOf(row.card), design, width) : null;
  const face = cover?.height ?? Math.round(width / feedShape(feedFace(row.card)!));
  const title = drawn ?? textLines(row.card.headline, size * scale, width - 2 * pad);
  return { width, face, title, cover, height: Math.round(face + title * line * scale + over + under) };
}

/** What the row of a result's other things says, its size and line, and the room beside it. */
export const moreWords = (row: Extract<FeedRow, { kind: "more" }>): string => `${row.count} more in ${row.from.title}`;
export const MORE = { size: 13, line: 18, beside: 38 } as const;

const sameRow = (a: FeedTile["row"], b: FeedTile["row"]): boolean =>
  a.kind === "card" ? b.kind === "card" && a.card === b.card && a.read === b.read : b.kind === "more" && a.count === b.count && a.from === b.from;

const wordy = (row: FeedBlock["rows"][number] | undefined): boolean => row?.kind === "card" && !feedFace(row.card);
/** A cover of words goes this far below the shortest column rather than under or beside another one. */
const SHY = { under: 260, beside: 110 } as const;
/** So many cards of its round may step in before one. */
const STEP_IN = 3;

/**
 * The cards of each block, the newest first and each in the column that is shortest there. Only covers of words stand apart: one
 * would sooner take the next column, or let the next picture of its round go first, than stand under or beside another.
 * A heading stands across all columns, level. A card that is as it was in `before` is the same object: nothing of it is drawn anew.
 * `drawn` are the lines a title turned out to take, by card, where the system's font did not break it as it was counted here.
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
    /** Each column's last card, if its cover is words: where that cover begins and ends. */
    const last: ({ from: number; to: number } | null)[] = ends.map(() => null);
    const designs: Design[] = [];
    const left = [...block.rows];
    let waited = 0;
    while (left.length) {
      let at = 0;
      const place = (row: FeedBlock["rows"][number]) => {
        const low = Math.min(...ends);
        if (!wordy(row)) return { column: ends.indexOf(low), crowded: false };
        const costs = ends.map((end, column) => {
          const beside = [column - 1, column + 1].some((other) => last[other] && last[other]!.to > end + 40);
          return { column, crowded: Boolean(last[column]) || beside, cost: end - low + (last[column] ? SHY.under : 0) + (beside ? SHY.beside : 0) };
        });
        return costs.reduce((best, one) => (one.cost < best.cost ? one : best));
      };
      let seat = place(left[0]!);
      if (seat.crowded && waited < STEP_IN) {
        const next = left.findIndex((row, i) => i > 0 && i <= STEP_IN && row.kind === "card" && row.round === (left[0] as FeedTile["row"]).round && !wordy(row));
        if (next > 0) {
          at = next;
          seat = place(left[at]!);
        }
      }
      waited = at ? waited + 1 : 0;
      const [row] = left.splice(at, 1) as [FeedBlock["rows"][number]];
      const { column } = seat;
      const design = row.kind === "card" && wordy(row) ? designOf(coverOf(row.card), designs) : null;
      if (design) designs.push(design);
      const room = roomOf(row, wide, scale, design, drawn?.get(row.id));
      const y = ends[column]!;
      const next: FeedTile = { id: row.id, row, x: side + column * (wide + gap), y, ...room };
      const old = was.get(row.id);
      tiles.push(old && old.x === next.x && old.y === next.y && old.width === next.width && old.height === next.height && old.title === next.title && old.cover === next.cover && sameRow(old.row, row) ? old : next);
      ends[column] = y + room.height + gap;
      last[column] = design ? { from: y, to: y + room.face } : null;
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
    const day = options.plain ? "" : dayOf(row.at);
    const round = options.apart?.has(row.round) ? row.round : "";
    const last = blocks.at(-1);
    if (last && last.day === day && last.round === round) last.rows.push(row);
    else blocks.push({ id: `${day}|${round}`, day, round, heading: options.plain || last?.day === day ? "" : feedDay(row.at, options.now), rows: [row] });
  }
  return blocks.map(({ id, heading, rows: held }) => ({ id, heading, rows: held }));
}
