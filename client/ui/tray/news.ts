import { cleanup, computed, effect, lifecycle, signal, untracked, type Signal } from "nsh";
import { NEW_SHOWN, holdNews, shownNews } from "../../core/tray/news";
import type { TrayModel, TrayRow } from "../../core/tray/model";
import { toldSeen } from "../../core/work/brainWork";
import { newsOf, type News, type WorkList } from "../../core/work/list";
import { brain, current, currentTransport, connection } from "../session";
import { sheetsOpen } from "../shell/AppSheet";
import { pageVisible } from "../web/pageVisible";
import { workList } from "../work/state";
import { tray } from "./state";

/** How long a reply that just came has to show in Chat beside the page, before its news comes into New. */
const EARLY_MS = 1500;

/** The app is in front of the person. */
export const inFront = () => lifecycle() === "active" && pageVisible();

/** When each reply about a Work was said to be seen: once, again only if the computer still calls it unseen a while later. */
const said = new Map<string, number>();
const SAID_AGAIN_MS = 10_000;

/** Tells the computer which replies about these Works the person saw, those it still calls unseen. */
export function sawNews(seen: News): void {
  const list = untracked(workList);
  const now = Date.now();
  const transport = untracked(connection) === "connected" ? currentTransport() : null;
  if (!transport) return;
  const news = Object.entries(newsOf(list, Object.keys(seen))).flatMap(([work, unseen]) => {
    const replies = unseen.filter((reply) => seen[work]!.includes(reply) && now - (said.get(`${work} ${reply}`) ?? 0) >= SAID_AGAIN_MS);
    replies.forEach((reply) => said.set(`${work} ${reply}`, now));
    return replies.length ? [[work, replies] as const] : [];
  });
  if (news.length) toldSeen(transport, Object.fromEntries(news));
}

/** The page of one Work, open in front of the person (`looking`: no page or sheet over it, its Work drawn): its news is seen. */
export function readsNews(workId: string, looking: () => boolean): void {
  effect(() => {
    if (!inFront() || sheetsOpen() || !looking()) return;
    const news = newsOf(workList(), [workId]);
    if (Object.keys(news).length) untracked(() => sawNews(news));
  });
}

/** The news a row of New stands for: of every Work in it. */
export function newsOfRow(list: WorkList, key: string): News {
  const row = list.fresh.find((r) => key === (r.thing ? `thing:${r.thing}` : `work:${r.id}`));
  return newsOf(list, row ? row.works ?? [row.id] : []);
}

/**
 * The tray's model with New held while its page is looked at (core/tray/news.ts). The page is left when it closes or
 * the app goes behind another (`open`, `inFront`): the news it really showed until then (`seen`, ui/tray/rowsSeen.tsx) is
 * seen. `reading`: Brain's thread is on screen beside it.
 */
export function createNews(props: { open: () => boolean; reading: () => boolean; seen: () => News }): { model: () => TrayModel; all: Signal<boolean> } {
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
    sawNews(props.seen());
    held.set(new Map());
    all.set(false);
    looked = false;
  };
  effect(() => {
    const m = tray();
    const front = inFront() && props.open();
    const id = current()?.id;
    const read = brain() !== null;
    untracked(() => {
      if (id !== server) {
        // Another computer's page: what was held is not its news.
        server = id;
        held.set(new Map());
        early.set(new Set());
        props.seen();
        looked = false;
      }
      if (!front) return looked ? leave() : undefined;
      // Before the computer's list came there was no page to look at: what it opens with is there at once.
      if (!read) return;
      const came = m.fresh.filter((row) => !untracked(held).has(row.key) && !untracked(early).has(row.key));
      // Only a reply can be on screen in Chat: what no reply told of has nothing to wait for.
      const wait = looked && props.reading();
      const list = untracked(workList);
      const arrived = came.filter((row) => wait && Object.keys(newsOfRow(list, row.key)).length > 0);
      looked = true;
      if (came.length > arrived.length) hold(came.filter((row) => !arrived.includes(row)));
      if (!arrived.length) return;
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
