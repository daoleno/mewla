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
  /** What of its page there is to see, as paths on the computer, the one that shows most first. */
  pictures: FeedPicture[];
  /** Its page's own video, which stands before the pictures. */
  film: FeedFilm | null;
  /** The person had it before them, or did something with it. */
  read: boolean;
  saved: boolean;
  /** The scheduled action it is a result of; empty on one the feed found itself. */
  from: string;
  /** The person asked for less like it: it folds to a line in its place, with the way back. */
  less: boolean;
};

export type FeedPicture = { path: string; width: number; height: number };
/** `file` plays where it stands; the others open at `url`, on the site they are of. `seconds` is 0 when the page does not say. */
export type FeedFilm = { kind: "file" | "youtube" | "bilibili"; url: string; seconds: number; still: FeedPicture };

/** What was made at once. `more`: how many things of the result it is `from` have no card. */
export type FeedRound = { id: string; madeAt: string; seen: boolean; from: FeedFrom | null; more: number; cards: FeedCard[] };
/** The run of a Calendar item whose result a round is. */
export type FeedFrom = { item: string; run: string; title: string };
/** What the person said about the feed here; `at` names it. */
export type FeedSaid = { at: string; text: string };

/** What the feed took in dollars, at the prices the agents report: the last round, the last 7 days and the last 30. `more`: a step had no price. */
export type FeedCost = { last: number; days7: number; days30: number; more: boolean };

/** The feed as the computer has it, in the order it is read. `empty`: the last look, just now, found nothing new. */
export type Feed = { enabled: boolean; making: boolean; empty: boolean; trouble: string; rounds: FeedRound[]; said: FeedSaid[]; cost: FeedCost | null };

const str = (value: unknown): string => (typeof value === "string" ? value : "");
const list = (value: unknown): Record<string, unknown>[] => (Array.isArray(value) ? value.filter((one): one is Record<string, unknown> => Boolean(one) && typeof one === "object") : []);

const usd = (value: unknown): number => (typeof value === "number" && Number.isFinite(value) && value > 0 ? value : 0);

function readCost(value: unknown): FeedCost | null {
  const cost = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  return cost && { last: usd(cost.last_usd), days7: usd(cost.days7_usd), days30: usd(cost.days30_usd), more: cost.more === true };
}

/** What it spends by itself, at the agents' list prices: measured 12-29 and 12-30 on invented people's notes (docs/sessions.md). */
export const FEED_SPENDS = "On your own AI account: about $0.70 each morning, $0.40 each before 12:00 and 18:00. Rests while you are away.";

/** "Last $0.47 · Week $6.10 · Month $12.30"; a plus when it was more than that. */
export function feedCostLine(cost: FeedCost): string {
  const money = (value: number) => `${formatUSD(value)}${cost.more ? "+" : ""}`;
  return `Last ${money(cost.last)} · Week ${money(cost.days7)} · Month ${money(cost.days30)}`;
}

function readFrom(value: unknown): FeedFrom | null {
  const from = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  return from && str(from.item) ? { item: str(from.item), run: str(from.run), title: str(from.title) } : null;
}

const size = (value: unknown): number => (typeof value === "number" && Number.isFinite(value) && value > 0 ? value : 0);
function readPicture(value: unknown): FeedPicture | null {
  const one = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  return one && str(one.path) && size(one.width) && size(one.height) ? { path: str(one.path), width: size(one.width), height: size(one.height) } : null;
}
function readFilm(value: unknown): FeedFilm | null {
  const film = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  const still = readPicture(film?.still);
  const kind = film?.kind;
  return still && (kind === "file" || kind === "youtube" || kind === "bilibili") && str(film!.url).startsWith("https://") ? { kind, url: str(film!.url), seconds: Math.floor(size(film!.seconds)), still } : null;
}

export function readFeed(answer: Record<string, unknown> | null | undefined): Feed {
  return {
    enabled: answer?.enabled === true,
    making: answer?.making === true,
    empty: answer?.empty === true,
    trouble: str(answer?.trouble),
    rounds: list(answer?.rounds).map((round) => ({
      id: str(round.id),
      madeAt: str(round.made_at),
      seen: round.seen === true,
      from: readFrom(round.from),
      more: typeof round.more === "number" && round.more > 0 ? Math.floor(round.more) : 0,
      cards: list(round.cards).map((card) => ({
        id: str(card.id), headline: str(card.headline), why: str(card.why), url: str(card.url), source: str(card.source), published: str(card.published),
        pictures: list(card.pictures).map(readPicture).filter((one) => one !== null), film: readFilm(card.film), read: card.read === true, from: readFrom(round.from)?.title ?? "", saved: card.saved === true, less: card.less === true,
      })).filter((card) => card.id && card.headline && card.url),
    })).filter((round) => round.id && round.cards.length > 0),
    said: list(answer?.said).map((said) => ({ at: str(said.at), text: str(said.text) })).filter((said) => said.at && said.text),
    cost: readCost(answer?.cost),
  };
}

export const feedCard = (feed: Feed | null, id: string): FeedCard | undefined => feed?.rounds.flatMap((round) => round.cards).find((card) => card.id === id);

/** The feed with one card changed: what the person did shows before the computer answers. */
export const withCard = (feed: Feed, id: string, change: Partial<FeedCard>): Feed => ({
  ...feed,
  rounds: feed.rounds.map((round) => (round.cards.some((card) => card.id === id) ? { ...round, cards: round.cards.map((card) => (card.id === id ? { ...card, ...change } : card)) } : round)),
});

/** The feed with these cards read. */
export const withRead = (feed: Feed, ids: ReadonlySet<string>): Feed => ({
  ...feed,
  rounds: feed.rounds.map((round) => (round.cards.some((card) => !card.read && ids.has(card.id)) ? { ...round, cards: round.cards.map((card) => (ids.has(card.id) ? { ...card, read: true } : card)) } : round)),
});

/** The feed with one round looked at. */
export const withSeen = (feed: Feed, id: string): Feed => ({ ...feed, rounds: feed.rounds.map((round) => (round.id === id ? { ...round, seen: true } : round)) });

/** A card's source line in two: "Digest · github.com", the scheduled action that brought it and the site, which may be cut, and "Dec 27", the day its page gives (with the year when it is not this one), which never is. */
export function feedSource(card: Pick<FeedCard, "source" | "published"> & { from?: string }, now = new Date()): { site: string; day: string } {
  const [year, month, day] = card.published.split("-").map(Number);
  const at = year && month && day ? new Date(year, month - 1, day) : null;
  const when = at && Number.isFinite(at.getTime()) ? at.toLocaleDateString("en-US", { month: "short", day: "numeric", ...(year === now.getFullYear() ? {} : { year: "numeric" }) }) : "";
  return { site: [card.from, card.source].filter(Boolean).join(" · "), day: when };
}
export const feedSourceLine = (card: Parameters<typeof feedSource>[0], now?: Date): string => Object.values(feedSource(card, now)).filter(Boolean).join(" · ");

/** How long an unread card is news to the cat: what was passed over for days is not. */
const NEWS_MS = 3 * 86_400_000;
/** Something is unread, as the cards say it. */
export const feedNew = (feed: Feed | null, now = Date.now()): boolean =>
  Boolean(feed?.enabled && feed.rounds.some((round) => now - Date.parse(round.madeAt) < NEWS_MS && round.cards.some((card) => !card.read && !card.less)));
/** The cards read by now: what the page draws small for as long as it is open. */
export const readCards = (feed: Feed | null): ReadonlySet<string> => new Set(feed?.rounds.flatMap((round) => round.cards.filter((card) => card.read).map((card) => card.id)));

/** How tall what a card has to see stands, by the room it has, and what of the next one shows. */
export const STRIP = { height: 204, wide: 260, from: 520, peek: 34, least: 110 } as const;
/**
 * The sizes a card's pictures are drawn at, side by side at one height and each in its own shape. The only one is never cut:
 * a wide one takes the room and is as low as that makes it. Of several each leaves the next one's edge in sight, cut at its sides for that.
 */
export function feedStrip(pictures: readonly FeedPicture[], room: number): { width: number; height: number }[] {
  const height = room >= STRIP.from ? STRIP.wide : STRIP.height;
  if (pictures.length === 1) {
    const by = Math.min(height / pictures[0]!.height, room / pictures[0]!.width);
    return [{ width: Math.round(pictures[0]!.width * by), height: Math.round(pictures[0]!.height * by) }];
  }
  return pictures.map((one) => ({ width: Math.round(Math.min(room - STRIP.peek, Math.max(STRIP.least, (one.width * height) / one.height))), height }));
}

/** "1:23", "1:02:03". */
export const filmLength = (seconds: number): string => {
  const two = (value: number) => String(value).padStart(2, "0");
  const [h, m, s] = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60];
  return h ? `${h}:${two(m)}:${two(s)}` : `${m}:${two(s)}`;
};

/** The last result of a Calendar item that is in the feed. */
export const feedResult = (feed: Feed | null, item: string): FeedRound | undefined => (feed?.enabled ? feed.rounds.find((round) => round.from?.item === item) : undefined);

/** The stream's rows. Cards that follow one another are one card with a hairline between them: `first` and `last` are its ends. */
export type FeedRow =
  /** `full`: all of it; `read`: its headline alone, once it was read when the page was opened. `label` stands over it. */
  | { kind: "card"; id: string; round: string; card: FeedCard; look: "full" | "read"; first: boolean; last: boolean; label: FeedLabel | null }
  /** The end of a scheduled action's cards: what of its result has none. */
  | { kind: "more"; id: string; count: number; from: FeedFrom }
  /** What the computer is about, over it all. */
  | { kind: "line"; id: string; line: FeedLine };
/** `new`: nothing under it was read; `earlier`: from here on there is. */
export type FeedLabel = { kind: "new" | "earlier" } | { kind: "day"; at: string };

/** The line on top: it looks for new things, it found none, or why it could not. */
export type FeedLine = { state: "looking" | "nothing" | "trouble"; text: string };
export function feedLine(feed: Feed | null, asking = false): FeedLine | null {
  if (!feed?.enabled) return null;
  if (asking || feed.making) return { state: "looking", text: "Looking…" };
  // Without a card the page says the rest in its middle.
  if (!feed.rounds.length) return null;
  if (feed.trouble) return { state: "trouble", text: feed.trouble };
  return feed.empty ? { state: "nothing", text: "Nothing new" } : null;
}

/**
 * The rounds as rows: what the computer is about, then the cards but those that wait. `read` are the cards read when the page was
 * opened. The rounds with none of them stand on top as New; Earlier says where the others begin, and after it each day.
 */
export function feedRows(feed: Feed, options: { saved?: boolean; dayOf: (at: string) => string; line?: FeedLine | null; waiting?: ReadonlySet<string>; read?: ReadonlySet<string> }): FeedRow[] {
  const rows: FeedRow[] = [];
  if (options.line && !options.saved) rows.push({ kind: "line", id: "line", line: options.line });
  const read = options.saved ? undefined : options.read;
  const shown = feed.rounds
    .map((round) => ({ round, cards: round.cards.filter((card) => (options.saved ? card.saved && !card.less : !options.waiting?.has(card.id))) }))
    .filter(({ cards }) => cards.length > 0);
  const old = read ? shown.findIndex(({ cards }) => cards.some((card) => read.has(card.id))) : -1;
  let day = "";
  shown.forEach(({ round, cards }, index) => {
    let label: FeedLabel | null = null;
    const at = options.dayOf(round.madeAt);
    if (index < old || (old < 0 && read)) label = index === 0 ? { kind: "new" } : null;
    else {
      if (index === old && old > 0) label = { kind: "earlier" };
      else if (at !== day) label = { kind: "day", at: round.madeAt };
      day = at;
    }
    for (const card of cards) {
      const look = read?.has(card.id) ? "read" : "full";
      const before = rows.at(-1);
      const joins = !label && before?.kind === "card" && before.look === look;
      if (joins) before.last = false;
      rows.push({ kind: "card", id: card.id, round: round.id, card, look, first: !joins, last: true, label });
      label = null;
    }
    if (round.from && round.more && !options.saved) rows.push({ kind: "more", id: `more:${round.id}`, count: round.more, from: round.from });
  });
  return rows;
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
