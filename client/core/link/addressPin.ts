import { buildAuthorizationHeader } from "../auth";
import { newChallenge, PROBE_CHALLENGE_PURPOSE, proofAnswers } from "../daemonProof";
import { deviceBinding, normalizeDaemonId, normalizePublicKeyHex } from "../deviceAuthContract";
import { platform } from "../platform";
import { verifyTransportKeySignature } from "../protocolCrypto";
import { addressPin, plainAddress, type StoredServer } from "../storedServerContract";
import { verifiedRoutePin } from "./routeUpgrade";

/**
 * A computer paired at a plain address (`mewla --lan`: http:// on a home network or Tailscale), reached encrypted: its
 * port takes TLS with its transport key beside plain HTTP (daemon/server/tls_listener.go), so an app that knows that
 * key goes through a tunnel pinned to it, as on Mewla Relay, and no certificate authority is asked. The app learns the
 * key from the pairing code, by asking the address itself (`askAddressKey`, Android), or over a connection it already
 * has, signed with the daemon key it pinned at pairing.
 * Once a pairing holds the key nothing goes to its address in plain any more: whoever is in between could otherwise
 * ask for that. A browser carries no tunnel and goes on as before.
 */
export interface PinnedAddress {
  host: string;
  port: number;
  pin: string;
}

type AddressServer = Pick<StoredServer, "url" | "transportKind" | "transportPin"> & Partial<Pick<StoredServer, "id">>;

/** Where a tunnel reaches `server`, when it is paired at a plain address, its key is known and this host carries tunnels. */
export function pinnedAddress(server: AddressServer): PinnedAddress | null {
  const pin = addressPin(server) || provenHere(server);
  if (!pin || !platform().linkTunnels) return null;
  const { host, port } = plainAddress(server.url)!;
  return { host, port, pin };
}

/**
 * What asking each computer's address for its key came to this run (`askAddressKey`): the key it proved, or none (a
 * proxy, a mewla from before 0.4.27). An address that did not answer is not in it, and is asked again.
 */
const asked = new Map<string, { url: string; pin: string }>();
const asking = new Map<string, { url: string; done: Promise<string> }>();
let onAsked: ((serverId: string, url: string, pin: string) => void) | null = null;

/** Hears each address's answer once: the app keeps the key on the pairing (ui/session.ts). */
export function onAddressAsked(listener: typeof onAsked): void {
  onAsked = listener;
}

function provenHere(server: AddressServer): string {
  const answer = server.id === undefined ? undefined : asked.get(server.id);
  return answer?.url === server.url && server.transportKind !== "link" ? answer.pin : "";
}

/** Whether how `server` is reached is known: false only for a plain address this host can ask for its key and has not yet. */
export function addressSettled(server: StoredServer): boolean {
  if (server.transportKind === "link" || !platform().linkTunnels?.peek || !plainAddress(server.url) || addressPin(server)) return true;
  return asked.get(server.id)?.url === server.url;
}

/**
 * Asks a plain address for the computer's transport key before anything else goes there, so that a pairing from before
 * this, or a computer that has not updated (since 0.4.27), is encrypted from its first connection on. The key whoever
 * answers TLS there shows is no one's until proved: the app asks through a tunnel pinned to it, with a header bound to
 * it. The computer takes such a header only when the key is its own, and signs this app's challenge; a host in the
 * middle has another key, and what it hands on is refused.
 */
export async function askAddressKey(server: StoredServer): Promise<void> {
  if (addressSettled(server)) return;
  let flight = asking.get(server.id);
  if (flight?.url !== server.url) {
    const started = { url: server.url, done: provedKeyAt(server) };
    flight = started;
    asking.set(server.id, started);
    const settle = () => asking.get(server.id) === started && asking.delete(server.id);
    started.done.then((pin) => {
      if (settle()) {
        asked.set(server.id, { url: server.url, pin });
        onAsked?.(server.id, server.url, pin);
      }
    }, settle);
  }
  await flight!.done;
  // Let go while it was asked (a new network): the answer wanted is the next one's.
  if (!addressSettled(server)) return askAddressKey(server);
}

async function provedKeyAt(server: StoredServer): Promise<string> {
  const { host, port } = plainAddress(server.url)!;
  let pin: string;
  try {
    pin = await platform().linkTunnels!.peek!(host, port);
  } catch (error) {
    // A host without the call (an older one under a newer app): the computer tells its key over the connection.
    if (!(error instanceof Error) || !error.message.includes("could not be reached")) return "";
    throw error;
  }
  if (!/^[0-9a-f]{64}$/.test(pin)) return "";
  const tunnel = await openTunnel(server.url, { host, port, pin });
  try {
    const challengeHex = newChallenge();
    const binding = deviceBinding({ transportPin: pin });
    const authorization = await buildAuthorizationHeader({ daemonId: server.daemonId, purpose: "mewla-probe", nonceHex: challengeHex, binding });
    const response = await platform().fetch(`http://127.0.0.1:${tunnel.port}/auth-check`, { method: "GET", headers: { Authorization: authorization } });
    // Refused: a mewla from before bound headers, or one that no longer knows this phone. Anything else is no answer.
    if (response.status === 401) return "";
    if (!response.ok) throw new Error(`${host} answered ${response.status}.`);
    const { proof } = (await response.json()) as { proof?: unknown };
    return (await proofAnswers({ purpose: PROBE_CHALLENGE_PURPOSE, challengeHex, daemonId: server.daemonId, daemonPublicKey: server.daemonPublicKey, proof })) ? pin : "";
  } finally {
    await stop(tunnel.key);
  }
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
  asking.delete(serverId);
  opening.delete(serverId);
}

/**
 * The key shown at a code's plain address, for the pairing request alone: not proved to be the computer's, but the
 * request is no longer readable on the way. Empty where there is none to use.
 */
export async function shownKeyAt(url: string): Promise<string> {
  const at = plainAddress(url);
  return at ? await (platform().linkTunnels?.peek?.(at.host, at.port).catch(() => "") ?? "") : "";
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
  if (server.transportKind === "link" || pinnedAddress(server) || !plainAddress(server.url) || !platform().linkTunnels) return null;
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
  asked.clear();
  asking.clear();
  onAsked = null;
  serial = 0;
}
