/**
 * The tray's title counts on one line ("1 needs you · 1 new · 3 running"): which of their forms fits the room they
 * have. The words never wrap and are never cut; when the line is too wide, "running" gives way to its dot and number
 * first ("● 3"), the way the collapsed state control reads: a red count keeps its noun while it can (a lone "● 3"
 * said nothing, craft V08). When that is still too wide, both are their dots and numbers: never the red count short
 * beside running in words (wave-5 designer veto). "New" has no dot and keeps its word.
 */
export type CountKind = "needs" | "fresh" | "running";

/** 0: every count in words; 1: running as its dot and number; 3: both (2, needs you short beside running's words, is never used). */
export type CountsForm = 0 | 1 | 2 | 3;
/** The forms tried, fullest first; the last is taken when none fits. */
const FORMS = [0, 1] as const;

/** The widest a character of the title's semibold text is, as a share of its size: wide on purpose, a miss only shortens. */
const CHAR = 0.56;
/** A count's button: the padding either side, and the dot with its gap before the number when it has one. */
const PAD = 12;
const GAP = 6;
/** Between two counts. */
const BETWEEN = 4;

export type CountPart = { kind: CountKind; n: number; words: string };

/** Whether a count in this form is its dot and number rather than its words. */
export function isShort(kind: CountKind, form: CountsForm): boolean {
  return kind === "running" ? form === 1 || form === 3 : kind === "needs" && form >= 2;
}

/** Whether a count draws a dot before its text: needs you always, running when it is short. */
export function hasDot(kind: CountKind, form: CountsForm): boolean {
  return kind === "needs" || (kind === "running" && isShort("running", form));
}

/** The text a count shows in this form. */
export function countText(part: CountPart, form: CountsForm): string {
  return isShort(part.kind, form) ? String(part.n) : part.words;
}

/** One count's width in a form: its padding, its dot and gap when it has one, and its text at `perChar` a character. */
export function countWidth(part: CountPart, form: CountsForm, size: number, dot: number, perChar = size * CHAR): number {
  return PAD + (hasDot(part.kind, form) ? dot + GAP : 0) + countText(part, form).length * perChar;
}

/** The width of the counts in a form, at `size` (the text's point size) and `dot` (the dot's). */
export function countsWidth(parts: readonly CountPart[], form: CountsForm, size: number, dot: number): number {
  return parts.reduce((sum, part) => sum + countWidth(part, form, size, dot), 0) + Math.max(0, parts.length - 1) * BETWEEN;
}

/**
 * The fullest form that fits `room`, each count priced as drawn (craft wave 4, designer veto at 320): `drawn` gives the
 * width a count's words took when they showed; other text is priced at the characters' width learnt from those
 * (`perChar`), else the estimate. The shortest form when none fits.
 */
export function measuredForm(parts: readonly CountPart[], room: number, size: number, dot: number, drawn: ReadonlyMap<string, number>): CountsForm {
  const known = parts.filter((part) => drawn.has(part.words));
  const perChar = known.length
    ? known.reduce((sum, part) => sum + (drawn.get(part.words)! - countWidth(part, 0, size, dot, 0)) / part.words.length, 0) / known.length
    : size * CHAR;
  const width = (form: CountsForm) =>
    parts.reduce((sum, part) => sum + (!isShort(part.kind, form) && drawn.has(part.words) ? drawn.get(part.words)! : countWidth(part, form, size, dot, perChar)), 0) +
    Math.max(0, parts.length - 1) * BETWEEN;
  for (const form of FORMS) if (width(form) <= room) return form;
  return 3;
}

/** The fullest form that fits `room` points (unknown before the first layout: the fullest); the shortest when none does. */
export function countsForm(parts: readonly CountPart[], room: number | null, size: number, dot: number): CountsForm {
  if (room === null) return 0;
  for (const form of FORMS) if (countsWidth(parts, form, size, dot) <= room) return form;
  return 3;
}
