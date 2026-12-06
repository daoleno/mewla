/**
 * One line cut at a word (craft, 12-06). Android's StaticLayout and the browser end a cut line wherever the width runs
 * out, after a space or a hyphen too: "for the catalogue …", "14-…". The app cannot see where the native "…" lands, but
 * the same text laid out without a cut (`onTextLayout`) wraps at words: its first line, less what "…" needs, is the cut.
 */
export const ELLIPSIS = "…";

/** What a cut line never ends with before "…": spaces, dashes and the stops between words. */
const TRAILING = /[\s\-‐–—,;:.·/]+$/u;

/**
 * The line to draw for a text whose uncut layout in the row gave `lines`: null while it fits on one line (draw it whole),
 * else whole words of the first line and "…". `room` is the row's width, `ellipsis` the width "…" takes at this size.
 * Null too when the first line is one word broken inside (a path, a hash): the native cut is as good there.
 */
export function wordCut(lines: readonly { text: string; width: number }[], room: number, ellipsis: number): string | null {
  if (lines.length < 2) return null;
  let words = lines[0]!.text.replace(/\s+$/u, "");
  // The first line broke inside a word, not at a space or after a hyphen: nothing to choose.
  if (!/[\s\-‐–—/]/u.test(words) && !/^\s/u.test(lines[1]!.text)) return null;
  const dropLast = () => {
    const at = Math.max(words.search(/\S+$/u) - 1, 0);
    words = words.slice(0, at).replace(TRAILING, "");
  };
  // A line that ended after a hyphen keeps whole words only: "14-day or 7-" is "14-day or", which leaves room for "…".
  const afterHyphen = /[\-‐–—]$/u.test(words);
  if (afterHyphen) {
    const line = words;
    dropLast();
    // One hyphenated word ("landing-site" as "landing-"): its first part, where "…" has the hyphen's room and a little.
    if (!words && lines[0]!.width + ellipsis * 0.7 <= room) words = line.replace(TRAILING, "");
  }
  // Room for "…" after the words: the line that filled the row gives up its last word (two, if that one was a letter).
  else if (lines[0]!.width + ellipsis > room) {
    const before = words.length;
    dropLast();
    if (before - words.length < 3 && words) dropLast();
  }
  words = words.replace(TRAILING, "");
  return words ? words + ELLIPSIS : null;
}
