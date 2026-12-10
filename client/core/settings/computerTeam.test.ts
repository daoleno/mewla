import { describe, expect, test } from "bun:test";
import type { StoredServer } from "../storedServerContract";
import { installMemoryPlatform } from "../testing/memoryPlatform";
import {
  allowUse,
  computersApartFrom,
  computersNotUsing,
  firstUse,
  computersWaitingFor,
  forgetEverywhere,
  pairKey,
  reviewComputers,
  waitingPairs,
  listComputers,
  serverForComputer,
  missedComputersMessage,
  otherComputerURLs,
  peersForDaemon,
  resetComputerTeamForTests,
  type ComputerPeer,
} from "./computerTeam";

const mac: StoredServer = {
  id: "mac",
  name: "Mac",
  url: "wss://swift-hill-a9de.m.mewla.ai/ws",
  daemonId: "a".repeat(32),
  daemonPublicKey: "1".repeat(64),
  transportKind: "link",
  transportPin: "2".repeat(64),
  linkRouteId: "3".repeat(32),
};
const linux: StoredServer = { id: "linux", name: "Linux", url: "wss://zen.example.com/ws", daemonId: "b".repeat(64), daemonPublicKey: "4".repeat(64), transportKind: "manual" };
const studio: StoredServer = { ...linux, id: "studio", name: "Studio", url: "wss://studio.example.com/ws", daemonId: "c".repeat(64) };

const deps = (peers: Record<string, ComputerPeer[]>, log: string[] = [], failConnect = false) => ({
  list: async (server: StoredServer) => {
    if (!peers[server.id]) throw new Error("offline");
    return peers[server.id];
  },
  connect: async (from: StoredServer, to: StoredServer) => {
    log.push(`${from.id}->${to.id}`);
    if (failConnect) throw new Error("no address");
  },
  allow: async (server: StoredServer, other: string) => void log.push(`${server.id} allows ${other.slice(0, 1)}`),
  now: () => 0,
});

const macOnLinux = (allowed?: boolean): ComputerPeer => ({ name: "Mac", device_id: `computer-${mac.daemonId.slice(0, 16)}`, direction: "inbound", online: true, allowed });
const linuxOnMac = (allowed?: boolean): ComputerPeer => ({ name: "Linux", daemon_id: linux.daemonId, direction: "outbound", online: true, allowed });

describe("one computer uses another only after the person's yes, one direction at a time", () => {
  test("two computers that never met are not joined: they wait for the yes", async () => {
    resetComputerTeamForTests();
    const log: string[] = [];
    await reviewComputers([mac, linux], deps({ mac: [], linux: [] }, log));
    expect(log).toEqual([]);
    expect(waitingPairs()).toEqual([{ key: pairKey(mac.daemonId, linux.daemonId), daemonIds: [mac.daemonId, linux.daemonId], joined: false }]);
    // The question names the current computer as the user when nobody dials.
    expect(firstUse(waitingPairs()[0], linux.daemonId)).toEqual({ user: linux.daemonId, used: mac.daemonId });
    expect(firstUse(waitingPairs()[0])).toEqual({ user: mac.daemonId, used: linux.daemonId });
    expect(computersWaitingFor(linux)).toEqual([mac.daemonId]);
  });

  test("a joined pair with no yes either way waits, and the question names the dialer as the user", async () => {
    resetComputerTeamForTests();
    const log: string[] = [];
    await reviewComputers([mac, linux], deps({ mac: [linuxOnMac(false)], linux: [macOnLinux(false)] }, log));
    expect(log).toEqual([]);
    expect(waitingPairs().map((pair) => [pair.joined, pair.dialer])).toEqual([[true, mac.daemonId]]);
    expect(firstUse(waitingPairs()[0], linux.daemonId)).toEqual({ user: mac.daemonId, used: linux.daemonId });
  });

  test("a one-way pair is settled, not waiting: the other way round is offered on the user's page, never asked", async () => {
    resetComputerTeamForTests();
    const log: string[] = [];
    // Linux lets the Mac use it; the Mac does not let Linux use it.
    await reviewComputers([mac, linux], deps({ mac: [linuxOnMac(false)], linux: [macOnLinux(true)] }, log));
    expect(log).toEqual([]);
    expect(waitingPairs()).toEqual([]);
    expect(computersWaitingFor(mac)).toEqual([]);
    expect(computersNotUsing(mac)).toEqual([linux.daemonId]);
    expect(computersNotUsing(linux)).toEqual([]);
  });

  test("a joined pair with the yes both ways is settled, as it was", async () => {
    resetComputerTeamForTests();
    await reviewComputers([mac, linux], deps({ mac: [linuxOnMac(true)], linux: [macOnLinux(true)] }));
    expect(waitingPairs()).toEqual([]);
    expect(computersNotUsing(mac)).toEqual([]);
    expect(computersNotUsing(linux)).toEqual([]);
  });

  test("a key one side forgot is not joined again by itself", async () => {
    resetComputerTeamForTests();
    const log: string[] = [];
    // The owner's Manjaro and Mac since 11-23: the Mac forgot Linux, Linux
    // still holds the Mac's old key. Nobody dials: it waits for the yes.
    await reviewComputers([mac, linux], deps({ mac: [], linux: [{ ...macOnLinux(false), online: false }] }, log));
    expect(log).toEqual([]);
    expect(computersWaitingFor(mac)).toEqual([linux.daemonId]);
  });

  test("a computer that does not answer is skipped", async () => {
    resetComputerTeamForTests();
    await reviewComputers([mac, linux, studio], deps({ linux: [], studio: [] }));
    expect(waitingPairs().map((pair) => pair.key)).toEqual([pairKey(linux.daemonId, studio.daemonId)]);
  });

  test("the yes introduces the two (the user dials the one it uses) and tells only the used one", async () => {
    resetComputerTeamForTests();
    const log: string[] = [];
    await reviewComputers([linux, studio], deps({ linux: [], studio: [] }));
    await allowUse(linux, studio, deps({ linux: [], studio: [] }, log));
    expect(log).toEqual(["linux->studio", "studio allows b"]);
    expect(waitingPairs()).toEqual([]);
    expect(computersNotUsing(linux)).toEqual([studio.daemonId]);
  });

  test("a Link-only used computer dials the user instead; the yes still goes to the used one alone", async () => {
    resetComputerTeamForTests();
    const log: string[] = [];
    await allowUse(linux, mac, deps({ mac: [], linux: [] }, log));
    expect(log).toEqual(["mac->linux", "mac allows b"]);
  });

  test("the yes to a joined pair tells the used one only; the other way round is its own yes", async () => {
    resetComputerTeamForTests();
    const log: string[] = [];
    await allowUse(mac, linux, deps({ mac: [linuxOnMac(false)], linux: [macOnLinux(false)] }, log));
    expect(log).toEqual(["linux allows a"]);
    expect(computersNotUsing(mac)).toEqual([linux.daemonId]);
    await allowUse(linux, mac, deps({ mac: [linuxOnMac(false)], linux: [macOnLinux(true)] }, log));
    expect(log).toEqual(["linux allows a", "mac allows b"]);
    expect(computersNotUsing(mac)).toEqual([]);
  });

  test("a yes to two that cannot meet says so and allows nothing", async () => {
    resetComputerTeamForTests();
    const log: string[] = [];
    await expect(allowUse(linux, studio, deps({ linux: [], studio: [] }, log, true))).rejects.toThrow("no address");
    expect(log).toEqual(["linux->studio", "studio->linux"]);
    expect(computersApartFrom(linux)).toEqual([studio.daemonId]);
    expect(computersApartFrom(mac)).toEqual([]);
  });

  test("one look at a time: a second call joins the first", async () => {
    resetComputerTeamForTests();
    let lists = 0;
    const slow = { ...deps({}), list: async () => (lists++, []) };
    await Promise.all([reviewComputers([linux, studio], slow), reviewComputers([linux, studio], slow)]);
    expect(lists).toBe(2);
  });
});

describe("removing a computer", () => {
  test("every other computer that answers forgets it; the others are reported", async () => {
    const told: string[] = [];
    const missed = await forgetEverywhere(mac, [mac, linux, studio], async (current, daemonId, other) => {
      if (current.id === "studio") throw new Error("offline");
      told.push(`${current.id} forgets ${daemonId === other.daemonId ? other.id : "?"}`);
    });
    expect(told).toEqual(["linux forgets mac"]);
    expect(missed.map((server) => server.id)).toEqual(["studio"]);
    expect(missedComputersMessage(mac, missed)).toEqual({
      title: "Studio didn't answer",
      detail: 'It still works with Mac. On it, run mewla computers remove "Mac".',
    });
    expect(missedComputersMessage(mac, [])).toBeNull();
  });

  test("a computer that never answers does not hold the removal past its time", async () => {
    const missed = await forgetEverywhere(mac, [linux], () => new Promise(() => {}), 10);
    expect(missed.map((server) => server.id)).toEqual(["linux"]);
  });
});

describe("peers and addresses", () => {
  test("a peer is matched by daemon id, or by the start of it in its device id", () => {
    const peers: ComputerPeer[] = [
      { name: "x", daemon_id: "B".repeat(64), direction: "outbound", online: true },
      { name: "y", device_id: `computer-${"c".repeat(16)}`, direction: "inbound", online: true },
      { name: "z", device_id: "computer-cc", direction: "inbound", online: true },
    ];
    expect(peersForDaemon(peers, linux.daemonId).map((p) => p.name)).toEqual(["x"]);
    expect(peersForDaemon(peers, studio.daemonId).map((p) => p.name)).toEqual(["y"]);
    expect(peersForDaemon(peers, "")).toEqual([]);
  });

  test("the phone's own Link tunnel is never passed to another computer", () => {
    expect(otherComputerURLs(mac)).toEqual([]);
    expect(otherComputerURLs({ ...mac, transportCandidates: [{ name: "Manual", kind: "manual", url: "https://mac.example.com/ws" }] })).toEqual(["https://mac.example.com"]);
    expect(otherComputerURLs(linux)).toEqual(["https://zen.example.com"]);
  });

  test("the list is asked for with the device's signature", async () => {
    const seen: Array<{ url: string; auth: string | null }> = [];
    installMemoryPlatform({
      fetch: async (url, init) => {
        seen.push({ url: String(url), auth: new Headers(init?.headers).get("Authorization") });
        return new Response(JSON.stringify({ computers: [{ name: "Studio", daemon_id: studio.daemonId, direction: "outbound", online: true }] }));
      },
    });
    const peers = await listComputers(linux);
    expect(peers.map((p) => p.name)).toEqual(["Studio"]);
    expect(seen[0].url).toBe("https://zen.example.com/computers");
    expect(seen[0].auth?.startsWith("Device ")).toBe(true);
  });
});

describe("serverForComputer", () => {
  const MAC_ID = "fdce8164daf8e28d2e8a9ca286925ccb69d9eca64b80795e3dacf771c46d3f35";
  test("finds the other computer by its id, or the start of it", () => {
    const servers = [
      { id: "linux", daemonId: "aa".repeat(32) },
      { id: "mac", daemonId: MAC_ID },
    ] as StoredServer[];
    expect(serverForComputer(servers, MAC_ID, "linux")?.id).toBe("mac");
    expect(serverForComputer(servers, MAC_ID.slice(0, 16), "linux")?.id).toBe("mac");
    expect(serverForComputer(servers, MAC_ID, "mac")).toBeNull();
    expect(serverForComputer(servers, "fdce", "linux")).toBeNull();
    expect(serverForComputer(servers, undefined, "linux")).toBeNull();
  });
});
