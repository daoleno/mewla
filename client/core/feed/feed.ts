import { formatUSD } from "../more/dates";
import type { MessageTimelineItem, TimelineItem } from "../timeline/types";

/** One thing in the person's feed (daemon/feed/view.go): something of the web their agent found for them. */
export type FeedCard = {
  id: string;
  headline: string;
  /** What it means for them; empty on a small one, whose headline tells it. */
  why: string;
  /** What stands large on it when it has no picture to show; null on one from before rounds wrote it (./cover.ts makes one then). */
  cover: FeedCover | null;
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

/** `lines`: a hook, broken where its meaning breaks; `stress`: the words of one line that carry it; `subject` chooses the design. */
export type FeedCover = { lines: string[]; stress: string; emoji: string; subject: string };
/** `look`: how it may be cut into a cover; null on one the computer has not looked at. */
export type FeedPicture = { path: string; width: number; height: number; look: FeedLook | null };
/**
 * What the computer saw in a picture (daemon/feed/look.go). `kind`: "cut" to `shape` (width by height) around `x`, `y` (0 to 1), "whole" on
 * its own `ground`, or "words", a page of text, a bare mark or what another card of the day shows, which is no cover. `plain`: a drawing,
 * a chart or a logo on one colour.
 */
export type FeedLook = { kind: "cut" | "whole" | "words"; x: number; y: number; shape: number; ground: string; plain?: boolean };
/** `file` plays where it stands; the others open at `url`, on the site they are of. `seconds` is 0 when the page does not say. */
export type FeedFilm = { kind: "file" | "youtube" | "bilibili"; url: string; seconds: number; still: FeedPicture };

/** What was made at once. `more`: how many things of the result it is `from` have no card. */
export type FeedRound = { id: string; madeAt: string; seen: boolean; from: FeedFrom | null; more: number; cards: FeedCard[] };
/** The run of a Calendar item whose result a round is. */
export type FeedFrom = { item: string; run: string; title: string };
/** What the person said about the feed here; `at` names it. */
export type FeedSaid = { at: string; text: string };

/** What the feed took in dollars, at the prices the agents report: the last round, the last 7 days and the last 30. `more`: a step had no price. */
export type FeedCost = { last: number; days7: number; days30: number; more: boolean; /** The last seven of the person's days, today last; none from an older Mewla. */ byDay: FeedDay[] };
/** `day`: "2026-12-30". */
export type FeedDay = { day: string; usd: number };
/** A round it makes by itself: `at` ("07:30") is when it is ready, `usd` what one like it takes. */
export type FeedHour = { hour: FeedHourName; at: string; on: boolean; usd: number };
export type FeedHourName = "morning" | "noon" | "evening";

/**
 * The feed as the computer has it, the newest round first. `empty`: the last look, just now, found nothing new. `needs`: it is switched
 * on but not there (`enabled` is false) for want of something on the computer, and comes by itself once that is there.
 */
export type Feed = { enabled: boolean; making: boolean; empty: boolean; trouble: string; needs: string; rounds: FeedRound[]; said: FeedSaid[]; cost: FeedCost | null; /** None from an older Mewla. */ hours: FeedHour[] };

const str = (value: unknown): string => (typeof value === "string" ? value : "");
const list = (value: unknown): Record<string, unknown>[] => (Array.isArray(value) ? value.filter((one): one is Record<string, unknown> => Boolean(one) && typeof one === "object") : []);

const usd = (value: unknown): number => (typeof value === "number" && Number.isFinite(value) && value > 0 ? value : 0);

function readCost(value: unknown): FeedCost | null {
  const cost = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  return cost && { last: usd(cost.last_usd), days7: usd(cost.days7_usd), days30: usd(cost.days30_usd), more: cost.more === true, byDay: list(cost.by_day).map((one) => ({ day: str(one.day), usd: usd(one.usd) })).filter((one) => one.day) };
}
const HOURS: readonly FeedHourName[] = ["morning", "noon", "evening"];
const readHours = (value: unknown): FeedHour[] =>
  list(value).flatMap((one) => { const hour = HOURS.find((name) => name === one.hour); return hour ? [{ hour, at: str(one.at), on: one.on === true, usd: usd(one.usd) }] : []; });

/** What a day takes when every round is made, from a computer that does not say it: measured 12-29 and 12-30 on invented people's notes. */
const DAY_USD = 1.5;

/** What it took, for its page and its row: the last seven days ("$15.99"; "≈ $15.99" when a step had no price), and the last thirty when they are more. `days` begin with the first that took something. */
export function feedSpent(cost: FeedCost | null | undefined): { usd: number; week: string; month: string; days: FeedDay[] } | null {
  if (!cost) return null;
  const money = cost.more ? aboutUSD : formatUSD;
  const usd = cost.byDay.length ? cost.byDay.reduce((sum, one) => sum + one.usd, 0) : cost.days7;
  if (usd <= 0 && cost.days30 <= 0) return null;
  return { usd, week: money(usd), month: cost.days30 - usd >= 0.01 ? money(cost.days30) : "", days: cost.byDay.slice(Math.max(0, cost.byDay.findIndex((one) => one.usd > 0))) };
}

/** What a day of its own rounds takes: "≈ $1.50". */
export const feedADay = (hours: readonly FeedHour[]): string => aboutUSD(hours.length ? hours.reduce((sum, one) => sum + (one.on ? one.usd : 0), 0) : DAY_USD);
export const aboutUSD = (value: number): string => (value > 0 ? `≈ ${formatUSD(value)}` : formatUSD(0));

/** The value on its row in Settings: what it took this week, or whether it is on; on and not able to, its page says why. */
export function feedRowValue(feed: Feed | null, on: boolean): string {
  const spent = on ? feedSpent(feed?.cost) : null;
  return feed?.needs ? "Not ready" : !on ? "Off" : spent && spent.usd > 0 ? `${spent.week} this week` : "On";
}

/** The feed with the round of one hour on or off. */
export const withHour = (feed: Feed, hour: FeedHourName, on: boolean): Feed => ({ ...feed, hours: feed.hours.map((one) => (one.hour === hour ? { ...one, on } : one)) });

function readFrom(value: unknown): FeedFrom | null {
  const from = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  return from && str(from.item) ? { item: str(from.item), run: str(from.run), title: str(from.title) } : null;
}

const size = (value: unknown): number => (typeof value === "number" && Number.isFinite(value) && value > 0 ? value : 0);
function readPicture(value: unknown): FeedPicture | null {
  const one = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  return one && str(one.path) && size(one.width) && size(one.height) ? { path: str(one.path), width: size(one.width), height: size(one.height), look: readLook(one.look) } : null;
}
function readLook(value: unknown): FeedLook | null {
  const look = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  if (!look || !size(look.shape)) return null;
  const part = (at: unknown) => Math.min(1, size(at));
  return { kind: look.kind === "whole" || look.kind === "words" ? look.kind : "cut", x: part(look.x), y: part(look.y), shape: size(look.shape), ground: /^#[0-9a-f]{6}$/i.test(str(look.ground)) ? str(look.ground) : "", ...(look.plain === true || look.kind === "whole" ? { plain: true } : {}) };
}
function readCover(value: unknown): FeedCover | null {
  const cover = value && typeof value === "object" ? (value as Record<string, unknown>) : null;
  const lines = Array.isArray(cover?.lines) ? cover.lines.map((line) => str(line).trim()).filter(Boolean).slice(0, 4) : [];
  return lines.length ? { lines, stress: str(cover!.stress), emoji: str(cover!.emoji), subject: str(cover!.subject) } : null;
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
    needs: answer?.enabled === true ? "" : str(answer?.needs),
    rounds: list(answer?.rounds).map((round) => ({
      id: str(round.id),
      madeAt: str(round.made_at),
      seen: round.seen === true,
      from: readFrom(round.from),
      more: typeof round.more === "number" && round.more > 0 ? Math.floor(round.more) : 0,
      cards: list(round.cards).map((card) => ({
        id: str(card.id), headline: str(card.headline), why: str(card.why), cover: readCover(card.cover), url: str(card.url), source: str(card.source), published: str(card.published),
        pictures: list(card.pictures).map(readPicture).filter((one) => one !== null), film: readFilm(card.film), read: card.read === true, from: readFrom(round.from)?.title ?? "", saved: card.saved === true, less: card.less === true,
      })).filter((card) => card.id && card.headline && card.url),
    })).filter((round) => round.id && round.cards.length > 0).sort((a, b) => (a.madeAt < b.madeAt ? 1 : a.madeAt > b.madeAt ? -1 : 0)),
    said: list(answer?.said).map((said) => ({ at: str(said.at), text: str(said.text) })).filter((said) => said.at && said.text),
    cost: readCost(answer?.cost),
    hours: readHours(answer?.hours),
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

const shortDay = (at: Date, now: Date): string => at.toLocaleDateString("en-US", { month: "short", day: "numeric", ...(at.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }) });
/** When a card came: "now", "12m", "9h", then its day, "Dec 27". */
export function feedTime(at: string, now = Date.now()): string {
  const came = Date.parse(at);
  if (!Number.isFinite(came)) return "";
  const minutes = Math.floor(Math.max(0, now - came) / 60_000);
  return minutes < 1 ? "now" : minutes < 60 ? `${minutes}m` : minutes < 24 * 60 ? `${Math.floor(minutes / 60)}h` : shortDay(new Date(came), new Date(now));
}
/** A page this much older than its card says so. */
const OLD_PAGE_MS = 7 * 86_400_000;
/**
 * Where a card is from: "Digest · github.com", the scheduled action that brought it and the site, which may be cut; then when it came,
 * and of a page clearly older than that its own day, "page from Dec 10", which never are.
 */
export function feedSource(card: Pick<FeedCard, "source" | "published"> & { from?: string }, at: string, now = Date.now()): { site: string; when: string } {
  const [year, month, day] = card.published.split("-").map(Number);
  const page = year && month && day ? new Date(year, month - 1, day) : null;
  const old = page && Date.parse(at) - page.getTime() > OLD_PAGE_MS ? `page from ${shortDay(page, new Date(now))}` : "";
  return { site: [card.from, card.source].filter(Boolean).join(" · "), when: [feedTime(at, now), old].filter(Boolean).join(" · ") };
}

/** How long an unread card is news to the cat: what was passed over for days is not. */
const NEWS_MS = 3 * 86_400_000;
/** Something is unread, as the cards say it. */
export const feedNew = (feed: Feed | null, now = Date.now()): boolean =>
  Boolean(feed?.enabled && feed.rounds.some((round) => now - Date.parse(round.madeAt) < NEWS_MS && round.cards.some((card) => !card.read && !card.less)));
/** The cards read by now: what the page draws quiet for as long as it is open. */
export const readCards = (feed: Feed | null): ReadonlySet<string> => new Set(feed?.rounds.flatMap((round) => round.cards.filter((card) => card.read).map((card) => card.id)));

/** "1:23", "1:02:03". */
export const filmLength = (seconds: number): string => {
  const two = (value: number) => String(value).padStart(2, "0");
  const [h, m, s] = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60];
  return h ? `${h}:${two(m)}:${two(s)}` : `${m}:${two(s)}`;
};

/** The last result of a Calendar item that is in the feed. */
export const feedResult = (feed: Feed | null, item: string): FeedRound | undefined => (feed?.enabled ? feed.rounds.find((round) => round.from?.item === item) : undefined);

/** What stands in the stream, one after another. */
export type FeedRow =
  /** `at`: when it came, with its `round`; `read`: it was when the page was opened, and its words are quiet. */
  | { kind: "card"; id: string; round: string; at: string; card: FeedCard; read: boolean }
  /** The end of a scheduled action's cards: what of its result has none. */
  | { kind: "more"; id: string; round: string; at: string; count: number; from: FeedFrom };

/** What the last look came to, in a line that goes away: nothing new, or why it could not; empty when it found something. */
export const feedCameTo = (feed: Feed | null): string => (feed?.enabled ? feed.trouble || (feed.empty ? "Nothing new" : "") : "");

/** The rounds as rows: every card but those that wait, the newest on top whatever was read. `read` are the cards read when the page was opened. */
export function feedRows(feed: Feed, options: { saved?: boolean; waiting?: ReadonlySet<string>; read?: ReadonlySet<string> } = {}): FeedRow[] {
  const rows: FeedRow[] = [];
  for (const round of feed.rounds) {
    const cards = round.cards.filter((card) => (options.saved ? card.saved && !card.less : !options.waiting?.has(card.id)));
    rows.push(...cards.map((card): FeedRow => ({ kind: "card", id: card.id, round: round.id, at: round.madeAt, card, read: !options.saved && options.read?.has(card.id) === true })));
    if (cards.length && round.from && round.more && !options.saved) rows.push({ kind: "more", id: `more:${round.id}`, round: round.id, at: round.madeAt, count: round.more, from: round.from });
  }
  return rows;
}

/** The cards something was said about: a mark on them in the stream. */
export const feedTalked = (rows: readonly TimelineItem[]): ReadonlySet<string> =>
  new Set(rows.flatMap((row) => { const work = row.type === "message" ? (row as MessageTimelineItem).work : undefined; return work?.card ? [work.id] : []; }));

/** What the person and Brain said about a card, for its own page: their words, and Brain's until their next. */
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
 * How far a card's page has to move for a piece of it to stand between `from` and `to`; 0 when it does. One too tall for that
 * shows its end, or with `start` its beginning.
 */
export function feedReveal(at: { top: number; bottom: number; from: number; to: number; start: boolean }): number {
  const { top, bottom, from, to, start } = at;
  const by = Math.max(0, bottom - to);
  const move = start && top - by < from ? top - from : by;
  return Math.abs(move) < 2 ? 0 : move;
}
