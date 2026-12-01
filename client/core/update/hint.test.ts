import { describe, expect, test } from "bun:test";
import type { AndroidUpdateArtifact } from "./appUpdate";
import { appUpdateMark, catUpdateHintOf, parseSeenUpdates } from "./hint";

const update: AndroidUpdateArtifact = { version: "0.4.4", versionCode: 40400, fileName: "mewla-android-arm64-v0.4.4.apk", url: "https://x/y.apk", sha256: "c".repeat(64), size: 1 };

describe("the cat's update dot", () => {
  test("a waiting release not seen yet lights it; seen, none, or before storage is read, it stays plain", () => {
    expect(catUpdateHintOf({ app: "0.4.4", seen: {} })).toBe(true);
    expect(catUpdateHintOf({ app: "0.4.4", seen: { app: "0.4.4" } })).toBe(false);
    expect(catUpdateHintOf({ app: "0.4.5", seen: { app: "0.4.4" } })).toBe(true);
    expect(catUpdateHintOf({ app: null, seen: {} })).toBe(false);
    expect(catUpdateHintOf({ app: "0.4.4", seen: null })).toBe(false);
  });

  test("the mark is the waiting release, through download and install; none once current", () => {
    expect(appUpdateMark({ kind: "available", update })).toBe("0.4.4");
    expect(appUpdateMark({ kind: "downloading", update, progress: 0.5 })).toBe("0.4.4");
    expect(appUpdateMark({ kind: "ready", update, fileName: update.fileName })).toBe("0.4.4");
    expect(appUpdateMark({ kind: "current" })).toBe(null);
    expect(appUpdateMark({ kind: "hidden" })).toBe(null);
  });

  test("what is stored reads leniently", () => {
    expect(parseSeenUpdates(null)).toEqual({});
    expect(parseSeenUpdates("nope")).toEqual({});
    expect(parseSeenUpdates("[1]")).toEqual({});
    expect(parseSeenUpdates('{"app":"0.4.4","computers":{"a":"0.4.4"}}')).toEqual({ app: "0.4.4" });
  });
});
