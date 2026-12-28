import { describe, expect, test } from "bun:test";
import { allowedShare, couldShare, GROUPS, groupedKinds, KINDS, parsePhoneKinds, parsePhoneLook, sharedBy } from "./data";
import { phoneLinkTarget } from "./link";

const NOW = Date.parse("2026-03-10T12:00:00Z");
const look = {
  sources: [
    { kind: "steps", app: "This phone", package: "android", newest: "2026-03-10T11:58:30+00:00" },
    { kind: "sleep", app: "Band", package: "com.example.band", newest: "2026-03-10T07:00:00+00:00" },
    { kind: "steps", app: "Band", package: "com.example.band", newest: "2026-03-08T07:00:00+00:00" },
  ],
  missing: [],
  apps: [
    { app: "Band", package: "com.example.band", allowed: true, page: false },
    { app: "Runner", package: "com.example.runner", allowed: false, page: false },
  ],
};

describe("the phone's data", () => {
  test("a kind this app does not know, or a state it does not know, is left out", () => {
    const status = { computer: "a", kinds: [{ kind: "health", state: "connected", allowed: ["steps", 3], background: true }, { kind: "dreams", state: "off" }, { kind: "health", state: "???" }] };
    expect(parsePhoneKinds(status)).toEqual([{ kind: "health", state: "connected", allowed: ["steps"], background: true }]);
    expect(parsePhoneKinds(null)).toBeNull();
    expect(parsePhoneKinds({})).toBeNull();
  });

  test("each app once, the freshest first, with what it shares", () => {
    expect(sharedBy("health", parsePhoneLook(look)!, NOW)).toEqual([
      { package: "android", app: "This phone", what: "Steps", newest: "1m" },
      { package: "com.example.band", app: "Band", what: "Steps, sleep", newest: "5h" },
    ]);
  });

  test("an app that could share and has not is the way on", () => {
    expect(couldShare(parsePhoneLook(look)!)).toEqual([{ package: "com.example.runner", app: "Runner", allowed: false }]);
  });

  test("says how much of a kind the person allowed", () => {
    const health = { kind: "health", state: "connected" as const, allowed: ["steps", "sleep"], background: true };
    expect(allowedShare(health)).toBe("2 of 7");
    expect(allowedShare({ ...health, allowed: ["steps", "distance", "active_calories", "sleep", "heart_rate", "oxygen", "workouts"] })).toBe("All");
    expect(allowedShare({ ...health, allowed: ["steps", "distance", "active_calories", "heart_rate", "oxygen", "workouts"] })).toBe("All but sleep");
    const photos = { kind: "photos", state: "connected" as const, allowed: ["photos", "videos", "places"], background: true };
    expect(allowedShare(photos)).toBe("All");
    expect(allowedShare({ ...photos, allowed: ["photos"] })).toBe("Only photos");
    expect(allowedShare({ ...photos, allowed: ["chosen", "places"] })).toBe("Selected");
    const place = { kind: "location", state: "connected" as const, allowed: ["approximate"], background: false };
    expect(allowedShare(place)).toBe("Approximate");
    expect(allowedShare({ ...place, allowed: ["exact"] })).toBe("Exact");
    expect(allowedShare({ ...place, kind: "sms", allowed: ["messages"] })).toBe("All");
  });

  test("a kind with nothing to read is on or off", () => {
    expect(allowedShare({ kind: "microphone", state: "connected", allowed: ["microphone"], background: true })).toBe("On");
  });

  test("the page's groups hold every kind once, in the page's order, whatever order the phone names them in", () => {
    const every = Object.keys(KINDS).map((kind) => ({ kind, state: "off" as const, allowed: [], background: true }));
    const groups = groupedKinds([...every].reverse());
    expect(groups.map((g) => g.title)).toEqual(Object.values(GROUPS).filter((title) => groups.some((g) => g.title === title)));
    expect(groups.flatMap((g) => g.kinds.map((k) => k.kind)).sort()).toEqual(Object.keys(KINDS).sort());
    expect(groups[0]!.kinds.map((k) => k.kind)).toEqual(["contacts", "sms", "call_log", "calling"]);
    // A group with nothing in it is not drawn.
    expect(groupedKinds([every.find((k) => k.kind === "photos")!]).map((g) => g.title)).toEqual(["Media and files"]);
  });

  test("its link goes to the same computer as Phone use's, on its own path", () => {
    const server = { id: "a", url: "http://desk.local:9877", daemonId: "a".repeat(64) };
    expect(phoneLinkTarget(server, undefined, "/phone/data")).toEqual({ serverId: "a", url: "ws://desk.local:9877/phone/data", daemonId: "a".repeat(64) });
    const relayed = { ...server, url: "wss://relay.example.com:443/r", transportKind: "link" as const, transportPin: "b".repeat(64) };
    expect(phoneLinkTarget(relayed, "ws://127.0.0.1:40001/ws", "/phone/data")?.endpoints).toEqual(["wss://relay.example.com/phone/data"]);
  });
});
