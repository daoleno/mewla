import { describe, expect, test } from "bun:test";
import { parseAndroidUpdateManifest, type UpdateHostInfo } from "./appUpdate";
import { catUpdateHintOf, parseSeenUpdates } from "./hint";
import { GET_NEW_APP_URLS, isOldApp, newAppUrl, parseMovedFlags } from "./moved";

const info = (appId: string): UpdateHostInfo => ({ distribution: "github-apk", appId, version: "0.4.58", build: "40899", arm64: true });
const live = { android: true, ios: true };

describe("the old app's pointer to the new one", () => {
  test("only the old app of each platform has one, and only once that platform's new app is real", () => {
    expect(newAppUrl("android", info("com.daoleno.mewla"), live)).toBe(GET_NEW_APP_URLS.android);
    expect(newAppUrl("ios", info("com.daoleno.mewla.preview"), live)).toBe(GET_NEW_APP_URLS.ios);
    expect(newAppUrl("ios", info("com.daoleno.mewla"), live)).toBe(GET_NEW_APP_URLS.ios);
    expect(newAppUrl("android", info("com.daoleno.mewla"), { android: false, ios: true })).toBe(null);
    expect(newAppUrl("ios", info("com.daoleno.mewla"), { android: true, ios: false })).toBe(null);
    expect(newAppUrl("android", info("com.daoleno.mewla"), null)).toBe(null);
  });

  test("the new app, Android's preview and debug identities, the Mac and the web have none", () => {
    for (const appId of ["ai.mewla", "com.daoleno.mewla.preview", "com.daoleno.mewla.debug"]) expect(newAppUrl("android", info(appId), live)).toBe(null);
    expect(newAppUrl("ios", info("ai.mewla"), live)).toBe(null);
    expect(newAppUrl("macos", info("com.daoleno.mewla"), live)).toBe(null);
    expect(isOldApp("android", null)).toBe(false);
  });

  test("moved.json reads strictly: only true turns a platform on", () => {
    expect(parseMovedFlags('{"android":true,"ios":false}')).toEqual({ android: true, ios: false });
    expect(parseMovedFlags('{"android":"yes"}')).toEqual({ android: false, ios: false });
    expect(parseMovedFlags("<html>")).toEqual({ android: false, ios: false });
    expect(parseMovedFlags("null")).toEqual({ android: false, ios: false });
  });

  test("the move card lights the cat's dot until Settings showed it", () => {
    expect(catUpdateHintOf({ app: null, moved: true, seen: {} })).toBe(true);
    expect(catUpdateHintOf({ app: null, moved: true, seen: { moved: "seen" } })).toBe(false);
    expect(catUpdateHintOf({ app: null, moved: false, seen: {} })).toBe(false);
    expect(parseSeenUpdates('{"app":"0.4.4","moved":"done"}')).toEqual({ app: "0.4.4", moved: "done" });
    expect(parseSeenUpdates('{"moved":"x"}')).toEqual({});
  });

  test("a release of the new app is nothing for the old app's update check, not a failure", () => {
    const manifest = { schema_version: 2, product: "mewla", version: "0.4.59", android: { package: "ai.mewla", version_name: "0.4.59", version_code: 40999 }, artifacts: [] };
    expect(parseAndroidUpdateManifest(JSON.stringify(manifest))).toBe(null);
    expect(() => parseAndroidUpdateManifest(JSON.stringify({ ...manifest, android: { ...manifest.android, package: "x.y" } }))).toThrow();
  });
});
