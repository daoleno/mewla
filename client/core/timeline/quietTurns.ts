import type { TimelineItem } from "./types";

/**
 * Brain closes a reply that leaves nothing with the person on `<!--needs nothing-->` (daemon/asks/form.go). Chat's live
 * overlay of Brain's transcript usually carries it as written: the daemon takes it out only while the transcript it
 * reads still holds one of Mewla's own prompts. A reply that is nothing else is a turn that ended without words.
 * It is no row, and it is how the thread knows that turn is over (foldToolRuns.ts).
 */
const CLOSING = /[ \t]*<!--\s*needs nothing\s*-->\s*$/i;

export function isQuietTurnEnd(item: TimelineItem): boolean {
  return item.type === "message" && item.role === "assistant" && !item.attachments.length &&
    CLOSING.test(item.body) && !item.body.replace(CLOSING, "").trim();
}

/** A reply with words is shown, and copied, without its closing line. */
export function withoutClosingLines(items: TimelineItem[]): TimelineItem[] {
  let out: TimelineItem[] | null = null;
  items.forEach((item, index) => {
    if (item.type !== "message" || item.role !== "assistant" || !CLOSING.test(item.body) || isQuietTurnEnd(item)) return;
    (out ??= items.slice())[index] = { ...item, body: item.body.replace(CLOSING, "").trimEnd() };
  });
  return out ?? items;
}
