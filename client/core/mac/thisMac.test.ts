import { describe, expect, test } from "bun:test";
import type { StoredServer } from "../storedServerContract";
import { thisMacComputerWords, anywhereState, ownEntryPlan, phonesAndBrowsers, removedDevices, seenWords, NOT_RUNNING, thisMacSays } from "./thisMac";

const now = new Date(2026, 10, 20, 14, 5);
const at = (d: number, h: number, m = 0) => new Date(2026, 10, d, h, m).toISOString();

describe("This Mac's phones and browsers", () => {
  test("last active first, in quiet relative words; not the other computers, not this app", () => {
    const rows = phonesAndBrowsers([
      { id: "mac-app", name: "Mewla for Mac", added_at: at(20, 9), last_seen_at: at(20, 14, 4), app_platform: "desktop" },
      { id: "pixel", name: "Pixel 9", added_at: at(1, 9), last_seen_at: at(20, 14, 3), app_platform: "android" },
      { id: "home", name: "home-server", kind: "computer", added_at: at(1, 9), last_seen_at: at(20, 14, 4) },
      { id: "tab", name: "Tablet", added_at: at(1, 9), last_seen_at: at(20, 11, 50), app_platform: "android" },
      { id: "chrome", name: "Chrome", added_at: at(1, 9), last_seen_at: at(12, 9), app_platform: "web" },
      { id: "iphone", name: "iPhone", added_at: at(1, 9), last_seen_at: at(19, 21), app_platform: "ios" },
      { id: "ipad", name: "iPad", added_at: at(1, 9), last_seen_at: at(16, 21), app_platform: "ios" },
    ], "mac-app", now);
    expect(rows.map((row) => [row.name, row.icon, row.seen, row.recent])).toEqual([
      ["Pixel 9", "phone", "Just now", true],
      ["Tablet", "phone", "2 h ago", true],
      ["iPhone", "phone", "17 h ago", true],
      ["iPad", "phone", "4 days ago", true],
      ["Chrome", "browser", "Nov 12", false],
    ]);
    // A row says nothing under its name unless it must: what it is and its pairing are its detail.
    expect(rows.map((row) => row.twin + row.by)).toEqual(["", "", "", "", ""]);
    expect(rows[0].kind).toBe("Android");
    expect(rows[0].paired).toBe("Paired Nov 1");
  });
  // The owner's This Mac, 12-17 (shape only): the phone reinstalled (a new key; the old one answered 2.5 h more), this
  // app moved to a new id (its old pairing stopped a minute before), two browsers used side by side.
  test("one device, one row: an older pairing it replaced folds in; this app's own old pairing goes with it", () => {
    const rows = phonesAndBrowsers([
      { id: "phone-old", name: "测试手机", added_at: new Date(2026, 9, 15).toISOString(), last_seen_at: at(8, 7, 43), app_platform: "android", app_version: "0.4.58" },
      { id: "phone-new", name: "测试手机", added_at: at(8, 5, 4), last_seen_at: at(20, 14), app_platform: "android", app_version: "0.4.81" },
      { id: "mac-old", name: "Mewla for Mac", added_at: at(1, 3), last_seen_at: at(13, 14, 21), app_platform: "desktop", app_version: "0.4.72" },
      { id: "mac-app", name: "Mewla for Mac", added_at: at(13, 14, 22), last_seen_at: at(20, 14, 4), app_platform: "desktop", app_version: "0.4.87" },
      { id: "web-a", name: "Mewla Web (Test)", added_at: at(5, 6, 18), last_seen_at: at(18, 9), app_platform: "web", app_version: "0.4.51" },
      { id: "web-b", name: "Mewla Web (Test)", added_at: at(5, 6, 26), last_seen_at: at(6, 1) },
    ], "mac-app", now);
    expect(rows.map((row) => [row.id, row.name, row.recent])).toEqual([
      ["phone-new", "测试手机", true],
      ["web-a", "Mewla Web (Test)", true],
      ["web-b", "Mewla Web (Test)", false],
    ]);
    expect(rows[0].earlier).toEqual([{ id: "phone-old", words: "Mewla 0.4.58 · Oct 15 – Nov 8" }]);
    expect(rows[0].twin).toBe("");
    // Two used side by side stay two, told apart (paired the same day: by the start of their ids).
    expect(rows.slice(1).map((row) => [row.twin, row.earlier.length])).toEqual([["ID weba", 0], ["ID webb", 0]]);
  });
  test("the fold is undone by the person (kept apart) and by the device itself (seen again later)", () => {
    const devices = [
      { id: "old", name: "Pixel", added_at: at(1, 9), last_seen_at: at(10, 9), app_platform: "android" },
      { id: "new", name: "Pixel", added_at: at(10, 8), last_seen_at: at(20, 14), app_platform: "android" },
    ];
    expect(phonesAndBrowsers(devices, "me", now).map((row) => [row.id, row.earlier.length, row.apart])).toEqual([["new", 1, false]]);
    const apart = phonesAndBrowsers(devices, "me", now, new Set(["old"]));
    expect(apart.map((row) => [row.id, row.twin, row.apart])).toEqual([["new", "Paired Nov 10", false], ["old", "Paired Nov 1", true]]);
    // The old one answered after the new one was paired, beyond a handover: two devices.
    const both = phonesAndBrowsers([{ ...devices[0], last_seen_at: at(20, 13) }, devices[1]], "me", now);
    expect(both.map((row) => row.id)).toEqual(["new", "old"]);
    // Another platform of the same name is another device.
    expect(phonesAndBrowsers([{ ...devices[0], app_platform: "ios" }, devices[1]], "me", now)).toHaveLength(2);
  });
  test("a device a Session paired says which Session and when; one the person paired says nothing", () => {
    const rows = phonesAndBrowsers([
      { id: "a", name: "Test phone", added_at: at(20, 14, 2), last_seen_at: at(20, 14, 3), app_platform: "android", paired_by: { session: "mh-1", name: "codex" } },
      { id: "b", name: "Pixel", added_at: at(1, 9), last_seen_at: at(20, 13), app_platform: "android" },
      { id: "c", name: "Old test", added_at: at(19, 9), last_seen_at: at(19, 10), app_platform: "android", paired_by: { session: "mh-2" } },
    ], "mac-app", now);
    expect(rows.map((row) => [row.name, row.by])).toEqual([
      ["Test phone", "Paired by codex Just now"],
      ["Pixel", ""],
      ["Old test", "Paired by mh-2 Yesterday"],
    ]);
  });
  test("a computer's words ask only what needs the person, and say a Session's pairing; a removed computer is not a removed phone", () => {
    const addedAt = new Date(2026, 10, 20, 14, 2).getTime();
    expect(thisMacComputerWords({ pairedIn: true, allowed: true, addedBy: { session: "mh-1", name: "codex" }, addedAt }, now).words).toBe("Paired by codex Just now");
    expect(thisMacComputerWords({ pairedIn: true, allowed: true }, now)).toEqual({ words: "", waiting: false });
    expect(thisMacComputerWords({ pairedIn: true, allowed: false }, now)).toEqual({ words: "Waiting for your yes", waiting: true });
    expect(removedDevices([{ id: "c", name: "mini", kind: "computer", removed_at: at(20, 14, 1), removed_by: { session: "mh-1" } }], now)).toEqual([]);
  });
  test("a device a Session removed says which Session and when, latest first", () => {
    expect(removedDevices([
      { id: "x", name: "Old", removed_at: at(19, 9), removed_by: { session: "mh-1", name: "codex" } },
      { id: "y", name: "", removed_at: at(20, 14, 1), removed_by: { session: "mh-2", name: "claude" } },
      { id: "z", name: "Gone", removed_at: at(2, 9), removed_by: { session: "mh-2", name: "claude" } },
    ], now)).toEqual([
      { id: "y", name: "Device", detail: "removed by claude", seen: "Just now", recent: true },
      { id: "x", name: "Old", detail: "removed by codex", seen: "Yesterday", recent: true },
      { id: "z", name: "Gone", detail: "removed by claude", seen: "Nov 2", recent: false },
    ]);
  });
  test("two of one name paired the same day are told apart by the start of their ids; a unique name gets none", () => {
    const rows = phonesAndBrowsers([
      { id: "a1b2c3d4-0000-4000-8000-000000000001", name: "Pixel", added_at: at(8, 9), last_seen_at: at(20, 14), app_platform: "android", app_version: "0.4.76" },
      { id: "f9e8d7c6-0000-4000-8000-000000000002", name: "Pixel", added_at: at(8, 15), last_seen_at: at(20, 13), app_platform: "android", app_version: "0.4.76" },
      { id: "0011aabb-0000-4000-8000-000000000003", name: "iPad", added_at: at(8, 9), last_seen_at: at(20, 12), app_platform: "ios" },
    ], "mac-app", now);
    expect(rows.map((row) => [row.twin, row.kind])).toEqual([
      ["ID a1b2c3", "Android · Mewla 0.4.76"],
      ["ID f9e8d7", "Android · Mewla 0.4.76"],
      ["", "iPhone"],
    ]);
  });
  test("earlier today is the time", () => {
    expect(seenWords(at(20, 9, 30), now)).toBe("09:30");
    expect(seenWords("", now)).toBe("");
  });
});


// Owner 11-23: Mewla for Mac always has its own computer, at its own loopback address, once.
describe("This Mac's own entry", () => {
  const KEY = "ab".repeat(32);
  const LOCAL = "ws://127.0.0.1:9876/ws";
  const mac = (id: string, url: string, extra: Partial<StoredServer> = {}): StoredServer => ({ id, name: "MacBook Pro", url, daemonId: "cd".repeat(32), daemonPublicKey: KEY, ...extra });
  const manjaro: StoredServer = { id: "m", name: "manjaro", url: "wss://manjaro.example/ws", daemonId: "ef".repeat(32), daemonPublicKey: "12".repeat(32) };

  test("none (the person removed it): paired again over loopback; the other computers untouched", () => {
    expect(ownEntryPlan([manjaro], KEY, LOCAL, "m")).toEqual({ keep: null, drop: [], rewrite: false });
  });

  test("already at its loopback address: kept as it is", () => {
    const own = mac("s1", LOCAL);
    expect(ownEntryPlan([manjaro, own], KEY.toUpperCase(), LOCAL, "m")).toEqual({ keep: own, drop: [], rewrite: false });
  });

  test("an old pairing by the hosted name, or upgraded to Mewla Relay: moved to loopback in place (same id)", () => {
    const hosted = mac("s1", "wss://quiet-otter.m.mewla.ai/ws");
    expect(ownEntryPlan([manjaro, hosted], KEY, LOCAL, "m")).toEqual({ keep: hosted, drop: [], rewrite: true });
    const relay = mac("s1", "wss://quiet-otter.m.mewla.ai/ws", { transportKind: "link", transportPin: "44".repeat(32), linkRouteId: "33".repeat(16) });
    expect(ownEntryPlan([relay], KEY, LOCAL, null)).toMatchObject({ keep: relay, rewrite: true });
  });

  test("two entries for this Mac: the loopback one stays, the other goes (no second MacBook Pro)", () => {
    const hosted = mac("s1", "wss://quiet-otter.m.mewla.ai/ws");
    const own = mac("s2", LOCAL);
    expect(ownEntryPlan([hosted, manjaro, own], KEY, LOCAL, "s1")).toEqual({ keep: own, drop: ["s1"], rewrite: false });
  });

  test("two old ones and none at loopback: the current one is moved, the other goes", () => {
    const a = mac("s1", "wss://quiet-otter.m.mewla.ai/ws");
    const b = mac("s2", "ws://192.168.1.20:9876/ws");
    expect(ownEntryPlan([a, b], KEY, LOCAL, "s2")).toEqual({ keep: b, drop: ["s1"], rewrite: true });
  });
});

describe("thisMacSays: one rule for the pane, the row and the starting window", () => {
  const REFUSED = "macOS is not letting Mewla start";
  test("the join's own reason first, in every state", () => {
    expect(thisMacSays({ problem: REFUSED, state: { entry: "none" }, words: "" })).toBe(REFUSED);
    expect(thisMacSays({ problem: REFUSED, state: { entry: "current", kind: "offline", diagnosis: "Server unreachable" }, words: "Offline · Server unreachable" })).toBe(REFUSED);
    expect(thisMacSays({ problem: REFUSED, state: { entry: "other", check: "offline" }, words: "Offline · last seen 00:34" })).toBe(REFUSED);
  });
  test("its daemon not answering reads the same in the three states", () => {
    expect(thisMacSays({ problem: NOT_RUNNING, state: { entry: "none" }, words: "" })).toBe(NOT_RUNNING);
    expect(thisMacSays({ problem: "", state: { entry: "current", kind: "offline", diagnosis: "Server unreachable" }, words: "Offline · Server unreachable" })).toBe(NOT_RUNNING);
    expect(thisMacSays({ problem: "", state: { entry: "current", kind: "offline", diagnosis: "Daemon refused connection" }, words: "Offline" })).toBe(NOT_RUNNING);
    expect(thisMacSays({ problem: "", state: { entry: "current", kind: "offline" }, words: "Offline" })).toBe(NOT_RUNNING);
    // The 0.4.27 gate (h1): its entry beside the current computer, its daemon stopped: not "Offline · last seen".
    expect(thisMacSays({ problem: "", state: { entry: "other", check: "offline" }, words: "Offline · last seen 00:34" })).toBe(NOT_RUNNING);
    expect(thisMacSays({ problem: "", state: { entry: "other" }, words: "Offline · last seen 00:34" })).toBe(NOT_RUNNING);
    expect(thisMacSays({ problem: "", state: { entry: "other" }, words: "Offline" })).toBe(NOT_RUNNING);
  });
  test("its own check outranks the current computer's view of it", () => {
    expect(thisMacSays({ problem: "", state: { entry: "other", check: "online" }, words: "Offline · last seen 00:34" })).toBe("Online");
    expect(thisMacSays({ problem: "", state: { entry: "other", check: "online" }, words: "Online · 1 needs you" })).toBe("Online · 1 needs you");
  });
  test("no entry and no reason: starting; other causes and live states keep their words", () => {
    expect(thisMacSays({ problem: "", state: { entry: "none" }, words: "" })).toBe("Starting…");
    expect(thisMacSays({ problem: "", state: { entry: "current", kind: "offline", diagnosis: "Daemon rejected handshake" }, words: "Offline · Daemon rejected handshake" })).toBe("Offline · Daemon rejected handshake");
    expect(thisMacSays({ problem: "", state: { entry: "current", kind: "online" }, words: "Online" })).toBe("Online");
    expect(thisMacSays({ problem: "", state: { entry: "current", kind: "connecting" }, words: "Connecting…" })).toBe("Connecting…");
    expect(thisMacSays({ problem: "", state: { entry: "other", check: "unpaired" }, words: "Pair again" })).toBe("Pair again");
  });
});

// The 12-13 gap: Anywhere showed a Wi‑Fi code (after Allow trusted LAN) on a Mac no phone could reach off that Wi‑Fi.
describe("Pair a phone's Anywhere", () => {
  const relay = { phone_link: "mewla://settings?v=3&p=relay", phone_relay: true };
  const lan = { phone_link: "mewla://settings?p=lan" };
  test("the code only when it goes through Mewla Relay", () => {
    expect(anywhereState(relay, { signed_in: true, remote_access: true })).toBe("code");
    expect(anywhereState(lan, { signed_in: true, remote_access: true })).toBe("connecting");
  });
  test("a Mac that is not signed in offers the sign-in, whatever Wi‑Fi code it has", () => {
    expect(anywhereState(lan, { signed_in: false })).toBe("sign_in");
    expect(anywhereState(null, null)).toBe("sign_in");
  });
  test("signed in for Friends alone: remote access turns on with no new sign-in", () => {
    expect(anywhereState(lan, { signed_in: true, remote_access: false })).toBe("turn_on");
  });
});

describe("a device's detail (edit in place)", () => {
  test("what it is, where it paired from and when it was last seen, exactly; every pairing the row stands for", () => {
    const rows = phonesAndBrowsers([
      { id: "web-1", name: "Office laptop", added_at: at(20, 19, 10), last_seen_at: at(20, 19, 19), app_platform: "web", app_version: "0.4.97",
        paired_from: { ip: "203.0.113.9", via: "remote access", user_agent: "Mozilla/5.0", browser: "Chrome on macOS" } },
      { id: "web-2", name: "Chrome on macOS", added_at: at(20, 19, 10), last_seen_at: at(20, 14, 0), app_platform: "web", paired_from: { browser: "Chrome on macOS" } },
      { id: "old", name: "Pixel", added_at: at(1, 9), last_seen_at: at(10, 9), app_platform: "android", app_version: "0.4.58" },
      { id: "new", name: "Pixel", added_at: at(10, 8), last_seen_at: at(20, 14), app_platform: "android", app_version: "0.4.81" },
      { id: "never", name: "Ghost", added_at: at(1, 9), last_seen_at: "" },
    ], "me", now);
    const byId = Object.fromEntries(rows.map((row) => [row.id, row]));
    expect(byId["web-1"].kind).toBe("Chrome on macOS · Mewla 0.4.97");
    expect(byId["web-1"].paired).toBe("Paired Nov 20 from 203.0.113.9 · remote access");
    expect(byId["web-1"].lastSeen).toBe("Last seen Nov 20, 19:19");
    // Named as its browser already: the kind says only that it is one.
    expect(byId["web-2"].kind).toBe("Browser");
    expect(byId["new"].ids).toEqual(["new", "old"]);
    expect(byId["new"].lastSeen).toBe("Last seen Nov 20, 14:00");
    expect(byId["never"].lastSeen).toBe("");
  });
});
