import { cleanup, effect, openUrl, signal, Storage, untracked } from "nsh";
import { actOnFeed, getFeed, type FeedAction } from "../../core/feed/api";
import { feedCard, withCard, withSeen, type Feed, type FeedCard } from "../../core/feed/feed";
import { failureText } from "../../core/more/daemon";
import type { StoredServer } from "../../core/storedServerContract";
import { canShareAddress, copyAddress, shareAddress } from "../enrollment/address";
import { connected, daemon } from "../more/daemon";
import { current } from "../session";
import { nav } from "../shell/nav";

/**
 * The feed of the current computer (Settings › Labs › Feed): a stream of things out in the world, made there by the
 * person's own agent (daemon/feed). While its switch is off, nothing of it is in the app but the switch.
 * A switch of computer drops all of it.
 */
/** null until the computer answered, and while it runs a Mewla without a feed (the switch stays hidden). */
export const feed = signal<Feed | null>(null);
export const feedSwitch = signal<{ busy: boolean; error: string }>({ busy: false, error: "" });

/** The computers it was on for when last read: the app opens with the cat where it will stay (ui/home/BoxCat.tsx). */
const KEPT_KEY = "mewla:v1:feed_on";
const kept = signal<readonly string[]>([]);
void Storage.getItem(KEPT_KEY).then((raw) => {
  const ids = raw ? (JSON.parse(raw) as unknown) : null;
  if (Array.isArray(ids)) kept.set(ids.filter((id): id is string => typeof id === "string"));
}).catch(() => {});
function keep(id: string, on: boolean): void {
  if (untracked(kept).includes(id) === on) return;
  const next = [...untracked(kept).filter((one) => one !== id), ...(on ? [id] : [])];
  kept.set(next);
  void Storage.setItem(KEPT_KEY, JSON.stringify(next)).catch(() => {});
}
export const feedOn = (): boolean => feed()?.enabled ?? kept().includes(current()?.id ?? "");

/** Where the person is in the stream: its row, how far past its start, and the round on top then. */
export const feedPlace = signal<{ row: string; offset: number; top: string } | null>(null);
/** What the feed has to say for a moment. */
export const feedNotice = signal("");

const here = (server: StoredServer) => daemon()?.server.id === server.id;

/** The computer's feed as it now is; null: its Mewla has none, so nothing of it stays here. While a tap waits for its answer the feed is read again after it. */
function take(server: StoredServer, now: Feed | null): void {
  keep(server.id, now?.enabled === true);
  if (!here(server)) return;
  if (acting > 0) missed = true;
  else feed.set(now);
}

let owner = "";
/** Follows the current computer's feed for as long as the caller's scope lives. */
export function followFeed(): void {
  effect(() => {
    const at = daemon();
    const up = connected();
    untracked(() => {
      const id = at?.server.id ?? "";
      if (id !== owner) {
        owner = id;
        feed.set(null);
        feedSwitch.set({ busy: false, error: "" });
        feedPlace.set(null);
      }
      if (!at || !up) return;
      const read = () => void getFeed(at.server)
        .then((now) => take(at.server, now))
        // Not reached now: what was known stays, and the next connect asks.
        .catch(() => {});
      cleanup(at.on("feed_changed", read));
      read();
    });
  });
}

/** What the person did that the computer has not answered yet: a read made meanwhile would undo it on screen. */
let acting = 0;
let missed = false;
/** A tap was answered: what the computer sent meanwhile is read now. */
function acted(server: StoredServer): void {
  acting -= 1;
  if (acting > 0 || !missed) return;
  missed = false;
  if (here(server)) void getFeed(server).then((now) => take(server, now), () => {});
}
async function act(action: FeedAction, shown?: (now: Feed) => Feed): Promise<boolean> {
  const server = daemon()?.server;
  const before = untracked(feed);
  if (!server || !before) return false;
  if (shown) feed.set(shown(before));
  acting += 1;
  try {
    const now = await actOnFeed(server, action);
    acted(server);
    if (now) take(server, now);
    return true;
  } catch (failure) {
    acted(server);
    if (here(server)) {
      if (shown) void getFeed(server).then((now) => take(server, now), () => here(server) && feed.set(before));
      feedNotice.set(failureText(failure, "That didn't finish"));
    }
    return false;
  }
}

export function chooseFeed(on: boolean): void {
  const server = daemon()?.server;
  if (!server || feedSwitch().busy) return;
  feedSwitch.set({ busy: true, error: "" });
  void actOnFeed(server, { action: "set", enabled: on }).then(
    (now) => {
      if (now) take(server, now);
      if (here(server)) feedSwitch.set({ busy: false, error: "" });
    },
    (failure) => here(server) && feedSwitch.set({ busy: false, error: failureText(failure, "That didn't finish") }),
  );
}

/** Its page, over the one shown; at `card` when a message about one opened it. */
export function openFeed(card = ""): void {
  if (!untracked(feedOn) || untracked(nav.routes).at(-1)?.name === "feed") return;
  nav.push({ name: "feed", ...(card ? { card } : {}) });
}
/** Its key: to it, and back to where the person was. */
export const toggleFeed = () => (untracked(nav.routes).at(-1)?.name === "feed" ? nav.pop() : openFeed());

/** A round now, on top: the person pulled the stream down. */
export const askAgain = () => act({ action: "again" });
/** The round that goes on from `round`: they near its end. Told once; the computer asks nothing twice either. */
const asked = new Set<string>();
export function askMore(round: string): void {
  const key = `${owner}|${round}`;
  const server = daemon()?.server;
  if (asked.has(key) || !server) return;
  asked.add(key);
  void actOnFeed(server, { action: "more", round }).then((now) => now && take(server, now), () => asked.delete(key));
}

/** Rounds told as seen, so one that stays on screen tells once. */
const told = new Set<string>();
export function sawRound(round: string): void {
  const key = `${owner}|${round}`;
  if (told.has(key)) return;
  told.add(key);
  const server = daemon()?.server;
  if (server) void actOnFeed(server, { action: "seen", round }).then(() => {
    const now = untracked(feed);
    if (here(server) && now) feed.set(withSeen(now, round));
  }, () => told.delete(key));
}

export const saveCard = (card: FeedCard) => act({ action: "card", card: card.id, did: card.saved ? "unsave" : "save" }, (now) => withCard(now, card.id, { saved: !card.saved }));
export const lessLike = (card: FeedCard) => act({ action: "card", card: card.id, did: card.less ? "more" : "less" }, (now) => withCard(now, card.id, { less: !card.less }));
/** `instead`: the wish said another way. */
export const tellFeed = (text: string, instead = "") => act({ action: "say", text, ...(instead ? { at: instead } : {}) });
export const takeBack = (at: string) => act({ action: "unsay", at }, (now) => ({ ...now, said: now.said.filter((said) => said.at !== at) }));

/** The card's own page, in the browser. */
export function openSource(card: FeedCard): void {
  void openUrl(card.url).then(() => void act({ action: "card", card: card.id, did: "open" }), () => feedNotice.set("Couldn't open the page."));
}

/** The headline and its link: why the card is here is about the person, and stays. */
export async function shareCard(card: FeedCard): Promise<void> {
  if (canShareAddress() && (await shareAddress(card.url, card.headline))) return;
  feedNotice.set((await copyAddress(card.url)) ? "Link copied" : "Couldn't copy the link.");
}

/** A card this computer still has, by id: what the person's message about it opens. */
export const heldCard = (id: string) => feedCard(feed(), id);
