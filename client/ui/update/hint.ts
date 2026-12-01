import { computed, platform, signal, Storage, untracked } from "nsh";
import { appUpdateMark, catUpdateHintOf, parseSeenUpdates, type SeenUpdates } from "../../core/update/hint";
import { catNeedsYou } from "../computer/state";
import { openPage } from "../shell/nav";
import { appUpdateOwner as owner } from "./update";

/**
 * The phone's update hint (core/update/hint): the ink dot on home's cat while this app's update has not been seen,
 * and the cat's tap that leads to it. What the person has seen is kept on the phone under `mewla:update_seen`.
 * Not on the Mac: Mewla for Mac says it with its Update button. (Elsewhere it lights only where the app has an update
 * of its own: Android's GitHub APK and iOS's TestFlight build; the web never has one.)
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

/** The ink dot on home's cat: this app's update waits, unseen, and nothing red is in front of it. */
export const catUpdateHint = computed(() => PHONE && !catNeedsYou() && catUpdateHintOf({ app: appUpdateMark(owner().state()), seen: seen() }));

/** The cat's tap: its computer page, or, while its dot is this app's update, Settings (the update first) over it. */
export function openCatPage(): void {
  if (untracked(catUpdateHint)) openPage({ name: "computer" }, { name: "settings" });
  else openPage({ name: "computer" });
}
