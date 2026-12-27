/**
 * One line cut at a word (craft, 12-06). Android's StaticLayout and the browser end a cut line wherever the width runs
 * out, after a space or a hyphen too: "for the catalogue …", "14-…". The app cannot see where the native "…" lands, but
 * the same text laid out without a cut (`onTextLayout`) wraps at words: its first line, less what "…" needs, is the cut.
 */
export const ELLIPSIS = "…";

/** What a cut line never ends with before "…": spaces, dashes and the stops between words. */
const TRAILING = /[\s\-‐–—,;:.·/、。，；：]+$/u;

/** Chinese and Japanese have no spaces: each character is a word to cut after ("每周报告核…", never "Mewla…" for "Mewla 每周报告"). */
const WIDE = "\\u2e80-\\u9fff\\uf900-\\ufaff\\uff00-\\uffef";
const LAST_WORD = new RegExp(`(?:[${WIDE}]|[^\\s${WIDE}]+)$`, "u");
/** About how much a word takes, in latin letters. */
const widthOf = (word: string) => [...word].reduce((sum, char) => sum + (LAST_WIDE.test(char) ? 2 : 1), 0);
const LAST_WIDE = new RegExp(`[${WIDE}]$`, "u");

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
  /** Takes the last word off and says how much room that gives. */
  const dropLast = () => {
    const at = Math.max(words.search(LAST_WORD), 0);
    const dropped = widthOf(words.slice(at));
    words = words.slice(0, at).replace(TRAILING, "");
    return dropped;
  };
  // A line that ended after a hyphen keeps whole words only: "14-day or 7-" is "14-day or", which leaves room for "…".
  const afterHyphen = /[\-‐–—]$/u.test(words);
  if (afterHyphen) {
    const line = words;
    dropLast();
    // One hyphenated word ("landing-site" as "landing-"): its first part, where "…" has the hyphen's room and a little.
    if (!words && lines[0]!.width + ellipsis * 0.7 <= room) words = line.replace(TRAILING, "");
  }
  // Room for "…" after the words: the line that filled the row gives up its last word (two, if that one was a letter or
  // one wide character).
  else if (lines[0]!.width + ellipsis > room) {
    if (dropLast() < 3 && words) dropLast();
  }
  words = words.replace(TRAILING, "");
  return words ? words + ELLIPSIS : null;
}
