import { normalizeDaemonId, normalizePublicKeyHex } from "../deviceAuthContract";
import { platform } from "../platform";
import { verifyTransportKeySignature } from "../protocolCrypto";
import { addressPin, plainAddress, type StoredServer } from "../storedServerContract";
import { verifiedRoutePin } from "./routeUpgrade";

/**
 * A computer paired at a plain address (`mewla --lan`: http:// on a home network or Tailscale), reached encrypted: its
 * port takes TLS with its transport key beside plain HTTP (daemon/server/tls_listener.go), so an app that knows that
 * key goes through a tunnel pinned to it, as on Mewla Relay, and no certificate authority is asked. The app learns the
 * key from the pairing code, or over a connection it already has, signed with the daemon key it pinned at pairing.
 * Once a pairing holds the key nothing goes to its address in plain any more: whoever is in between could otherwise
 * ask for that. A browser carries no tunnel and goes on as before.
 */
export interface PinnedAddress {
  host: string;
  port: number;
  pin: string;
}

/** Where a tunnel reaches `server`, when it is paired at a plain address, its key is known and this host carries tunnels. */
export function pinnedAddress(server: Pick<StoredServer, "url" | "transportKind" | "transportPin">): PinnedAddress | null {
  const pin = addressPin(server);
  if (!pin || !platform().linkTunnels) return null;
  const { host, port } = plainAddress(server.url)!;
  return { host, port, pin };
}

interface AddressTunnel {
  key: string;
  url: string;
  pin: string;
  port: number;
}

/** The open tunnel of each computer, and the one being opened. */
const open = new Map<string, AddressTunnel>();
const opening = new Map<string, { url: string; pin: string; closed?: boolean; done: Promise<AddressTunnel> }>();
/** Every tunnel has a key of its own, so one given up that lands late never replaces or closes the one in use. */
let serial = 0;

const serves = (tunnel: { url: string; pin: string } | undefined, server: StoredServer, at: PinnedAddress) => tunnel?.url === server.url && tunnel.pin === at.pin;

/** The URL to reach `server` at: its tunnel's loopback port, on the path of its own address. */
export async function addressTunnelURL(server: StoredServer, at: PinnedAddress): Promise<string> {
  const held = open.get(server.id);
  if (held && serves(held, server, at)) return localURL(held);
  let flight = opening.get(server.id);
  if (!flight || !serves(flight, server, at)) {
    const started = { url: server.url, pin: at.pin, closed: false, done: openTunnel(server.url, at) };
    flight = started;
    opening.set(server.id, started);
    started.done.catch(() => opening.get(server.id) === started && opening.delete(server.id));
  }
  const mine = flight;
  const tunnel = await mine.done;
  if (open.get(server.id) === tunnel) return localURL(tunnel);
  if (opening.get(server.id) !== mine) {
    // Given up while it was opening: let go for good, or for a new network or address, whose tunnel is another one.
    void stop(tunnel.key);
    if (mine.closed) throw new Error(`${at.host} could not be reached.`);
    return addressTunnelURL(server, at);
  }
  opening.delete(server.id);
  const before = open.get(server.id);
  open.set(server.id, tunnel);
  if (before) void stop(before.key);
  return localURL(tunnel);
}

/** The same for callers that cannot wait: the open tunnel, or the address as an encrypted one, which no plain listener and no system trust answers. */
export function addressURLNow(server: StoredServer, at: PinnedAddress): string {
  const held = open.get(server.id);
  if (held && serves(held, server, at)) return localURL(held);
  void addressTunnelURL(server, at).catch(() => undefined);
  return secureAddressURL(server.url);
}

/** The connection to the computer failed, or the computer is let go: its tunnel is closed, the next caller opens a new one. */
export async function closeAddressTunnel(serverId: string): Promise<void> {
  const flight = opening.get(serverId);
  if (flight) flight.closed = true;
  opening.delete(serverId);
  const held = open.get(serverId);
  open.delete(serverId);
  if (held) await stop(held.key);
}

/** The app is back in front or on a new network: a tunnel still being opened from before is not waited on. */
export function addressTunnelAfresh(serverId: string): void {
  opening.delete(serverId);
}

/** A tunnel for one pairing, at an address and key from its code; `close` it when the pairing ends. */
export async function pairingAddressTunnel(url: string, pin: string): Promise<{ url: string; close: () => Promise<void> }> {
  const { host, port } = plainAddress(url)!;
  const tunnel = await openTunnel(url, { host, port, pin });
  return { url: localURL(tunnel), close: () => stop(tunnel.key) };
}

async function openTunnel(url: string, at: PinnedAddress): Promise<AddressTunnel> {
  const key = `address:${++serial}`;
  try {
    const { port } = await platform().linkTunnels!.start(key, at.host, at.port, at.pin, "measure");
    return { key, url, pin: at.pin, port };
  } catch (error) {
    await stop(key);
    throw new Error(tunnelProblem(at, error));
  }
}

async function stop(key: string): Promise<void> {
  await platform().linkTunnels?.stop(key).catch(() => undefined);
}

/** The hosts' words name Mewla Relay (LinkTransportHost), whose tunnels these are: here they name the address. */
function tunnelProblem(at: PinnedAddress, error: unknown): string {
  const words = error instanceof Error ? error.message : "";
  if (words.includes("pin mismatch")) return `${at.host} answered with another key than the one paired. Scan a new pairing code.`;
  if (words.includes("before the computer answered")) return `${at.host} did not answer as the computer paired.`;
  return `${at.host} could not be reached.`;
}

function localURL(tunnel: AddressTunnel): string {
  return `ws://127.0.0.1:${tunnel.port}${plainAddress(tunnel.url)!.path}`;
}

/** A plain address as the encrypted one its port also serves (its certificate is the computer's own: only a pin takes it). */
export function secureAddressURL(url: string, path?: string): string {
  const at = plainAddress(url);
  if (!at) return url;
  return `wss://${at.host.includes(":") ? `[${at.host}]` : at.host}:${at.port}${path ?? at.path}`;
}

/** What the daemon key signs for a transport key: daemon/link TransportKeyBindingPayload, line for line. */
export function transportKeyBinding(input: { daemonId: string; daemonPublicKey: string; transportPin: string; issuedAtMs: number }): Uint8Array {
  return new TextEncoder().encode(["1", input.daemonId, input.daemonPublicKey, input.transportPin, String(input.issuedAtMs)].join("\n"));
}

/** How old a signed key may be, as a signed route (routeUpgrade.ts). */
const KEY_MAX_AGE_MS = 24 * 60 * 60 * 1000;

/** The transport key a `transport_key` names, when the daemon key this app pinned signed it. */
function signedTransportKey(server: StoredServer, frame: Record<string, unknown>): string | null {
  const pin = typeof frame.transport_pin === "string" ? frame.transport_pin : "";
  const signature = typeof frame.signature === "string" ? frame.signature : "";
  const issued = typeof frame.issued_at_ms === "number" && Number.isSafeInteger(frame.issued_at_ms) ? frame.issued_at_ms : 0;
  const daemonId = normalizeDaemonId(server.daemonId);
  const daemonPublicKey = normalizePublicKeyHex(server.daemonPublicKey);
  if (frame.version !== 1 || !/^[0-9a-f]{64}$/.test(pin) || !daemonId || !daemonPublicKey) return null;
  if (!issued || Math.abs(Date.now() - issued) > KEY_MAX_AGE_MS) return null;
  const bindingPayload = transportKeyBinding({ daemonId, daemonPublicKey, transportPin: pin, issuedAtMs: issued });
  return verifyTransportKeySignature({ daemonPublicKey, bindingPayload, signatureHex: signature }) ? pin : null;
}

/**
 * The key to keep on a computer paired at a plain address, from what it says over the connection the app has:
 * `transport_key`, or from an older mewla on Mewla Relay its signed `link_route`, which names the same key. Kept only
 * once a tunnel pinned to it reached the computer at that very address: behind a proxy, which takes no TLS there, or
 * where tunnels don't work, the pairing goes on as it is.
 */
export async function provenAddressPin(server: StoredServer, frame: Record<string, unknown>): Promise<string | null> {
  if (server.transportKind === "link" || server.transportPin || !plainAddress(server.url) || !platform().linkTunnels) return null;
  const pin = frame.type === "transport_key" ? signedTransportKey(server, frame) : frame.type === "link_route" ? verifiedRoutePin(server, frame) : null;
  if (!pin) return null;
  try {
    await (await pairingAddressTunnel(server.url, pin)).close();
    return pin;
  } catch {
    return null;
  }
}

/** Forgets every tunnel (tests). */
export function resetAddressTunnelsForTests(): void {
  open.clear();
  opening.clear();
  serial = 0;
}
