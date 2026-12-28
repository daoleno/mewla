import { askBlocks, parseAsk, questionTitle, readableAsks } from "./asks";
import { workLinkId } from "./workHeaders";

/**
 * The pieces of one of Brain's replies that a person can hold, answer and put an emoji on (owner 12-28): a Work's part,
 * its heading line with all its words; else a paragraph with the list, table, quote or code under it (a heading goes
 * with the paragraph after it).
 *
 * The reply's own Markdown is cut, not its parsed document, so a piece is copied and quoted as it was written, and
 * drawn by the same renderer as the whole. It is cut only before a line that can only begin a new block: after a blank
 * line, at the margin, outside a fence. What a cut could change (a fence left open, links defined at the foot) leaves
 * the reply whole.
 */
export interface ReplyPiece {
  source: string;
  /** The Work whose part this is. */
  work?: { id: string; title: string };
}

/** Which piece something is about: its Work, and its first words (`pieceWords`). */
export interface PieceMark {
  work?: string;
  words: string;
}

/** How much of a piece its mark holds: enough to know it by, short enough for a quote. */
export const PIECE_WORDS = 160;

const WORK_LINE = /^(?:#{1,6}\s+)?[*_]{0,3}\[([^\]\n]+)\]\((mewla:\/\/brain\/work\/[^)\s]+)\)[*_]{0,3}(.*)$/;
/** What may follow the link on a heading line: nothing, a colon or dash, or a sentence of its own (core/timeline/workHeaders.ts). */
const CARRIES_ON = /^\s*[a-z,.;'’)]/;
const FENCE = /^ {0,3}(`{3,}|~{3,}|\$\$)/;
/** Lines that go on with what is above them: a list's item, a quote, a table's row, HTML, anything indented. */
const ATTACHES = /^(?:\s|[-*+]\s|\d{1,9}[.)]\s|>|\||<|(?:[-*_]\s*){3,}$|!\[)/;

function workLine(line: string): { id: string; title: string } | null {
  const found = WORK_LINE.exec(line);
  if (!found || CARRIES_ON.test(found[3]!)) return null;
  const id = workLinkId(found[2]!);
  return id ? { id, title: found[1]!.trim() } : null;
}

export function replyPieces(body: string): ReplyPiece[] {
  const lines = body.split("\n");
  if (lines.some((line) => /^ {0,3}\[[^\]]+\]:\s*\S/.test(line))) return [{ source: body.trim() }];
  const pieces: { lines: string[]; work?: { id: string; title: string }; heading: boolean }[] = [];
  let fence = "";
  let blank = true;
  for (const line of lines) {
    const here = pieces[pieces.length - 1];
    if (fence) {
      here!.lines.push(line);
      const end = FENCE.exec(line);
      if (end && end[1]![0] === fence[0] && end[1]!.length >= fence.length && line.trim() === end[1]) fence = "";
      continue;
    }
    const work = workLine(line);
    const heading = /^#{1,6}\s/.test(line);
    const opens = FENCE.exec(line);
    // A Work's part runs to the next Work; a heading of its own ends it.
    const cut = !here || Boolean(work) || (blank && line.trim() !== "" && !opens && !ATTACHES.test(line) && !(here.heading && here.lines.filter((l) => l.trim()).length === 1) && (!here.work || heading));
    if (cut) pieces.push({ lines: [line], ...(work ? { work } : {}), heading: heading && !work });
    else here!.lines.push(line);
    if (opens && !(opens[1] === "$$" && /\$\$.*\$\$/.test(line))) fence = opens[1]!;
    blank = line.trim() === "";
  }
  if (fence) return [{ source: body.trim() }];
  const out = pieces.map((piece) => ({ source: piece.lines.join("\n").replace(/^\n+|\s+$/g, ""), ...(piece.work ? { work: piece.work } : {}) })).filter((piece) => piece.source);
  return out.length ? out : [{ source: body.trim() }];
}

/** How much of a piece goes to the computer with an answer or an emoji: its end, where a question stands. */
const PIECE_BODY = 8_000;

/** A piece as it was written, its Work's title left out: what the computer reads of it, and finds its asks in. */
export function pieceBody(source: string): string {
  const [first = "", ...rest] = readableAsks(source).split("\n");
  const after = workLine(first) && /\)[*_]{0,3}(.*)$/.exec(first);
  return (after ? [after[1]!.replace(/^[\s:：—–\-·]+/, ""), ...rest] : [first, ...rest]).join("\n").trim().slice(-PIECE_BODY);
}

/** A piece's words as plain text on one line, its Work's title left out: what a quote shows and a mark keeps. */
export function pieceWords(source: string, limit = PIECE_WORDS): string {
  const lines = readableAsks(source).split("\n");
  const plain = lines
    .filter((line, i) => !(i === 0 && workLine(line)) && !FENCE.test(line) && !/^\s*\|?[\s:|-]+\|?\s*$/.test(line))
    .map((line) => line.replace(/^\s*(?:#{1,6}\s+|>\s?|[-*+]\s+(?:\[[ xX]\]\s+)?|\d{1,9}[.)]\s+)/, ""))
    .join(" ")
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
    .replace(/(\*\*|__|~~|`)/g, "")
    .replace(/(^|[\s(])[*_]([^*_\s][^*_]*)[*_](?=[\s).,!?;:]|$)/g, "$1$2")
    .replace(/\s+/g, " ")
    .trim();
  const first = workLine(lines[0] ?? "") && /\)[*_]{0,3}(.*)$/.exec(lines[0]!);
  const rest = first ? first[1]!.replace(/^[\s:：—–\-·]+/, "") : "";
  const text = [rest, plain].filter(Boolean).join(" ");
  const chars = [...text];
  return chars.length > limit ? `${chars.slice(0, limit - 1).join("")}…` : text;
}

/** The index of the piece `mark` is about, -1 when the reply holds it no more. */
export function pieceOf(pieces: readonly ReplyPiece[], mark: PieceMark): number {
  const same = (piece: ReplyPiece) => pieceWords(piece.source) === mark.words;
  const exact = pieces.findIndex((piece) => (piece.work?.id ?? "") === (mark.work ?? "") && same(piece));
  if (exact >= 0) return exact;
  if (mark.work) return pieces.findIndex((piece) => piece.work?.id === mark.work);
  const whole = pieces.findIndex(same);
  // Only some of its words were picked.
  const words = mark.words.replace(/…$/, "");
  return whole >= 0 || !words ? whole : pieces.findIndex((piece) => pieceWords(piece.source, Infinity).includes(words));
}

/** The piece that asks the question a person's answer quotes (`words`, maybe cut short), -1 when none does. */
export function askPieceOf(pieces: readonly ReplyPiece[], words: string): number {
  const squashed = (text: string) => text.replace(/\s+/g, " ").replace(/…$/, "").trim();
  const quoted = squashed(words);
  return pieces.findIndex((piece) => askBlocks(piece.source).some((block) => {
    const asked = squashed(questionTitle(parseAsk(block.info, block.source).question));
    return Boolean(asked) && (quoted.startsWith(asked) || asked.startsWith(quoted));
  }));
}
