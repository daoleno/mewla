/**
 * A file name cut for one line that keeps its end: `head` gives way (it ends in "…" when the line is short) and
 * `tail` always shows, so `20261117185847-转写_美元债蒸馏讨论-逐字稿文本-1 (2).md` reads `20261117185847-转写_美元债…(2).md`.
 * The tail is the extension and the last few characters before it. A short name, or one without a plain
 * extension, is all head. Counted in code points, so a character is never cut in two.
 *
 * `keep` is for a list of names that share a long start: the tail keeps that many columns of the stem (a CJK
 * character takes two), also of a name without an extension (a folder), and never begins or ends at a space.
 */
export function fileNameParts(name: string, keep?: number): { head: string; tail: string } {
  const chars = Array.from(name);
  if (chars.length <= SHORT) return { head: name, tail: "" };
  const dot = name.lastIndexOf(".");
  const extension = dot > 0 ? name.slice(dot) : "";
  const plain = /^\.[\p{L}\p{N}_-]{1,8}$/u.test(extension);
  if (!plain && keep === undefined) return { head: name, tail: "" };
  const stem = Array.from(plain ? name.slice(0, dot) : name);
  const kept = keep === undefined ? stem.slice(-STEM_KEPT).join("").trimStart() : endOf(stem, keep);
  const tail = kept + (plain ? extension : "");
  return { head: name.slice(0, name.length - tail.length), tail };
}

/** Names up to this many characters stay one piece. */
const SHORT = 16;
/** How much of the name before the extension the tail keeps. */
const STEM_KEPT = 4;

const WIDE = /[\u1100-\u115f\u2e80-\ua4cf\uac00-\ud7a3\uf900-\ufaff\ufe30-\ufe4f\uff00-\uff60\uffe0-\uffe6]/;

/** The last `columns` of a stem, never all of it, starting and following no space (a lone Text drops one). */
function endOf(stem: string[], columns: number): string {
  let start = stem.length;
  for (let width = 0; start > 1; start--) {
    width += WIDE.test(stem[start - 1]!) ? 2 : 1;
    if (width > columns) break;
  }
  while (start > 1 && start < stem.length && (stem[start] === " " || stem[start - 1] === " ")) start--;
  return stem.slice(start).join("");
}

/**
 * The text with its spaces and hyphens made non-breaking (U+00A0, U+2011), so a line is not cut back to a word of it.
 * Both take a width the web runtime measures as the browser draws it; a word joiner between the characters did not,
 * and the kept end of a name was painted over its start.
 */
export function unbroken(text: string): string {
  return text.replaceAll(" ", "\u00a0").replaceAll("-", "\u2011");
}
