import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import nacl from "../vendor/nacl";
import { resetDaemonProofsForTests } from "../daemonProof";
import { buildServerAssertionPayload } from "../deviceAuthContract";
import { createAttachmentUploadOperation, uploadTiming, type UploadHost } from "../files/uploads";
import { alreadyPairedWith, pairingProblem, pairingTarget, pairWith, readPairingLink } from "../pairFlow";
import { phoneLinkTarget } from "../phone/link";
import type { LinkTunnels } from "../platform";
import { bytesToHex } from "../protocolCrypto";
import { diagnoseConnectionIssue } from "../settings/connectionIssue";
import { mergeStoredServer, normalizeStoredServers, plainAddress, type StoredServer } from "../storedServerContract";
import { getServers, saveServer, updateServer } from "../servers";
import { FakeSocket, installMemoryPlatform } from "../testing/memoryPlatform";
import { Transport, transportTiming } from "../transport";
import { addressSettled, onAddressAsked, provenAddressPin, secureAddressURL, transportKeyBinding } from "./addressPin";
import { invalidateStoredServerTransport, pathsAfresh, resetLinkTransportForTests, resolveStoredServerURL, serverURLNow, transportFailed } from "./pinnedTransport";
import { linkRouteBinding } from "./routeUpgrade";

// Home network and Tailscale pairings (`mewla --lan`), encrypted: the daemon's port takes TLS with its transport key
// beside plain HTTP, and the app that knows the key goes only through a tunnel pinned to it.
const keys = nacl.sign.keyPair.fromSeed(new Uint8Array(32).fill(9));
const other = nacl.sign.keyPair.fromSeed(new Uint8Array(32).fill(8));
const PUBLIC_KEY = bytesToHex(keys.publicKey);
const DAEMON_ID = bytesToHex(new Uint8Array(new Bun.CryptoHasher("sha256").update(keys.publicKey).digest()));
const PIN = "4".repeat(64);
const DESK = "ws://192.168.1.20:9876/ws";

const desk = (extra: Partial<StoredServer> = {}): StoredServer => ({
  id: "srv", name: "Desk", url: DESK, daemonId: DAEMON_ID, daemonPublicKey: PUBLIC_KEY, transportKind: "manual", ...extra,
});

function sign(domain: string, binding: Uint8Array, signer = keys): string {
  const prefix = new TextEncoder().encode(`${domain}\u0000`);
  const signed = new Uint8Array(prefix.length + binding.length);
  signed.set(prefix);
  signed.set(binding, prefix.length);
  return bytesToHex(nacl.sign.detached(signed, signer.secretKey));
}

/** The `transport_key` the daemon sends (daemon/server/transport_key.go). */
function keyFrame(input: { pin?: string; signedPin?: string; signer?: nacl.SignKeyPair; issuedAtMs?: number; domain?: string } = {}) {
  const pin = input.pin ?? PIN;
  const issuedAtMs = input.issuedAtMs ?? Date.now();
  const binding = transportKeyBinding({ daemonId: DAEMON_ID, daemonPublicKey: PUBLIC_KEY, transportPin: input.signedPin ?? pin, issuedAtMs });
  return { type: "transport_key", version: 1, transport_pin: pin, issued_at_ms: issuedAtMs, signature: sign(input.domain ?? "mewla-transport-key-v1", binding, input.signer) };
}

/** An older mewla on Mewla Relay names the same key in its route (daemon/server/link_route.go). */
function routeFrame() {
  const candidates = [{ name: "region-a", url: "wss://quiet-otter.a.link.test/ws" }];
  const issuedAtMs = Date.now();
  const routeId = "3".repeat(32);
  const binding = linkRouteBinding({ daemonId: DAEMON_ID, daemonPublicKey: PUBLIC_KEY, routeId, transportPin: PIN, issuedAtMs, candidates })!;
  return { type: "link_route", version: 1, route_id: routeId, transport_pin: PIN, candidates, issued_at_ms: issuedAtMs, signature: sign("mewla-link-route-v1", binding) };
}

/** Host tunnels: loopback ports from 4100 on; `fails` says why a dial fails, `hold` keeps it from landing. */
function fakeTunnels() {
  let next = 4100;
  const state = { fails: "", hold: null as Promise<void> | null, open: new Map<string, number>(), started: [] as string[] };
  const tunnels: LinkTunnels = {
    async start(key, host, port, pin, mode) {
      const local = next++;
      state.started.push(`${host}:${port} ${pin === PIN ? "pinned" : "other pin"} ${mode}`);
      const { hold, fails } = state;
      await hold;
      if (fails) throw new Error(fails);
      state.open.set(key, local);
      return { port: local, rttMs: 3 };
    },
    stop: async (key) => void state.open.delete(key),
    events: async () => [],
  };
  return { ...state, state, tunnels };
}

const answerJSON = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
function pairAnswer(init?: RequestInit) {
  const challenge = JSON.parse(String(init?.body)).challenge as string;
  const timestamp = new Date().toISOString();
  const purpose = "mewla-pair-challenge";
  return answerJSON({
    daemon_id: DAEMON_ID, daemon_public_key: PUBLIC_KEY,
    proof: { purpose, timestamp, nonce: challenge, signature: bytesToHex(nacl.sign.detached(buildServerAssertionPayload(purpose, DAEMON_ID, timestamp, challenge), keys.secretKey)) },
  });
}

/** The code `mewla pair` prints for a plain address, with `s=` (daemon/pairlink ConnectLink, WithTransportPin). */
function code(pin: string | null = PIN, url = "ws://192.168.1.20:9876"): string {
  const address = new TextEncoder().encode(url);
  const payload = Buffer.concat([Buffer.from([1, address.length >> 8, address.length & 0xff]), address, keys.publicKey, Buffer.alloc(32, 0xcd)]);
  return `mewla://settings?p=${payload.toString("base64url")}&n=Desk${pin === null ? "" : `&s=${Buffer.from(pin, "hex").toString("base64url")}`}`;
}

beforeEach(() => resetLinkTransportForTests());
afterEach(() => {
  installMemoryPlatform();
  resetDaemonProofsForTests();
});

describe("which addresses can be encrypted with the computer's key", () => {
  test("a plain one off this device; not loopback, an encrypted one or no address", () => {
    expect(plainAddress(DESK)).toEqual({ host: "192.168.1.20", port: 9876, path: "/ws" });
    expect(plainAddress("ws://desk.local/ws")).toEqual({ host: "desk.local", port: 80, path: "/ws" });
    expect(plainAddress("ws://[fd7a::1]:9876/ws")).toEqual({ host: "fd7a::1", port: 9876, path: "/ws" });
    for (const url of ["ws://127.0.0.1:9876/ws", "ws://localhost:9876/ws", "ws://[::1]:9876/ws", "wss://mewla.example.com/ws", ""]) expect(plainAddress(url)).toBeNull();
    expect(secureAddressURL("ws://desk.local/ws")).toBe("wss://desk.local:80/ws");
    expect(secureAddressURL("ws://[fd7a::1]:9876/ws", "/phone/data")).toBe("wss://[fd7a::1]:9876/phone/data");
  });

  test("the pairing keeps the key only there, and an app from before it reads the same pairing without one", () => {
    const stored = (server: StoredServer) => normalizeStoredServers([server])[0]?.transportPin;
    expect(stored(desk({ transportPin: PIN }))).toBe(PIN);
    expect(stored(desk({ transportPin: PIN, url: "ws://127.0.0.1:9876/ws" }))).toBeUndefined();
    expect(stored(desk({ transportPin: PIN, url: "wss://mewla.example.com/ws" }))).toBeUndefined();
    expect(stored(desk({ transportPin: "nonsense" }))).toBeUndefined();
    expect(stored(desk())).toBeUndefined();
  });
});

describe("a pairing that holds the key", () => {
  test("goes through one pinned tunnel for every caller, and never in plain", async () => {
    const host = fakeTunnels();
    installMemoryPlatform({ linkTunnels: host.tunnels });
    const server = desk({ transportPin: PIN });
    // Before there is a tunnel, a caller that cannot wait gets the address encrypted, which only a pin would take.
    expect(serverURLNow(server)).toBe("wss://192.168.1.20:9876/ws");
    expect(await Promise.all([resolveStoredServerURL(server), resolveStoredServerURL(server)])).toEqual(["ws://127.0.0.1:4100/ws", "ws://127.0.0.1:4100/ws"]);
    expect(serverURLNow(server)).toBe("ws://127.0.0.1:4100/ws");
    expect(host.started).toEqual(["192.168.1.20:9876 pinned measure"]);
    // The connection failed: its tunnel is closed, and the next one is dialed afresh.
    await transportFailed(server);
    expect(host.open.size).toBe(0);
    expect(await resolveStoredServerURL(server)).toBe("ws://127.0.0.1:4101/ws");
    await invalidateStoredServerTransport(server);
    expect(host.open.size).toBe(0);
  });

  test("says why there is no connection in the address's words, and never falls back to plain", async () => {
    const host = fakeTunnels();
    installMemoryPlatform({ linkTunnels: host.tunnels });
    const server = desk({ transportPin: PIN });
    for (const [words, said] of [
      ["Mewla Relay transport certificate pin mismatch.", "192.168.1.20 answered with another key than the one paired. Scan a new pairing code."],
      ["Mewla Relay closed the connection before the computer answered.", "192.168.1.20 did not answer as the computer paired."],
      ["This phone could not connect to Mewla Relay.", "192.168.1.20 could not be reached."],
    ]) {
      host.state.fails = words;
      await expect(resolveStoredServerURL(server)).rejects.toThrow(said);
      expect(serverURLNow(server)).toBe("wss://192.168.1.20:9876/ws");
      await Bun.sleep(0);
    }
    expect(host.open.size).toBe(0);
  });

  test("a dial left hanging on the network before is not waited on, and closes when it lands", async () => {
    const host = fakeTunnels();
    installMemoryPlatform({ linkTunnels: host.tunnels });
    const server = desk({ transportPin: PIN });
    let land = () => {};
    host.state.hold = new Promise((resolve) => (land = resolve));
    const before = resolveStoredServerURL(server);
    await Bun.sleep(0);
    host.state.hold = null;
    pathsAfresh(server);
    expect(await resolveStoredServerURL(server)).toBe("ws://127.0.0.1:4101/ws");
    land();
    // Whoever still waits gets the tunnel in use.
    expect(await before).toBe("ws://127.0.0.1:4101/ws");
    expect([...host.open.values()]).toEqual([4101]);
  });

  test("a computer let go while it is dialed opens no tunnel again", async () => {
    const host = fakeTunnels();
    installMemoryPlatform({ linkTunnels: host.tunnels });
    const server = desk({ transportPin: PIN });
    let land = () => {};
    host.state.hold = new Promise((resolve) => (land = resolve));
    const before = resolveStoredServerURL(server);
    await Bun.sleep(0);
    await invalidateStoredServerTransport(server);
    land();
    await expect(before).rejects.toThrow("could not be reached");
    expect(host.open.size).toBe(0);
    expect(host.started).toHaveLength(1);
  });

  test("a browser, which carries no tunnel, and this computer's own app go on as they were", async () => {
    installMemoryPlatform({ os: "web" });
    expect(await resolveStoredServerURL(desk({ transportPin: PIN }))).toBe(DESK);
    expect(serverURLNow(desk())).toBe(DESK);
    const host = fakeTunnels();
    installMemoryPlatform({ linkTunnels: host.tunnels });
    const own = desk({ url: "ws://127.0.0.1:9876/ws", transportPin: PIN });
    expect(await resolveStoredServerURL(own)).toBe(own.url);
    expect(host.started).toEqual([]);
  });

  test("the phone's own link (Phone use, phone data) goes to the same address, pinned", () => {
    expect(phoneLinkTarget(desk({ transportPin: PIN }), "ws://127.0.0.1:4100/ws", "/phone/data")).toEqual({
      serverId: "srv", daemonId: DAEMON_ID, url: "ws://127.0.0.1:4100/phone/data", pin: PIN, endpoints: ["wss://192.168.1.20:9876/phone/data"],
    });
    expect(phoneLinkTarget(desk())).toEqual({ serverId: "srv", daemonId: DAEMON_ID, url: "ws://192.168.1.20:9876/phone/device" });
  });

  test("the look at why it does not connect asks through the tunnel, and in plain not at all", async () => {
    const host = fakeTunnels();
    const asked: string[] = [];
    installMemoryPlatform({ linkTunnels: host.tunnels });
    const deps = { fetch: async (url: string) => { asked.push(url); throw new Error("reset"); }, authorization: async () => "Mewla x" };
    await diagnoseConnectionIssue({ server: desk({ transportPin: PIN }) }, deps);
    expect(asked).toEqual(["http://127.0.0.1:4100/health"]);
    await transportFailed(desk({ transportPin: PIN }));
    host.state.fails = "This phone could not connect to Mewla Relay.";
    const issue = await diagnoseConnectionIssue({ server: desk({ transportPin: PIN }) }, deps);
    expect(issue).toMatchObject({ code: "network_unreachable", raw: "192.168.1.20 could not be reached." });
    expect(asked).toHaveLength(1);
  });
});

describe("a phone already paired learns the key over the connection it has", () => {
  test("is signed on the same bytes the daemon signs (daemon/link TestTransportKeyBindingPayloadIsLineForLine)", () => {
    const binding = transportKeyBinding({ daemonId: "aa".repeat(32), daemonPublicKey: "bb".repeat(32), transportPin: "cc".repeat(32), issuedAtMs: 1700000000000 });
    expect(new TextDecoder().decode(binding)).toBe(`1\n${"aa".repeat(32)}\n${"bb".repeat(32)}\n${"cc".repeat(32)}\n1700000000000`);
  });

  test("takes it on the daemon key's signature, once a tunnel pinned to it reached the address", async () => {
    const host = fakeTunnels();
    installMemoryPlatform({ linkTunnels: host.tunnels });
    expect(await provenAddressPin(desk(), keyFrame())).toBe(PIN);
    expect(host.started).toEqual(["192.168.1.20:9876 pinned measure"]);
    expect(host.open.size).toBe(0);
    // An older mewla on Mewla Relay says no transport_key; its signed route names the same key.
    expect(await provenAddressPin(desk(), routeFrame())).toBe(PIN);
  });

  test("leaves the pairing as it is on anything else: a proxy's address, another signature, a stale key, a browser", async () => {
    const host = fakeTunnels();
    installMemoryPlatform({ linkTunnels: host.tunnels });
    for (const frame of [
      keyFrame({ signer: other }),
      keyFrame({ signedPin: "5".repeat(64) }),
      keyFrame({ domain: "mewla-link-route-v1" }),
      keyFrame({ issuedAtMs: Date.now() - 25 * 60 * 60 * 1000 }),
      { ...keyFrame(), version: 2 },
      { ...keyFrame(), type: "direct_addresses" },
      { type: "transport_key" },
    ]) expect(await provenAddressPin(desk(), frame)).toBeNull();
    for (const server of [desk({ url: "ws://127.0.0.1:9876/ws" }), desk({ url: "wss://mewla.example.com/ws" }), desk({ transportPin: PIN }), desk({ transportKind: "link", transportPin: PIN, linkRouteId: "3".repeat(32) })])
      expect(await provenAddressPin(server, keyFrame())).toBeNull();
    expect(host.started).toEqual([]);
    host.state.fails = "Mewla Relay closed the connection before the computer answered.";
    expect(await provenAddressPin(desk(), keyFrame())).toBeNull();
    installMemoryPlatform({ os: "web" });
    expect(await provenAddressPin(desk(), keyFrame())).toBeNull();
  });

  test("the open connection moves onto the tunnel at once, with nothing disconnected, its header bound to the key", async () => {
    const host = fakeTunnels();
    const sockets: FakeSocket[] = [];
    installMemoryPlatform({
      linkTunnels: host.tunnels,
      openSocket: (url, protocols) => {
        const socket = new FakeSocket(url, protocols);
        sockets.push(socket);
        setTimeout(() => socket.open(), 0);
        return socket;
      },
    });
    const transport = new Transport(desk());
    const states: string[] = [];
    transport.connect();
    await Bun.sleep(20);
    expect(sockets.map((socket) => socket.url)).toEqual([DESK]);
    transport.onState((state) => states.push(state));
    const moved: unknown[] = [];
    transport.on("moved", (frame) => moved.push(frame.path));
    transport.adopt(desk({ transportPin: PIN }));
    await Bun.sleep(50);
    expect(sockets.map((socket) => socket.url)).toEqual([DESK, "ws://127.0.0.1:4100/ws"]);
    expect(states).toEqual([]);
    expect(moved).toEqual(["address"]);
    transport.send({ type: "hello" });
    expect(sockets[0].sent.some((text) => text.includes("hello"))).toBe(false);
    expect(sockets[1].sent.some((text) => text.includes("hello"))).toBe(true);
    // authSubprotocol carries the header: v2, bound to the key.
    expect(boundTo(sockets[0])).toBe("");
    expect(boundTo(sockets[1])).toBe(`pin:${PIN}`);
    // It stays there: no further moves are looked for.
    expect(host.started).toHaveLength(1);
    transport.close();
  });

  test("a move that fails leaves the connection it has, and is tried again", async () => {
    const host = fakeTunnels();
    const sockets: FakeSocket[] = [];
    installMemoryPlatform({
      linkTunnels: host.tunnels,
      openSocket: (url, protocols) => {
        const socket = new FakeSocket(url, protocols);
        sockets.push(socket);
        setTimeout(() => socket.open(), 0);
        return socket;
      },
    });
    const wait = transportTiming.moveCheckMs;
    transportTiming.moveCheckMs = 10;
    try {
      const transport = new Transport(desk());
      transport.connect();
      await Bun.sleep(20);
      host.state.fails = "This phone could not connect to Mewla Relay.";
      transport.adopt(desk({ transportPin: PIN }));
      await Bun.sleep(15);
      expect(sockets).toHaveLength(1);
      expect(transport.state).toBe("connected");
      host.state.fails = "";
      await Bun.sleep(400);
      expect(sockets.map((socket) => socket.url.startsWith("ws://127.0.0.1:"))).toEqual([false, true]);
      transport.close();
    } finally {
      transportTiming.moveCheckMs = wait;
    }
  });
});

/** What the socket's device header names (`Mewla v2:<device>:<daemon>:<time>:<nonce>:<binding>:<signature>`), as its subprotocol carries it. */
function boundTo(socket: FakeSocket): string {
  const text = socket.protocols.map((protocol) => {
    const encoded = protocol.split(".").at(-1) ?? "";
    return Buffer.from(encoded, "base64url").toString("utf8");
  }).join("\n");
  const binding = /v2:[^:]*:[^:]*:[^:]*:[^:]*:([^:]*):/.exec(text)?.[1];
  return binding ? Buffer.from(binding, "base64url").toString("utf8") : "";
}

describe("the phone asks a plain address for its key before anything else goes there", () => {
  /** The computer behind the address: its own key, and what it says to a header bound to `boundTo`. */
  function computer(shown: string | Error, own = PIN) {
    const host = fakeTunnels();
    const asked: string[] = [];
    let peeks = 0;
    let pinOf = "";
    const linkTunnels: LinkTunnels = {
      ...host.tunnels,
      start: (key, at, port, pin, mode) => { pinOf = pin; return host.tunnels.start(key, at, port, pin, mode); },
      peek: async () => { peeks++; if (shown instanceof Error) throw shown; return shown; },
    };
    const install = () => installMemoryPlatform({
      os: "android",
      linkTunnels,
      fetch: async (url, init) => {
        asked.push(String(url));
        if (String(url).endsWith("/pair")) return pairAnswer(init);
        const [, , , , nonce, binding] = new Headers(init?.headers).get("Authorization")!.replace(/^\S+\s+/, "").split(":");
        // daemon/server requestBinding: only its own key, over TLS with that key.
        if (Buffer.from(binding ?? "", "base64url").toString() !== `pin:${own}`) return new Response("binding", { status: 401 });
        const purpose = "mewla-probe-challenge";
        const timestamp = new Date().toISOString();
        return answerJSON({ proof: { purpose, timestamp, nonce, signature: bytesToHex(nacl.sign.detached(buildServerAssertionPayload(purpose, DAEMON_ID, timestamp, nonce), keys.secretKey)) } });
      },
    });
    install();
    return { host, asked, pinUsed: () => pinOf, peeks: () => peeks };
  }

  test("a computer that has not updated is encrypted from its first connection on, and the pairing keeps the key", async () => {
    const { host, asked, peeks } = computer(PIN);
    const heard: string[] = [];
    onAddressAsked((id, url, pin) => heard.push(`${id} ${url} ${pin}`));
    expect(addressSettled(desk())).toBe(false);
    expect(serverURLNow(desk())).toBe("wss://192.168.1.20:9876/ws");
    expect(await Promise.all([resolveStoredServerURL(desk()), resolveStoredServerURL(desk())])).toEqual(["ws://127.0.0.1:4101/ws", "ws://127.0.0.1:4101/ws"]);
    expect(asked).toEqual(["http://127.0.0.1:4100/auth-check"]);
    expect(peeks()).toBe(1);
    expect(heard).toEqual([`srv ${DESK} ${PIN}`]);
    expect(addressSettled(desk())).toBe(true);
    expect(host.open.size).toBe(1);
  });

  test("a key the computer does not call its own (someone in the middle) is not taken", async () => {
    const { host, pinUsed } = computer("5".repeat(64));
    expect(await resolveStoredServerURL(desk())).toBe(DESK);
    expect(pinUsed()).toBe("5".repeat(64));
    expect(host.open.size).toBe(0);
  });

  test("a proxy that takes no TLS, or a host without the question, goes on in plain, asked once", async () => {
    for (const shown of ["", new Error("no handler for link.peek")]) {
      resetLinkTransportForTests();
      const { asked, peeks } = computer(shown);
      expect(await resolveStoredServerURL(desk())).toBe(DESK);
      expect(await resolveStoredServerURL(desk())).toBe(DESK);
      expect([asked.length, peeks()]).toEqual([0, 1]);
    }
  });

  test("a computer that does not answer is not tried in plain, and is asked again", async () => {
    const { peeks } = computer(new Error("192.168.1.20 could not be reached."));
    await expect(resolveStoredServerURL(desk())).rejects.toThrow("192.168.1.20 could not be reached.");
    await expect(resolveStoredServerURL(desk())).rejects.toThrow("192.168.1.20 could not be reached.");
    expect(peeks()).toBe(2);
    expect(addressSettled(desk())).toBe(false);
  });

  test("a code that names no key pairs through the key the address shows, unproved and not kept", async () => {
    const { asked, host } = computer(PIN);
    const paired = await pairWith(readPairingLink(code(null))!);
    expect(asked).toEqual(["http://127.0.0.1:4100/pair"]);
    expect(paired.transportPin).toBeUndefined();
    expect(host.open.size).toBe(0);
  });
});

describe("a pairing code that names the key", () => {
  test("pairs through the tunnel from the first request on, and keeps the key", async () => {
    const host = fakeTunnels();
    const asked: string[] = [];
    installMemoryPlatform({ os: "android", linkTunnels: host.tunnels, fetch: async (url, init) => { asked.push(String(url)); return pairAnswer(init); } });
    const payload = readPairingLink(code())!;
    expect(payload).toMatchObject({ url: DESK, name: "Desk", transportPin: PIN });
    expect(await pairingTarget(payload)).toMatchObject({ url: DESK, host: "192.168.1.20:9876", transportPin: PIN });
    const paired = await pairWith(payload);
    expect(asked).toEqual(["http://127.0.0.1:4100/pair"]);
    expect(host.open.size).toBe(0);
    expect(paired).toMatchObject({ url: DESK, transportKind: "manual", transportPin: PIN });
    expect((await saveServer(paired)).transportPin).toBe(PIN);
    expect((await getServers())[0].transportPin).toBe(PIN);
  });

  test("names the address, not the tunnel, when the computer is not reached", async () => {
    const host = fakeTunnels();
    host.state.fails = "This phone could not connect to Mewla Relay.";
    installMemoryPlatform({ os: "android", linkTunnels: host.tunnels });
    const problem = pairingProblem(await pairWith(readPairingLink(code())!).catch((error) => error));
    expect(problem.title).toBe("Can't reach your computer");
    expect(problem.detail).toContain("192.168.1.20:9876");
    expect(problem.detail).not.toContain("127.0.0.1");
    host.state.fails = "";
    installMemoryPlatform({ os: "android", linkTunnels: host.tunnels, fetch: () => Promise.reject(new Error("reset")) });
    const lost = pairingProblem(await pairWith(readPairingLink(code())!).catch((error) => error));
    expect(lost.detail).toContain("192.168.1.20:9876");
    expect(lost.detail).not.toContain("127.0.0.1");
    expect(host.open.size).toBe(0);
  });

  test("in a browser pairs at the address as before; a broken key is no code", async () => {
    const asked: string[] = [];
    installMemoryPlatform({ os: "web", fetch: async (url, init) => { asked.push(String(url)); return pairAnswer(init); } });
    const paired = await pairWith(readPairingLink(code())!);
    expect(asked).toEqual(["http://192.168.1.20:9876/pair"]);
    expect(paired.transportPin).toBeUndefined();
    expect(readPairingLink(`${code(null)}&s=abcd`)).toBeNull();
    expect(readPairingLink(code(null))?.transportPin).toBeUndefined();
  });

  test("pairs the same computer again without asking only under the key held; a code with none leaves it held", async () => {
    installMemoryPlatform({ os: "android", linkTunnels: fakeTunnels().tunnels });
    const held = [desk({ transportPin: PIN })];
    const asks = async (text: string, servers: StoredServer[]) => {
      const payload = readPairingLink(text)!;
      return !alreadyPairedWith(servers, payload, await pairingTarget(payload));
    };
    expect(await asks(code(), held)).toBe(false);
    expect(await asks(code(null), held)).toBe(false);
    expect(await asks(code("5".repeat(64)), held)).toBe(true);
    // First seen in a code: anyone can make one, so the person is asked.
    expect(await asks(code(), [desk()])).toBe(true);
    const again = mergeStoredServer({ name: "", url: DESK, daemonId: DAEMON_ID, daemonPublicKey: PUBLIC_KEY, transportKind: "manual" }, held, () => "new");
    expect(again.server).toMatchObject({ id: "srv", transportPin: PIN });
  });
});

describe("the computer's address changed by hand", () => {
  test("another address of a private network keeps the key; a name, where a proxy may answer, learns it afresh", async () => {
    installMemoryPlatform();
    const saved = await saveServer(desk({ transportPin: PIN }));
    expect((await updateServer(saved.id, { name: "Studio" }))?.transportPin).toBe(PIN);
    expect((await updateServer(saved.id, { url: "http://192.168.1.77:9876" }))?.transportPin).toBe(PIN);
    expect((await updateServer(saved.id, { url: "http://desk.local:8080" }))?.transportPin).toBeUndefined();
    expect((await updateServer(saved.id, { transportPin: PIN }))?.transportPin).toBe(PIN);
    expect((await updateServer(saved.id, { url: "https://mewla.example.com" }))?.transportPin).toBeUndefined();
  });
});

describe("a file sent to an encrypted address", () => {
  const timing = { ...uploadTiming };
  beforeEach(() => Object.assign(uploadTiming, { reachMs: 60, againMs: 2 }));
  afterEach(() => Object.assign(uploadTiming, timing));

  const photo = { uri: "content://camera/IMG_1", name: "IMG_1.jpg", mimeType: "image/jpeg", size: 9 };
  /** The host's upload: `answer` settles each one, by the URL it was asked for. */
  function uploads(answer: (url: string, count: number) => Promise<void>) {
    const urls: string[] = [];
    const host: UploadHost = {
      upload: async ({ url }) => {
        urls.push(url);
        await answer(url, urls.length);
        return { status: 200, body: JSON.stringify({ path: "/state/uploads/IMG_1.jpg", name: "IMG_1.jpg" }) };
      },
      cancel: () => {},
      onProgress: () => () => {},
    };
    return { urls, host };
  }

  // v0.5.35's release run: the connection dropped while the camera was in front, so its tunnel was closed; the photo went
  // out in the moment before the next one was up, to the address itself, whose certificate the phone refuses.
  test("waits for the tunnel after the connection dropped, as a photo just taken does", async () => {
    const h = fakeTunnels();
    installMemoryPlatform({ linkTunnels: h.tunnels });
    const server = desk({ transportPin: PIN });
    await resolveStoredServerURL(server);
    await transportFailed(server);
    const sent = uploads(async () => {});
    expect((await createAttachmentUploadOperation(photo, server, sent.host).result).path).toBe("/state/uploads/IMG_1.jpg");
    expect(sent.urls).toEqual(["http://127.0.0.1:4101/upload"]);
  });

  // v0.5.36's release run: Android hands the photo over a moment before it lets the app back on the network.
  test("asks again while the computer is not reached yet, and says so when it stays away", async () => {
    const h = fakeTunnels();
    installMemoryPlatform({ linkTunnels: h.tunnels });
    const server = desk({ transportPin: PIN });
    h.state.fails = "This phone could not connect to Mewla Relay.";
    const sent = uploads(async () => {});
    const photoSent = createAttachmentUploadOperation(photo, server, sent.host).result;
    while (h.state.started.length < 3) await new Promise((resolve) => setTimeout(resolve, 1));
    expect(sent.urls).toEqual([]);
    h.state.fails = "";
    await photoSent;
    expect(sent.urls).toHaveLength(1);

    await transportFailed(server);
    h.state.fails = "This phone could not connect to Mewla Relay.";
    await expect(createAttachmentUploadOperation(photo, server, sent.host).result).rejects.toThrow("192.168.1.20 could not be reached.");
    expect(sent.urls).toHaveLength(1);
  });

  test("goes once more through the new tunnel when the one it went through was closed under it, and only then", async () => {
    const h = fakeTunnels();
    installMemoryPlatform({ linkTunnels: h.tunnels });
    const server = desk({ transportPin: PIN });
    await resolveStoredServerURL(server);
    const dropped = uploads(async (_, count) => {
      if (count > 1) return;
      await transportFailed(server);
      throw new Error("Connection reset");
    });
    expect((await createAttachmentUploadOperation(photo, server, dropped.host).result).path).toBe("/state/uploads/IMG_1.jpg");
    expect(dropped.urls).toEqual(["http://127.0.0.1:4100/upload", "http://127.0.0.1:4101/upload"]);

    const refused = uploads(async () => { throw new Error("The file could not be read"); });
    await expect(createAttachmentUploadOperation(photo, server, refused.host).result).rejects.toThrow("The file could not be read");
    expect(refused.urls).toHaveLength(1);
  });

  test("a cancel while it waits for the tunnel sends nothing", async () => {
    const h = fakeTunnels();
    installMemoryPlatform({ linkTunnels: h.tunnels });
    let up!: () => void;
    h.state.hold = new Promise((resolve) => (up = resolve));
    const sent = uploads(async () => {});
    const operation = createAttachmentUploadOperation(photo, desk({ transportPin: PIN }), sent.host);
    operation.cancel();
    up();
    await expect(operation.result).rejects.toThrow("Attachment upload cancelled.");
    expect(sent.urls).toEqual([]);
  });
});
