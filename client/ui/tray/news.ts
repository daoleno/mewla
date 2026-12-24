import { cleanup, computed, effect, lifecycle, signal, untracked, type Signal } from "nsh";
import { NEW_SHOWN, holdNews, shownNews } from "../../core/tray/news";
import type { TrayModel, TrayRow } from "../../core/tray/model";
import { toldSeen } from "../../core/work/brainWork";
import { unseenOf, type WorkList } from "../../core/work/list";
import { current, currentTransport, connection } from "../session";
import { pageVisible } from "../web/pageVisible";
import { workList } from "../work/state";
import { tray } from "./state";

/** How long a reply that just came has to show in Chat beside the page, before its news comes into New. */
const EARLY_MS = 1500;

/** The app is in front of the person. */
export const inFront = () => lifecycle() === "active" && pageVisible();

/** When each Work's news was said to be seen: once, again only if the computer still calls it unseen a while later. */
const said = new Map<string, number>();
const SAID_AGAIN_MS = 10_000;

/** Tells the computer the person saw the news of these Works (core/work/brainWork.ts `toldSeen`), if there is any. */
export function sawNews(workIds: readonly string[], messageId?: string): void {
  const list = untracked(workList);
  const now = Date.now();
  const news = unseenOf(list, workIds).filter((id) => now - (said.get(`${id} ${list.told![id]}`) ?? 0) >= SAID_AGAIN_MS);
  const transport = untracked(connection) === "connected" ? currentTransport() : null;
  if (!transport || !news.length) return;
  for (const id of news) said.set(`${id} ${list.told![id]}`, now);
  toldSeen(transport, news, messageId);
}

/** A page in front of the person that shows these Works: their news is seen. */
export function readsNews(workIds: () => readonly string[]): void {
  effect(() => {
    if (!inFront() || !unseenOf(workList(), workIds()).length) return;
    sawNews(untracked(workIds));
  });
}

/** Every Work a row of the list stands for. */
function worksOf(list: WorkList, key: string): string[] {
  const row = list.fresh.find((r) => key === (r.thing ? `thing:${r.thing}` : `work:${r.id}`));
  return row ? row.works ?? [row.id] : [];
}

/**
 * The tray's model with New held while its page is looked at (core/tray/news.ts). The page is left when it closes or
 * the app goes behind another: what New showed until then is seen. `reading`: Brain's thread is on screen beside it.
 */
export function createNews(reading: () => boolean): { model: () => TrayModel; all: Signal<boolean> } {
  const held = signal<ReadonlyMap<string, TrayRow>>(new Map());
  const early = signal<ReadonlySet<string>>(new Set());
  const all = signal(false);
  const timers = new Set<ReturnType<typeof setTimeout>>();
  let server = untracked(current)?.id;
  let looked = false;
  let shown: TrayModel | undefined;

  const hold = (rows: readonly TrayRow[]) => held.set(new Map([...rows.map((row) => [row.key, row] as const), ...untracked(held)]));
  const drop = (key: string) => early.set(new Set([...untracked(early)].filter((other) => other !== key)));
  const leave = () => {
    const list = untracked(workList);
    const seen = shownNews(untracked(model).fresh, untracked(all)).filter((row) => untracked(held).has(row.key));
    sawNews(seen.flatMap((row) => worksOf(list, row.key)));
    held.set(new Map());
    all.set(false);
    looked = false;
  };
  effect(() => {
    const m = tray();
    const front = inFront();
    const id = current()?.id;
    untracked(() => {
      if (id !== server) {
        // Another computer's page: what was held is not its news.
        server = id;
        held.set(new Map());
        early.set(new Set());
        looked = false;
      }
      if (!front) return looked ? leave() : undefined;
      const arrived = m.fresh.filter((row) => !untracked(held).has(row.key) && !untracked(early).has(row.key));
      const wait = looked && reading();
      looked = true;
      if (!arrived.length) return;
      if (!wait) return hold(arrived);
      early.set(new Set([...untracked(early), ...arrived.map((row) => row.key)]));
      const timer = setTimeout(() => {
        timers.delete(timer);
        const still = untracked(tray).fresh.filter((row) => arrived.some((other) => other.key === row.key));
        if (looked && still.length) hold(still);
        arrived.forEach((row) => drop(row.key));
      }, EARLY_MS);
      timers.add(timer);
    });
  });
  const model = computed(() => (shown = holdNews(tray(), held(), early(), shown)));
  cleanup(() => {
    timers.forEach(clearTimeout);
    if (looked) leave();
  });
  return { model, all };
}

export { NEW_SHOWN, shownNews };
