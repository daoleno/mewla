/**
 * A streaming reply parsed a piece at a time (craft plan 12-06 S08): while it types out, each frame parsed the whole
 * reply again, so a long one cost more every frame. The text up to its last settled block (a blank line outside code,
 * before a line that cannot continue the block above) is parsed once and kept; each frame parses only what follows.
 * When the reply has finished, its whole text is parsed once, as before.
 */

/** A parsed document: its blocks, and the footnotes a parser may gather. */
export interface ParsedDocument {
  blocks: unknown[];
  footnotes?: unknown[];
}

/**
 * Where the settled part of `body` ends: just after its last blank line that is outside a code fence and is followed
 * by a whole line that starts a block of its own (not indented, not a list item, not a table row, not a quote: a line
 * still arriving, "1" or "-", may yet become one). 0 when there is none, so the whole text is the tail.
 */
export function settledEnd(body: string): number {
  let fenced = false;
  let end = 0;
  let index = 0;
  let previousBlank = false;
  while (index <= body.length) {
    const next = body.indexOf("\n", index);
    const stop = next === -1 ? body.length : next;
    const line = body.slice(index, stop);
    // A complete line only: the last line may still be growing.
    if (next === -1) break;
    const blank = line.trim() === "";
    if (!fenced && previousBlank && !blank && startsOwnBlock(line)) end = index;
    if (/^ {0,3}(```|~~~)/.test(line)) fenced = !fenced;
    previousBlank = !fenced && blank;
    index = next + 1;
  }
  return end;
}

function startsOwnBlock(line: string): boolean {
  if (/^[ \t]/.test(line)) return false; // indented: a list's continuation or indented code
  if (/^([-*+]|\d{1,9}[.)])\s/.test(line)) return false; // a list item: a loose list stays one list
  if (/^[>|]/.test(line)) return false; // a quote or a table goes on across a blank line in some writers
  if (/^\[[^\]]+\]:/.test(line)) return false; // a link definition belongs to the whole text
  return true;
}

/**
 * A parser that keeps the settled part of a growing text: `parse(body)` returns the same document a whole parse would
 * give for the settled blocks, followed by the tail's blocks. A body that does not extend the last one starts over.
 */
export function createStreamParser<D extends ParsedDocument>(parseWhole: (text: string) => D): (body: string) => D {
  let settledText = "";
  let settled: D | null = null;
  return (body) => {
    if (!body.startsWith(settledText)) {
      settledText = "";
      settled = null;
    }
    const end = settledEnd(body);
    if (end > settledText.length) {
      settledText = body.slice(0, end);
      settled = parseWhole(settledText);
    }
    if (!settled || settled.footnotes?.length) return parseWhole(body);
    const tail = parseWhole(body.slice(settledText.length));
    if (tail.footnotes?.length) return parseWhole(body);
    return { ...tail, blocks: [...settled.blocks, ...tail.blocks] };
  };
}
