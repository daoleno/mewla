import { formatUSD } from "../more/dates";
import type { MessageTimelineItem, TimelineItem } from "../timeline/types";

/** One thing in the person's feed (daemon/feed/view.go): something of the web their agent found for them. */
export type FeedCard = {
  id: string;
  headline: string;
  /** What it means for them; empty on a small one, whose headline tells it. */
  why: string;
  url: string;
  source: string;
  /** The day its page gives, `YYYY-MM-DD`. */
  published: string;
  /** A picture's path on the computer; empty: the page has none. */
  picture: string;
  saved: boolean;
  /** The scheduled action it is a result of; empty on one the feed found itself. */
  from: string;
  /** The person asked for less like it: it folds to a line in its place, with the way back. */
  less: boolean;
};

/** What was made at once. `more`: how many things of the result it is `from` have no card. `follows`: the round it goes on from, made because the person neared that one's end. */
export type FeedRound = { id: string; madeAt: string; seen: boolean; follows: string; from: FeedFrom | null; more: number; cards: FeedCard[] };
/** The run of a Calendar item whose result a round is. */
export type FeedFrom = { item: string; run: string; title: string };
/** What the person said about the feed, or Brain learned of their taste and `why`; `at` names it. */
export type FeedSaid = { at: string; text: string; why: string };

/** What the feed took in dollars, at the prices the agents report: the last round, and the last 30 days. `more`: a step had no price. */
export type FeedCost = { last: number; days30: number; more: boolean };

/** The feed as the computer has it, in the order it is read. `after`: the round the one being made goes on from; empty: it comes on top. */
export type Feed = { enabled: boolean; making: boolean; after: string; trouble: string; rounds: FeedRound[]; said: FeedSaid[]; cost: FeedCost | null };

const str = (value: unknown): string => (typeof value === "string" ? value : "");
const list = (value: unknown): Record<string, unknown>[] => (Array.isArray(value) ? value.filter((one): one is Record<string, unknown> => Boolean(one) && typeof one === "object") : []);

const usd = (value: unknown): number => (typeof value === "number" && Number.isFinite(value) && value > 0 ? value : 0);

function readCost(value: unknown): FeedCost | null {
  const cost = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  return cost && { last: usd(cost.last_usd), days30: usd(cost.days30_usd), more: cost.more === true };
}

/** "Last round $0.47 · 30 days $12.30"; a plus when it was more than that. */
export function feedCostLine(cost: FeedCost): string {
  const money = (value: number) => `${formatUSD(value)}${cost.more ? "+" : ""}`;
  return `Last round ${money(cost.last)} · 30 days ${money(cost.days30)}`;
}

function readFrom(value: unknown): FeedFrom | null {
  const from = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  return from && str(from.item) ? { item: str(from.item), run: str(from.run), title: str(from.title) } : null;
}

export function readFeed(answer: Record<string, unknown> | null | undefined): Feed {
  return {
    enabled: answer?.enabled === true,
    making: answer?.making === true,
    after: str(answer?.after),
    trouble: str(answer?.trouble),
    rounds: list(answer?.rounds).map((round) => ({
      id: str(round.id),
      madeAt: str(round.made_at),
      seen: round.seen === true,
      follows: str(round.follows),
      from: readFrom(round.from),
      more: typeof round.more === "number" && round.more > 0 ? Math.floor(round.more) : 0,
      cards: list(round.cards).map((card) => ({
        id: str(card.id), headline: str(card.headline), why: str(card.why), url: str(card.url), source: str(card.source), published: str(card.published),
        picture: str(card.picture), from: readFrom(round.from)?.title ?? "", saved: card.saved === true, less: card.less === true,
      })).filter((card) => card.id && card.headline && card.url),
    })).filter((round) => round.id && round.cards.length > 0),
    said: list(answer?.said).map((said) => ({ at: str(said.at), text: str(said.text), why: str(said.why) })).filter((said) => said.at && said.text),
    cost: readCost(answer?.cost),
  };
}

export const feedCard = (feed: Feed | null, id: string): FeedCard | undefined => feed?.rounds.flatMap((round) => round.cards).find((card) => card.id === id);

/** The feed with one card changed: what the person did shows before the computer answers. */
export const withCard = (feed: Feed, id: string, change: Partial<FeedCard>): Feed => ({
  ...feed,
  rounds: feed.rounds.map((round) => (round.cards.some((card) => card.id === id) ? { ...round, cards: round.cards.map((card) => (card.id === id ? { ...card, ...change } : card)) } : round)),
});

/** The feed with one round looked at. */
export const withSeen = (feed: Feed, id: string): Feed => ({ ...feed, rounds: feed.rounds.map((round) => (round.id === id ? { ...round, seen: true } : round)) });

/** "github.com · Dec 27", after the scheduled action that brought it: the site the card is from and the day its page gives, with the year when it is not this one. */
export function feedSourceLine(card: Pick<FeedCard, "source" | "published"> & { from?: string }, now = new Date()): string {
  const [year, month, day] = card.published.split("-").map(Number);
  const at = year && month && day ? new Date(year, month - 1, day) : null;
  const when = at && Number.isFinite(at.getTime()) ? at.toLocaleDateString("en-US", { month: "short", day: "numeric", ...(year === now.getFullYear() ? {} : { year: "numeric" }) }) : "";
  return [card.from, card.source, when].filter(Boolean).join(" · ");
}

/** Something new is there: a round on top that the person has not looked at. What was made while they read is not news of its own. */
export const feedNew = (feed: Feed | null): boolean => Boolean(feed?.enabled && feed.rounds.some((round) => !round.seen && !round.follows));

/** A card in the stream: its picture large over its words, its words alone, or a line of its own. */
export type FeedForm = "picture" | "words" | "small";
export const feedForm = (card: Pick<FeedCard, "why" | "picture">): FeedForm => (!card.why ? "small" : card.picture ? "picture" : "words");

/** The last result of a Calendar item that is in the feed. */
export const feedResult = (feed: Feed | null, item: string): FeedRound | undefined => (feed?.enabled ? feed.rounds.find((round) => round.from?.item === item) : undefined);

/** The stream's rows. */
export type FeedRow =
  | { kind: "day"; id: string; at: string }
  | { kind: "card"; id: string; round: string; card: FeedCard }
  /** The end of a scheduled action's cards: what of its result has none. */
  | { kind: "more"; id: string; count: number; from: FeedFrom }
  | { kind: "making"; id: string };

/** The rounds as rows: a line where the day changes, the cards, and the cat at work where the next round will stand. */
export function feedRows(feed: Feed, options: { saved?: boolean; dayOf: (at: string) => string }): FeedRow[] {
  const rows: FeedRow[] = [];
  let day = "";
  const making = (): void => void rows.push({ kind: "making", id: "making" });
  if (feed.making && !feed.after && !options.saved) making();
  for (const round of feed.rounds) {
    const cards = options.saved ? round.cards.filter((card) => card.saved && !card.less) : round.cards;
    const at = options.dayOf(round.madeAt);
    if (cards.length && at !== day) {
      day = at;
      rows.push({ kind: "day", id: `day:${round.id}`, at: round.madeAt });
    }
    for (const card of cards) rows.push({ kind: "card", id: card.id, round: round.id, card });
    if (round.from && round.more && cards.length && !options.saved) rows.push({ kind: "more", id: `more:${round.id}`, count: round.more, from: round.from });
    if (feed.making && feed.after === round.id && !options.saved) making();
  }
  return rows;
}

/** How much of what is new may be left when the next is made, so that it is there in time: making it takes a minute or two. */
const LEFT = 0.4;
const LEFT_LEAST = 3;

/**
 * The round to go on from, when the person has come near the end of the newest ones: the last of those that belong
 * together at the top. Further down are earlier days, which ask for nothing.
 */
export function feedNearEnd(feed: Feed | null, visible: ReadonlySet<string>): string | null {
  if (!feed?.enabled || feed.making || !feed.rounds.length) return null;
  const top = [feed.rounds[0]!];
  for (const round of feed.rounds.slice(1)) {
    // What the person has made for them ends nothing: the feed's own is under it.
    if (top.every((one) => one.from)) {
      top.push(round);
      continue;
    }
    if (!round.follows || !top.some((one) => one.id === round.follows)) break;
    top.push(round);
  }
  const cards = top.flatMap((round) => round.cards);
  const at = cards.findLastIndex((card) => visible.has(card.id));
  if (at < 0) return null;
  const last = top.at(-1)!;
  return cards.length - 1 - at <= Math.max(LEFT_LEAST, last.cards.length * LEFT) ? last.id : null;
}

/** What the person and Brain said about a card, for its place in the stream: their words, and Brain's until their next. */
export type FeedTalk = { id: string; text: string; files: string[]; replies: { id: string; text: string }[] };
export function feedTalk(rows: readonly TimelineItem[], card: string): FeedTalk[] {
  const out: FeedTalk[] = [];
  let on: FeedTalk | null = null;
  for (const row of rows) {
    if (row.type !== "message") continue;
    const message = row as MessageTimelineItem;
    if (message.role === "user") {
      on = message.work?.card && message.work.id === card ? { id: message.id ?? "", text: message.body, files: message.attachments.map((file) => file.name), replies: [] } : null;
      if (on) out.push(on);
    } else if (on && message.body.trim()) on.replies.push({ id: message.id ?? "", text: message.body });
  }
  return out;
}

/**
 * How far the stream has to move for a piece of it to stand between `from` and `to`; 0 when it does. One too tall for that
 * shows its end, or with `start` its beginning.
 */
export function feedReveal(at: { top: number; bottom: number; from: number; to: number; start: boolean }): number {
  const { top, bottom, from, to, start } = at;
  const by = Math.max(0, bottom - to);
  const move = start && top - by < from ? top - from : by;
  return Math.abs(move) < 2 ? 0 : move;
}
