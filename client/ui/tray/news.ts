import { effect, lifecycle, untracked } from "nsh";
import { toldSeen } from "../../core/work/brainWork";
import { newsOf, type News } from "../../core/work/list";
import { current, currentTransport, connection } from "../session";
import { sheetsOpen } from "../shell/AppSheet";
import { pageVisible } from "../web/pageVisible";
import { workList } from "../work/state";

/** The app is in front of the person. */
const inFront = () => lifecycle() === "active" && pageVisible();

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
