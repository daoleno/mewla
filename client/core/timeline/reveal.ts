/**
 * The pace a streaming reply's words appear at (owner 12-04: 「不是打字机的那种流畅的流式输出效果，而是一段一段的」).
 * The computer sends a reply's growth a few times a second, each a run of words; shown as it comes, the text jumps
 * a run at a time. A Reveal keeps a little of what arrived in hand (about TARGET_LAG) and lets it out every frame
 * at the rate the reply is being written, so the text grows steadily, a few characters a frame.
 *
 * It never shows what the reply did not say (what shows is always a prefix of the text it was given), it stops only
 * where the Markdown drawn so far will not change shape when the next characters come (safeRevealEnd), and it lets
 * all of a finished reply out within FINISH seconds. Time is the caller's (seconds), so it runs the same in a test.
 * A card's block (```mewla-ui, or what Brain asks: ```mewla-ask) is not typed out: the card draws it as it comes, so once its fence line shows, all of
 * the block that arrived shows with it.
 */
import { isCardLanguage } from "../genui/card";
import { isAskLanguage } from "./asks";

/** How much arrived text, in seconds of the reply's own pace, is kept in hand to smooth the computer's bursts. */
export const TARGET_LAG = 0.45;
/** The longest the shown text may trail what arrived. */
export const MAX_LAG = 1;
/**
 * A finished reply's rest is out within this long: about what is still in hand when its final text lands (the
 * computer's half-second hold-back plus TARGET_LAG), so the end keeps the reply's pace instead of rushing out.
 */
export const FINISH = 0.9;
/** The slowest pace, in characters a second (a reply's first words, before its pace is known). */
export const MIN_RATE = 40;
/** What shows at once when a row is first seen mid-reply (a thread opened while Brain writes): more is not typed out again. */
export const FIRST_SIGHT_TYPED = 600;

export type Reveal = {
  /** All the text that arrived. */
  target: string;
  /** How much of it shows (UTF-16 units, at a safe end). */
  shown: number;
  /** Fractional characters owed to the next frame. */
  carry: number;
  /** The reply's pace: characters a second, from the text's growth. */
  rate: number;
  /** When the target last grew. */
  grewAt: number;
  /** When the last frame was let out. */
  steppedAt: number;
  /** The reply is finished: let the rest out within FINISH. */
  done: boolean;
  /** When it was seen finished. */
  doneAt: number;
};

/** A row first seen: mid-reply, its first FIRST_SIGHT_TYPED characters are typed out, the rest of what arrived shows at once. */
export function startReveal(text: string, now: number, streaming: boolean): Reveal {
  const shown = streaming ? safeRevealEnd(text, Math.max(0, text.length - FIRST_SIGHT_TYPED)) : text.length;
  return { target: text, shown, carry: 0, rate: 0, grewAt: now, steppedAt: now, done: !streaming, doneAt: now };
}

/** The row's text now. A text that is not the one held grown restarts from what the two share. */
export function updateReveal(state: Reveal, text: string, now: number, streaming: boolean): Reveal {
  // Once finished it stays finished; the final row takes the live one's place with the same text.
  if (text === state.target) return state.done || streaming ? state : { ...state, done: true, doneAt: now };
  let shown = state.shown;
  if (!text.startsWith(state.target.slice(0, shown))) shown = safeRevealEnd(text, commonPrefix(text, state.target.slice(0, shown)), !streaming);
  let rate = state.rate;
  let grewAt = state.grewAt;
  if (text.length > state.target.length && text.startsWith(state.target)) {
    const added = text.length - state.target.length;
    const took = Math.max(0.05, now - state.grewAt);
    const sample = added / took;
    rate = rate === 0 ? sample : rate * 0.7 + sample * 0.3;
    grewAt = now;
  }
  const done = state.done || !streaming;
  return { ...state, target: text, shown: Math.min(shown, text.length), rate, grewAt, done, doneAt: state.done ? state.doneAt : now };
}

/** Lets out one frame's characters; the state itself when nothing changes. */
export function stepReveal(state: Reveal, now: number): Reveal {
  const through = throughCardBlock(state.target, state.shown);
  if (through > state.shown) return { ...state, shown: through, carry: 0, steppedAt: now };
  const dt = Math.max(0, Math.min(0.25, now - state.steppedAt));
  const backlog = state.target.length - state.shown;
  if (backlog <= 0) return state.steppedAt === now ? state : { ...state, steppedAt: now, carry: 0 };
  const pace = Math.max(MIN_RATE, state.rate);
  // Faster while more than TARGET_LAG of text is in hand, slower while less: the steady rate is the reply's own.
  let rate = pace * clamp(backlog / (pace * TARGET_LAG), 0.6, 4);
  if (backlog / rate > MAX_LAG) rate = backlog / MAX_LAG;
  if (state.done) rate = Math.max(rate, backlog / Math.max(1 / 60, FINISH - (now - state.doneAt)));
  const want = state.carry + rate * dt;
  const step = Math.floor(want);
  if (step <= 0) return { ...state, carry: want, steppedAt: now };
  const end = nextRevealEnd(state.target, state.shown, Math.min(state.target.length, state.shown + step), state.done);
  // Nothing safe to let out yet (what arrived ends inside `**` or a list marker): what is owed is not saved up, or
  // it would come out in one frame once the next words arrive (12-04 desktop: 123 characters at once).
  if (end <= state.shown) return { ...state, carry: Math.min(want, 1), steppedAt: now };
  return { ...state, shown: throughCardBlock(state.target, end), carry: Math.max(0, want - (end - state.shown)), steppedAt: now };
}

const FENCE_LINE = /^ {0,3}(`{3,}|~{3,})\s*([A-Za-z0-9_+-]*)/;

/**
 * Where showing up to `at` lets out to: past the whole of a card's block when `at` is inside it (from the end of its
 * fence line on), the end of what arrived of it while it is still open; else `at`.
 */
export function throughCardBlock(text: string, at: number): number {
  let open: { mark: string; card: boolean; body: number } | null = null;
  let start = 0;
  while (start < text.length) {
    const nl = text.indexOf("\n", start);
    const end = nl < 0 ? text.length : nl;
    const line = text.slice(start, end);
    const fence = FENCE_LINE.exec(line);
    if (!open) {
      // The fence line counts once it is whole (its language may still be growing).
      if (fence && nl >= 0) open = { mark: fence[1]!, card: isCardLanguage(fence[2]) || isAskLanguage(fence[2]), body: nl + 1 };
    } else if (fence && fence[1]![0] === open.mark[0] && fence[1]!.length >= open.mark.length && line.trim() === fence[1]) {
      if (open.card && at >= open.body && at < end) return end;
      open = null;
    }
    if (start > at && !open) return at;
    start = end + 1;
  }
  return open?.card && at >= open.body && at < text.length ? text.length : at;
}

/**
 * The end a frame lets out to: the safe end at `want`, or, when that falls back to where the text already shows (the
 * frame ends inside a line that is only `|---|` so far), the first safe end after it, so a marker line comes out whole.
 */
function nextRevealEnd(text: string, shown: number, want: number, complete: boolean): number {
  const end = safeRevealEnd(text, want, complete);
  if (end > shown) return end;
  for (let at = want + 1; at <= text.length; at += 1) {
    const next = safeRevealEnd(text, at, complete);
    if (next > shown) return next;
  }
  return shown;
}

/** What shows now. */
export function revealedText(state: Reveal): string {
  return state.target.slice(0, state.shown);
}

/** Every arrived character shows. */
export function revealCaughtUp(state: Reveal): boolean {
  return state.shown >= state.target.length;
}

// A line that is only the start of a block marker so far: `-`, `*`, `+`, `>`, `#`s, `1.`, `|`, `---`, `===`, a fence's
// backticks or tildes. Shown, a paragraph above it can turn into a heading (`Text\n-` is a setext heading) and back.
// A code fence's opening line: it shows once whole ("```m" may yet be "```mermaid", drawn only once final).
const FENCE = /^ {0,3}(`{3,}|~{3,})/;
const MARKER_ONLY = /^[ \t]*(?:[-*+>#|=_`~:]+|\d+[.)]?)?[ \t]*$/;

/**
 * The furthest end at or before `at` where the text, drawn as streaming Markdown, will not change shape once the next
 * characters come: not inside a line that is only a block marker so far or a code fence's line, not after a run of `*`, `_`, `` ` ``, `~` or
 * `[` that has not started its text, never inside a surrogate pair. `complete`: the text is the whole reply.
 */
export function safeRevealEnd(text: string, at: number, complete = false): number {
  let end = Math.max(0, Math.min(at, text.length));
  // A finished reply ends where it ends; the end of text still arriving is as unsafe as any other place.
  if (complete && end === text.length) return end;
  if (end > 0 && isHighSurrogate(text.charCodeAt(end - 1))) end -= 1;
  const lineStart = text.lastIndexOf("\n", end - 1) + 1;
  const line = text.slice(lineStart, end);
  // A line the text already ends (its line break came) is whole: it shows as it will stay.
  const whole = text[end] === "\n";
  if (!whole && (MARKER_ONLY.test(line) || FENCE.test(line))) return holdTable(text, trimEnd(text, lineStart));
  let cut = end;
  while (cut > lineStart && "*_`~[!\\<".includes(text[cut - 1]!)) cut -= 1;
  if (cut < end) return holdTable(text, MARKER_ONLY.test(text.slice(lineStart, cut)) ? trimEnd(text, lineStart) : cut);
  return holdTable(text, end);
}

const PIPE_LINE = /^ {0,3}\|/;
const DELIMITER_ROW = /^ {0,3}\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$/;

/** The cells of a table row: its pipes (not an escaped one) outside the row's own first and last. */
function tableCells(row: string): number {
  const inner = row.trim().replace(/^\|/, "").replace(/(?<!\\)\|$/, "");
  return inner.split(/(?<!\\)\|/).length;
}

/**
 * A table drawn from its first line shows as a paragraph of pipes until its delimiter row (`| --- | --- |`) is whole:
 * the header line alone was a one-frame line of plain text before the table came (Android, 12-04). So the end stays
 * before a table's block of lines (every line starting with `|`) until its second line is a whole delimiter row with
 * as many cells as the header. A block inside a code fence is code, shown as it comes.
 */
function holdTable(text: string, end: number): number {
  // A line break at the end ends the line before it: that line is whole.
  let last = end;
  let whole = text[end] === "\n";
  if (end > 0 && text[end - 1] === "\n") {
    last = end - 1;
    whole = true;
  }
  const lineStart = text.lastIndexOf("\n", last - 1) + 1;
  if (last <= lineStart || !PIPE_LINE.test(text.slice(lineStart, last))) return end;
  let blockStart = lineStart;
  while (blockStart > 0) {
    const before = text.lastIndexOf("\n", blockStart - 2) + 1;
    if (!PIPE_LINE.test(text.slice(before, blockStart - 1))) break;
    blockStart = before;
  }
  const rows = text.slice(blockStart, last).split("\n");
  const settled = rows.length > 2 || (rows.length === 2 && whole);
  if (settled && DELIMITER_ROW.test(rows[1]!) && tableCells(rows[1]!) === tableCells(rows[0]!)) return end;
  if (insideFence(text.slice(0, blockStart))) return end;
  return trimEnd(text, blockStart);
}

/** Whether the text ends inside a code fence. */
function insideFence(text: string): boolean {
  let open = "";
  for (const line of text.split("\n")) {
    const mark = FENCE.exec(line)?.[1];
    if (!mark) continue;
    if (!open) open = mark;
    else if (mark.startsWith(open[0]!) && mark.length >= open.length && line.trim() === mark) open = "";
  }
  return open !== "";
}

function trimEnd(text: string, at: number): number {
  let end = at;
  while (end > 0 && (text[end - 1] === "\n" || text[end - 1] === " " || text[end - 1] === "\t")) end -= 1;
  return end;
}

function commonPrefix(a: string, b: string): number {
  const max = Math.min(a.length, b.length);
  let i = 0;
  while (i < max && a.charCodeAt(i) === b.charCodeAt(i)) i += 1;
  return i;
}

function isHighSurrogate(code: number): boolean {
  return code >= 0xd800 && code <= 0xdbff;
}

function clamp(value: number, low: number, high: number): number {
  return Math.min(high, Math.max(low, value));
}
