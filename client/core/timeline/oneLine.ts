/**
 * What a one-line place (a Work's line in the thread, a tray row's second line) shows of a text of several
 * sentences: the first, without its full stop. The line then ends whole, or in one ellipsis; never "tokens.…",
 * which read as four dots (craft V03). One sentence (a question's first included) shows whole, without a final full stop.
 */
export function oneLine(text: string): string {
  const trimmed = text.trim().replace(/\s+/g, " ");
  const whole = trimmed.replace(/(?<![.])[.]$/, "");
  const stop = /^(.+?[^.\s][.])\s+\S/.exec(trimmed);
  if (!stop) return whole;
  const first = stop[1]!;
  // An abbreviation or a number ("e.g.", "v0.4.") is not a sentence's end: keep the whole text.
  if (/\b(e\.g|i\.e|etc|vs|v?\d+(\.\d+)*)\.$/i.test(first)) return whole;
  return first.slice(0, -1);
}
