import { computed, platform, signal, Storage, untracked } from "nsh";
import { appUpdateMark, catUpdateHintOf, parseSeenUpdates, type SeenUpdates } from "../../core/update/hint";
import { catNeedsYou } from "../computer/state";
import { catOpen, openPage } from "../shell/nav";
import { appUpdateOwner as owner } from "./update";
import { newAppLink, openNewApp } from "./moved";

/**
 * The phone's update hint (core/update/hint): the ink dot on home's cat while this app's update has not been seen,
 * and the cat's tap that leads to it. What the person has seen is kept on the phone under `mewla:update_seen`.
 * Not on the Mac: Mewla for Mac says it with its Update button. (Elsewhere it lights only where the app has an update
 * of its own: Android's GitHub APK and Play build and iOS's TestFlight build; the web never has one.)
 */

const PHONE = platform.os !== "macos";
const SEEN_KEY = "mewla:update_seen";
const seen = signal<SeenUpdates | null>(null);
if (PHONE)
  void Storage.getItem(SEEN_KEY)
    .then((raw) => seen.set({ ...parseSeenUpdates(raw), ...untracked(seen) }))
    .catch(() => seen.set({}));

/** Settings showed this app's update row: the cat lets it go for this version. */
export function markAppUpdateSeen(): void {
  const mark = appUpdateMark(untracked(() => owner().state()));
  const now = untracked(seen) ?? {};
  if (!mark || now.app === mark) return;
  seen.set({ ...now, app: mark });
  void Storage.setItem(SEEN_KEY, JSON.stringify({ ...now, app: mark })).catch(() => {});
}

/** The old app's move card (core/update/moved.ts) shows, at the top of Settings, until its button is pressed. */
export const movedCard = computed(() => PHONE && newAppLink() !== null && seen() !== null && seen()!.moved !== "done");

function markMoved(moved: "seen" | "done"): void {
  const now = untracked(seen) ?? {};
  if (now.moved === "done" || now.moved === moved) return;
  seen.set({ ...now, moved });
  void Storage.setItem(SEEN_KEY, JSON.stringify({ ...now, moved })).catch(() => {});
}

/** Settings showed the move card: the cat's dot goes, the card stays. */
export function markMovedSeen(): void {
  markMoved("seen");
}

/** The card's button: opens the new app's page and lets the card go (the row in About stays). */
export function getNewApp(): void {
  markMoved("done");
  void openNewApp();
}

/** The ink dot on home's cat: this app's update (or the move card) waits, unseen, and nothing red is in front of it. */
export const catUpdateHint = computed(() => PHONE && !catNeedsYou() && catUpdateHintOf({ app: appUpdateMark(owner().state()), moved: movedCard(), seen: seen() }));

/**
 * The cat's tap on a phone: its computer page in from the left, where the cat is (ui/home/CatPanel.tsx); while its dot
 * is this app's update, Settings (the update first) over the page, as `openCatPage`.
 */
export function openCatSideways(): void {
  if (untracked(catUpdateHint)) openCatPage();
  else catOpen.set(true);
}

/** The cat's tap: its computer page, or, while its dot is this app's update, Settings (the update first) over it. */
export function openCatPage(): void {
  if (untracked(catUpdateHint)) openPage({ name: "computer" }, { name: "settings" });
  else openPage({ name: "computer" });
}
