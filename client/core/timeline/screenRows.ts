import type { KeptPictures } from "../screen/still";
import type { ActivityTimelineItem } from "./activityTypes";
import type { AgentScreenTimelineItem, TimelineItem } from "./types";
import { namesWork } from "./workHeaders";

/** The tools an agent works its own screen with: Mewla's browser and its display. */
const SCREEN_TOOL = /(^|_|\.)browser_[a-z_]+$|mewla_(chrome|display)/;

function usesScreen(item: ActivityTimelineItem): boolean {
  if (item.steps) return item.steps.some(usesScreen);
  if (item.repeats) return item.repeats.some(usesScreen);
  return SCREEN_TOOL.test(item.providerToolId ?? "");
}

/**
 * A Session's rows with its screen, once: after the last call of the newest turn that used it. Its id is the turn's, so
 * it stays one row as the turn goes on. Whether there is a picture to show is the row's to find out.
 */
export function withScreenRows(items: TimelineItem[]): TimelineItem[] {
  const last = items.findLastIndex((item) => item.type === "activity" && usesScreen(item));
  if (last < 0) return items;
  const turn = items.slice(0, last).findLast((item) => item.type === "message" && item.role === "user") ?? items[last]!;
  const row: AgentScreenTimelineItem = { type: "agent-screen", id: `screen:${turn.id}`, timestamp: items[last]!.timestamp };
  return [...items.slice(0, last + 1), row, ...items.slice(last + 1)];
}

/** Where a thread shows a Work: a row's id, and the Works it heads a part with. */
export interface WorkPlace {
  id: string;
  works: readonly string[];
}

/** The newest place about a Work: where its agent's screen is, the one time a thread shows it. */
export function newestPlace(places: readonly WorkPlace[], work: string): string | undefined {
  return places.findLast((place) => place.works.some((named) => namesWork(named, work) || namesWork(work, named)))?.id;
}

/**
 * Brain's rows with the screens of the Works no row there is about (`places`), each once, where its Worker last began to
 * use it. `now`: the thread goes on, so what began after its last row is its newest row.
 */
export function withWorkScreens<T extends { id: string; timestamp?: string }>(items: readonly T[], places: readonly WorkPlace[], kept: readonly KeptPictures[], now: boolean): (T | AgentScreenTimelineItem)[] {
  const began = new Map<string, number>();
  for (const { work, starts } of kept) {
    if (work && starts?.length && newestPlace(places, work) === undefined) began.set(work, Math.max(began.get(work) ?? 0, ...starts));
  }
  if (!began.size || !items.length) return items as T[];
  const times = items.map((item) => Date.parse(item.timestamp ?? "") || 0);
  const from = times.find((time) => time > 0) ?? Infinity;
  const to = Math.max(...times);
  const rows = [...began].filter(([, at]) => at >= from && (now || at <= to)).map(([work, at]) => {
    let after = items.length - 1;
    while (after > 0 && (times[after]! > at || times[after] === 0)) after -= 1;
    return { after, row: { type: "agent-screen", id: `screen:${work}`, timestamp: new Date(at).toISOString(), work } satisfies AgentScreenTimelineItem };
  });
  if (!rows.length) return items as T[];
  return items.flatMap((item, index) => [item, ...rows.filter((r) => r.after === index).map((r) => r.row)]);
}
