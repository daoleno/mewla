import type { TimelineItem } from "./types";

/**
 * Brain closes a reply that leaves nothing with the person on `<!--needs nothing-->`, and one that only says where a
 * Worker stands on `<!--progress-->` (daemon/asks/form.go). The daemon
 * takes that line out of Chat's live view of Brain's transcript only while the newest 240 events it reads still hold one
 * of Mewla's own prompts, so on a Brain that has run a while it arrives as written. A reply that is nothing else is a
 * turn that ended without words: it is no row, and it tells the thread that turn is over (foldToolRuns.ts). Without it
 * the tool rows are next to each other anyway and fold as any do.
 */
const CLOSING = /[ \t]*<!--\s*(?:needs nothing|progress)\s*-->\s*$/i;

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
