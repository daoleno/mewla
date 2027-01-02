import { effect, lifecycle, signal, Storage, untracked } from "nsh";
import { toldSeen } from "../../core/work/brainWork";
import { newsOf, type News } from "../../core/work/list";
import { current, currentTransport, connection } from "../session";
import { sheetsOpen } from "../shell/AppSheet";
import { pageVisible } from "../web/pageVisible";
import { workList } from "../work/state";

/** The app is in front of the person. */
export const inFront = () => lifecycle() === "active" && pageVisible();

/** When each reply about a Work was said to be seen: once, again only if the computer still calls it unseen a while later. */
const said = new Map<string, number>();
const SAID_AGAIN_MS = 10_000;

/** Tells the computer which replies about these Works the person saw, those it still calls unseen. */
export function sawNews(seen: News): void {
  const server = untracked(current)?.id;
  const list = untracked(workList);
  const now = Date.now();
  const transport = untracked(connection) === "connected" ? currentTransport() : null;
  if (!transport) return;
  const news = Object.entries(newsOf(list, Object.keys(seen))).flatMap(([work, unseen]) => {
    const replies = unseen.filter((reply) => seen[work]!.includes(reply) && now - (said.get(`${server} ${work} ${reply}`) ?? 0) >= SAID_AGAIN_MS);
    replies.forEach((reply) => said.set(`${server} ${work} ${reply}`, now));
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

/** A device-local receipt per dated change. Never acknowledges a message,
 * clears a question or moves Work. A server switch cannot retarget a write. */
const receipts = new Map<string, ReturnType<typeof changeReceipts>>();

function changeReceipts(server: string) {
  const key = `mewla.work.changes.${server}`;
  const read = signal<ReadonlySet<string>>(new Set());
  let saving = Storage.getItem(key).then((raw) => {
    const saved = JSON.parse(raw ?? "[]");
    if (Array.isArray(saved)) read.set(new Set([...saved.filter((id) => typeof id === "string"), ...untracked(read)]));
  }).catch(() => {});
  const mark = (ids: string[]) => {
    const before = untracked(read);
    if (!ids.some((id) => !before.has(id))) return;
    read.set(new Set([...before, ...ids].slice(-2048)));
    saving = saving.then(() => Storage.setItem(key, JSON.stringify([...untracked(read)]))).catch(() => {});
  };
  return { read, mark };
}

export function currentReceipts() {
  const id = current()?.id;
  if (!id) return;
  if (!receipts.has(id)) receipts.set(id, changeReceipts(id));
  return receipts.get(id);
}
