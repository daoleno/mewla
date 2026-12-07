import type { UpdateHostInfo } from "./appUpdate";

/**
 * Mewla moved to a new app id for Google Play and the App Store (owner, 2026-12-07: Android `ai.mewla`). A phone cannot
 * update one id into the other, so the old app only points at the new one: one card that goes once its button is
 * pressed, and a permanent Settings row. It opens one stable page per platform that mewla.ai redirects to wherever the
 * new app is (Play, the GitHub APK, the App Store, a page saying when), so the old app never needs another update when
 * those links change. Nothing shows before `moved.json` says that platform's download is real.
 */
export const MOVED_URL = "https://mewla.ai/get/moved.json";
export const GET_NEW_APP_URLS = { android: "https://mewla.ai/get/android", ios: "https://mewla.ai/get/ios" } as const;

/** The Android package the old app has (the new one is `ai.mewla`). */
export const LEGACY_ANDROID_PACKAGE = "com.daoleno.mewla";
/** The iOS bundle ids the old apps have: production and the TestFlight Preview. */
export const LEGACY_IOS_BUNDLE_IDS: readonly string[] = ["com.daoleno.mewla", "com.daoleno.mewla.preview"];

/** Which platforms' new app is real, from `moved.json`: `{"android": true, "ios": false}`; anything else is nothing yet. */
export interface MovedFlags {
  android: boolean;
  ios: boolean;
}

export function parseMovedFlags(text: string): MovedFlags {
  try {
    const value = JSON.parse(text) as unknown;
    const record = value && typeof value === "object" ? (value as Record<string, unknown>) : {};
    return { android: record.android === true, ios: record.ios === true };
  } catch {
    return { android: false, ios: false };
  }
}

/** Whether this build is the old app of its platform (Android's preview and debug identities are not). */
export function isOldApp(platform: string, info: UpdateHostInfo | null): boolean {
  if (!info) return false;
  if (platform === "android") return info.appId === LEGACY_ANDROID_PACKAGE;
  if (platform === "ios") return LEGACY_IOS_BUNDLE_IDS.includes(info.appId);
  return false;
}

/** Where the old app's card and row go, or null: this is not the old app, or its new app is not real yet. */
export function newAppUrl(platform: string, info: UpdateHostInfo | null, flags: MovedFlags | null): string | null {
  if (!flags || !isOldApp(platform, info)) return null;
  if (platform === "android") return flags.android ? GET_NEW_APP_URLS.android : null;
  return flags.ios ? GET_NEW_APP_URLS.ios : null;
}

/** What the card and the row say; the card is the one-time notice, the row is always there. */
export const MOVED_CARD = { title: "Mewla moved to a new app", subtitle: "Install it, pair once, then remove this one", button: "Get it" } as const;
export const MOVED_ROW_TITLE = "Get the new Mewla";
