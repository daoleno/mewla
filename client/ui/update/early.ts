import { host, platform, signal, Storage, untracked } from "nsh";

/**
 * Settings → Labs → Early updates: this phone also takes the package of every change merged into main that passed the
 * app's own checks (.github/workflows/ota-early.yml), minutes after the merge, not only the releases. Off until turned
 * on, and kept on this phone. Android only: Apple lets an app download no feature it has not reviewed (guideline
 * 2.5.2, scripts/ios-ota.py), so an iPhone has no early feed and no switch.
 */
const KEY = "mewla:v1:early_updates";

/** The host names the feed beside the one this app reads (OtaLaunch.earlyFeed); null in a build that takes no packages. */
const feed = platform.os === "android" ? (host.params as { earlyFeed?: string } | undefined)?.earlyFeed ?? null : null;

export const earlyUpdatesOffered = feed !== null;
export const earlyUpdates = signal(false);

let loading: Promise<void> | null = null;
export function loadEarlyUpdates(): Promise<void> {
  if (!feed) return Promise.resolve();
  return (loading ??= Storage.getItem(KEY).then((raw) => earlyUpdates.set(raw === "on"), () => {}));
}

export async function keepEarlyUpdates(on: boolean): Promise<void> {
  await loadEarlyUpdates();
  earlyUpdates.set(on);
  await (on ? Storage.setItem(KEY, "on") : Storage.removeItem(KEY));
}

/** The early feed when the person chose it. */
export function chosenEarlyFeed(): string | null {
  return untracked(earlyUpdates) ? feed : null;
}
