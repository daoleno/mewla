import { describe, expect, open, test } from "nsh/test";
import nacl from "../core/vendor/nacl";
import { bytesToHex } from "../core/protocolCrypto";
import { transportKeyBinding } from "../core/link/addressPin";
import { phoneHost } from "./testing/fixtures";

/**
 * A phone paired on the home network before Mewla encrypted there: the computer tells its transport key over the
 * connection the phone has, the pairing keeps it and the connection goes on through a tunnel pinned to it, with nothing
 * for the person to do or see.
 */
const APP = "./FakeDaemonApp.tsx";
const keys = nacl.sign.keyPair.fromSeed(new Uint8Array(32).fill(9));
const PUBLIC_KEY = bytesToHex(keys.publicKey);
const DAEMON_ID = "a".repeat(64);
const PIN = "4".repeat(64);
const HOME = "ws://192.168.1.20:9876/ws";
const homePairing = {
  "mewla:v3:servers": JSON.stringify([{ id: "s1", name: "Desk", url: HOME, daemonId: DAEMON_ID, daemonPublicKey: PUBLIC_KEY }]),
  "mewla:v1:current_server_id": "s1",
  "mewla:onboarded": "1",
};

function keyFrame() {
  const issuedAtMs = Date.now();
  const binding = transportKeyBinding({ daemonId: DAEMON_ID, daemonPublicKey: PUBLIC_KEY, transportPin: PIN, issuedAtMs });
  const domain = new TextEncoder().encode("mewla-transport-key-v1\u0000");
  const signed = new Uint8Array(domain.length + binding.length);
  signed.set(domain);
  signed.set(binding, domain.length);
  return { type: "transport_key", version: 1, transport_pin: PIN, issued_at_ms: issuedAtMs, signature: bytesToHex(nacl.sign.detached(signed, keys.secretKey)) };
}

const stored = (storage: Record<string, string>) => (JSON.parse(storage["mewla:v3:servers"] ?? "[]") as Record<string, unknown>[])[0] ?? {};

function tunnelHost(start: (at: string) => { port: number; rttMs: number }) {
  return phoneHost({}, {
    "link.start": ({ host, port, pin }: { host: string; port: number; pin: string }) => start(`${host}:${port} ${pin === PIN ? "pinned" : "WRONG PIN"}`),
    "link.stop": () => null,
    "link.stopAll": () => null,
    "link.events": () => [],
  });
}

describe("a computer paired at a home network address tells its transport key", () => {
  for (const platform of ["android", "ios"] as const) {
    test(`on ${platform}, the pairing keeps it and the open connection moves onto the pinned tunnel`, async () => {
      const tunnels: string[] = [];
      const app = await open(APP, { platform, storage: homePairing, host: tunnelHost((at) => (tunnels.push(at), { port: 4500, rttMs: 3 })) });
      await app.waitUntil(() => Number(app.storage()["fake:sockets"] ?? 0) >= 1, { timeout: 10_000 });
      expect(stored(app.storage()).transportPin).toBeUndefined();
      const before = app.texts();
      await app.host.send("app.daemonPush", keyFrame());
      await app.waitUntil(() => stored(app.storage()).transportPin === PIN, { timeout: 5_000 });
      // The second socket is the move's, through the tunnel.
      await app.waitUntil(() => Number(app.storage()["fake:sockets"]) === 2, { timeout: 5_000 });
      expect(stored(app.storage())).toMatchObject({ id: "s1", url: HOME });
      expect(tunnels.length).toBeGreaterThan(0);
      expect(tunnels.every((line) => line === "192.168.1.20:9876 pinned")).toBe(true);
      expect(app.texts()).toEqual(before);
    }, 30_000);
  }

  test("where no pinned tunnel gets through (a proxy at that address), the pairing goes on as it is", async () => {
    const app = await open(APP, { platform: "android", storage: homePairing, host: tunnelHost(() => { throw new Error("no TLS there"); }) });
    await app.waitUntil(() => Number(app.storage()["fake:sockets"] ?? 0) >= 1, { timeout: 10_000 });
    await app.host.send("app.daemonPush", keyFrame());
    await app.wait(500);
    expect(stored(app.storage()).transportPin).toBeUndefined();
    expect(Number(app.storage()["fake:sockets"])).toBe(1);
  });

  test("in a browser, which cannot pin a key, nothing changes", async () => {
    const app = await open(APP, { platform: "web", storage: homePairing, host: phoneHost({}) });
    await app.waitUntil(() => Number(app.storage()["fake:sockets"] ?? 0) >= 1, { timeout: 10_000 });
    await app.host.send("app.daemonPush", keyFrame());
    await app.wait(300);
    expect(stored(app.storage()).transportPin).toBeUndefined();
    expect(Number(app.storage()["fake:sockets"])).toBe(1);
  });
});
