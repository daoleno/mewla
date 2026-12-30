import type { KeptPictures } from "../screen/still";
import type { ActivityTimelineItem } from "./activityTypes";
import type { AgentScreenTimelineItem, TimelineItem } from "./types";

/** The tools an agent works its own screen with: Mewla's browser and its display. */
const SCREEN_TOOL = /(^|_|\.)browser_[a-z_]+$|mewla_(chrome|display)/;

function usesScreen(item: ActivityTimelineItem): boolean {
  if (item.steps) return item.steps.some(usesScreen);
  if (item.repeats) return item.repeats.some(usesScreen);
  return SCREEN_TOOL.test(item.providerToolId ?? "");
}

/**
 * A Session's rows with its screen in each turn that used it: one row a turn, after the last call that did. Its id is
 * the turn's, so it stays one row as the turn goes on. Whether there is a picture to show is the row's to find out.
 */
export function withScreenRows(items: TimelineItem[]): TimelineItem[] {
  let started = 0;
  let turn = "";
  let last = -1;
  const found: { after: number; row: AgentScreenTimelineItem }[] = [];
  const close = () => {
    if (last < 0) return;
    const before = found[found.length - 1];
    if (before) before.row.until = started;
    found.push({ after: last, row: { type: "agent-screen", id: `screen:${turn}`, timestamp: items[last]!.timestamp, since: started } });
    last = -1;
  };
  items.forEach((item, index) => {
    if (item.type === "message" && item.role === "user") {
      close();
      started = Date.parse(item.timestamp ?? "") || started;
      turn = item.id;
    } else if (item.type === "activity" && usesScreen(item)) {
      started ||= Date.parse(item.timestamp ?? "") || 0;
      turn ||= item.id;
      last = index;
    }
  });
  close();
  if (!found.length) return items;
  const out: TimelineItem[] = [];
  let next = 0;
  items.forEach((item, index) => {
    out.push(item);
    if (found[next]?.after === index) out.push(found[next++]!.row);
  });
  return out;
}

/** A reply that heads a part with a Work this soon after its Worker's first picture is that picture's place. */
const NAMED_WITHIN_MS = 20_000;

/** Where a thread shows a Work: a reply's id, when it was said, the Works it heads a part with. */
export interface WorkPlace {
  id: string;
  at: number;
  works: readonly string[];
}

/**
 * Brain's rows with its Workers' screens, each where that Worker began to use it, unless a reply there already heads a
 * part with its Work (whose header shows the screen). A place never moves: a report that names the Work later has none.
 * `now`: the thread goes on, so what began after its last row is its newest row.
 */
export function withWorkScreens<T extends { id: string; timestamp?: string }>(items: readonly T[], places: readonly WorkPlace[], kept: readonly KeptPictures[], now: boolean): (T | AgentScreenTimelineItem)[] {
  const starts = kept.flatMap((k) => (k.work ? (k.starts ?? []).map((at) => ({ work: k.work!, at })) : [])).sort((a, b) => a.at - b.at);
  if (!starts.length || !items.length) return items as T[];
  const times = items.map((item) => Date.parse(item.timestamp ?? "") || 0);
  const from = times.find((time) => time > 0) ?? Infinity;
  const to = Math.max(...times);
  const rows: { after: number; row: AgentScreenTimelineItem }[] = [];
  const taken = new Map<string, number>();
  for (const { work, at } of starts) {
    if (at < from || (!now && at > to)) continue;
    // Two Workers of one Work beginning together are one place: its picture is the one that acts.
    const before = taken.get(work);
    if (before !== undefined && at - before < NAMED_WITHIN_MS) continue;
    taken.set(work, at);
    const since = before ?? -Infinity;
    if (places.some((place) => place.works.includes(work) && place.at <= at + NAMED_WITHIN_MS && place.at > since && !startedBetween(starts, work, place.at, at))) continue;
    let after = items.length - 1;
    while (after > 0 && (times[after]! > at || times[after] === 0)) after -= 1;
    rows.push({ after, row: { type: "agent-screen", id: `screen:${work}:${at}`, timestamp: new Date(at).toISOString(), since: at, work } });
  }
  if (!rows.length) return items as T[];
  const out: (T | AgentScreenTimelineItem)[] = [];
  items.forEach((item, index) => {
    out.push(item);
    for (const { after, row } of rows) if (after === index) out.push(row);
  });
  return out;
}

/** The person had it do something else since that reply: another use of the screen, so another place. */
function startedBetween(starts: readonly { work: string; at: number }[], work: string, from: number, to: number): boolean {
  return starts.some((s) => s.work === work && s.at > from + NAMED_WITHIN_MS && s.at < to);
}
