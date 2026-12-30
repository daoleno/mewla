import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import nacl from "../vendor/nacl";
import { bytesToHex } from "../protocolCrypto";
import { buildServerAssertionPayload } from "../deviceAuthContract";
import { grantSessionPageForBrowser } from "../files/sessionPage";
import type { StoredServer } from "../storedServerContract";
import { installMemoryPlatform } from "../testing/memoryPlatform";
import { browserOrigin, NO_BROWSER_ADDRESS_MESSAGE, noteRouteAddresses, resetBrowserAddressesForTests } from "./browserAddress";
import { linkRouteBinding } from "./routeUpgrade";

// Owner 12-30: a page opens in the phone's own browser too. The app's tunnel (127.0.0.1) stops with the app, so what
// is opened is always an address the browser reaches by itself.
const keys = nacl.sign.keyPair.fromSeed(new Uint8Array(32).fill(9));
const other = nacl.sign.keyPair.fromSeed(new Uint8Array(32).fill(8));
const PUBLIC_KEY = bytesToHex(keys.publicKey);
const DAEMON_ID = "a".repeat(64);
const ROUTE = "3".repeat(32);
const PIN = "4".repeat(64);
// The certificate is for the name under the first domain; a nearer relay's own domain is a pinned address only.
const CERTIFIED = "quiet-otter.link.test";
const REGION = "quiet-otter.hk.link.test";

const relay = (extra: Partial<StoredServer> = {}): StoredServer => ({
  id: "srv", name: "Desk", url: `wss://${REGION}/ws`, daemonId: DAEMON_ID, daemonPublicKey: PUBLIC_KEY,
  transportKind: "link", transportPin: PIN, linkRouteId: ROUTE,
  transportCandidates: [
    { name: "hk", kind: "link", url: `wss://${REGION}/ws` },
    { name: "main", kind: "link", url: `wss://${CERTIFIED}/ws` },
    { name: "Wi-Fi", kind: "direct", url: "wss://192.168.1.20:9876/ws" },
  ],
  ...extra,
});
const address = (url = "ws://192.168.1.20:9876/ws"): StoredServer => ({
  id: "srv", name: "Desk", url, daemonId: DAEMON_ID, daemonPublicKey: PUBLIC_KEY, transportKind: "manual", transportPin: PIN,
  transportCandidates: [{ name: "Manual", kind: "manual", url }],
});

function route(signer = keys) {
  const candidates = [{ name: "main", url: `wss://${CERTIFIED}/ws` }];
  const issuedAtMs = Date.now();
  const binding = linkRouteBinding({ daemonId: DAEMON_ID, daemonPublicKey: PUBLIC_KEY, routeId: ROUTE, transportPin: PIN, issuedAtMs, candidates })!;
  const signature = nacl.sign.detached(new Uint8Array([...new TextEncoder().encode("mewla-link-route-v1\u0000"), ...binding]), signer.secretKey);
  return { type: "link_route", version: 1, route_id: ROUTE, transport_pin: PIN, candidates, issued_at_ms: issuedAtMs, signature: bytesToHex(signature) };
}

/** Hosts with a certificate the phone trusts, and whose key answers there; any other fails its TLS handshake. */
let trusted: Record<string, nacl.SignKeyPair | "hangs" | "tls only">;
let asked: string[];

beforeEach(() => {
  resetBrowserAddressesForTests();
  trusted = { [CERTIFIED]: keys };
  asked = [];
  installMemoryPlatform({
    fetch: (async (input: string) => {
      const url = new URL(String(input));
      asked.push(url.origin + url.pathname);
      if (url.pathname === "/session-page-grant") return Response.json({ version: 1, path: "/session-page/abc.def/report.html", expires_at_ms: Date.now() + 1_800_000 });
      const signer = trusted[url.hostname];
      if (signer === "hangs") return new Promise<Response>(() => {});
      if (signer === "tls only") return new Response("Client sent an HTTP request to an HTTPS server.\n", { status: 400 });
      if (!signer) throw new TypeError("invalid peer certificate");
      const nonce = url.searchParams.get("challenge")!;
      const timestamp = new Date().toISOString();
      const signature = nacl.sign.detached(buildServerAssertionPayload("mewla-health-challenge", DAEMON_ID, timestamp, nonce), signer.secretKey);
      return Response.json({ daemon_id: DAEMON_ID, daemon_public_key: PUBLIC_KEY, assertion_purpose: "mewla-health-challenge", assertion_timestamp: timestamp, assertion_nonce: nonce, assertion_signature: bytesToHex(signature) });
    }) as unknown as typeof fetch,
  });
});
afterEach(() => resetBrowserAddressesForTests());

describe("where a phone's browser reaches a computer", () => {
  test("on Mewla Relay: its https name whose certificate the phone trusts, not the pinned one it is paired at", async () => {
    expect(await browserOrigin(relay())).toBe(`https://${CERTIFIED}`);
    // The Wi-Fi address of a Relay pairing answers with the computer's own certificate only: never tried.
    expect(asked.some((url) => url.includes("192.168"))).toBe(false);
  });

  test("on Mewla Relay with no such name (self-hosted, or no certificate yet): it says what to do, and opens nothing", async () => {
    trusted = {};
    await expect(browserOrigin(relay())).rejects.toThrow(NO_BROWSER_ADDRESS_MESSAGE);
  });

  test("a name another computer answers at is not taken", async () => {
    trusted = { [CERTIFIED]: other };
    await expect(browserOrigin(relay())).rejects.toThrow(NO_BROWSER_ADDRESS_MESSAGE);
  });

  test("paired at a plain address: that address, for a computer with no web address", async () => {
    expect(await browserOrigin(address())).toBe("http://192.168.1.20:9876");
    expect(await browserOrigin(address("ws://100.64.0.3:9876/ws"))).toBe("http://100.64.0.3:9876");
  });

  test("paired at a plain address that takes only encrypted connections now (started without --lan): it says so", async () => {
    trusted = { "192.168.1.20": "tls only" };
    await expect(browserOrigin(address())).rejects.toThrow(NO_BROWSER_ADDRESS_MESSAGE);
    trusted = { "192.168.1.20": keys };
    expect(await browserOrigin(address())).toBe("http://192.168.1.20:9876");
  });

  test("paired at a plain address: its https name first, once the computer named it under its own key", async () => {
    noteRouteAddresses(address(), route(other));
    expect(await browserOrigin(address())).toBe("http://192.168.1.20:9876");
    noteRouteAddresses(address(), route());
    expect(await browserOrigin(address())).toBe(`https://${CERTIFIED}`);
    trusted = {};
    expect(await browserOrigin(address())).toBe("http://192.168.1.20:9876");
  });

  test("paired at an https address: that address, unasked", async () => {
    expect(await browserOrigin(address("wss://desk.example.net/ws"))).toBe("https://desk.example.net");
    expect(asked).toEqual([]);
  });

  test("a name that does not answer is waited on for 5 s, not for ever", async () => {
    trusted = { [CERTIFIED]: "hangs" };
    noteRouteAddresses(address(), route());
    const started = Date.now();
    expect(await browserOrigin(address())).toBe("http://192.168.1.20:9876");
    expect(Date.now() - started).toBeLessThan(6_500);
  }, 10_000);
});

test("the page opens at the browser's address on a phone, and at the app's own on a desktop", async () => {
  const request = { workerId: "w1", processId: 1, startedAt: 1, path: "/work/report.html", generation: "g1" };
  const server = address("ws://127.0.0.1:41234/ws");
  expect(await grantSessionPageForBrowser(server, request, "macos")).toBe("http://127.0.0.1:41234/session-page/abc.def/report.html");
  noteRouteAddresses(server, route());
  for (const os of ["android", "ios"]) expect(await grantSessionPageForBrowser(server, request, os)).toBe(`https://${CERTIFIED}/session-page/abc.def/report.html`);
});
