import { bytesToHex } from "../auth";
import { platform, type LinkTunnels } from "../platform";
import type { StoredServer, StoredTransportCandidate } from "../storedServerContract";
import { addressSettled, addressTunnelAfresh, addressTunnelURL, addressURLNow, askAddressKey, closeAddressTunnel, pinnedAddress, resetAddressTunnelsForTests, secureAddressURL } from "./addressPin";
import { directAddressesFor, forgetLearnedDirectAddressesForTests, verifyHealthChallenge, type DirectAddress, type DirectKind } from "./directAddresses";

/**
 * How the phone reaches a computer paired through Mewla Relay: over the relay, or straight to an
 * address the computer announced (LAN, Tailscale), always inside a TLS stream pinned to the
 * computer's transport key that the host opens on a loopback port. Every caller asks
 * `resolveStoredServerURL` for the URL to use; a computer paired by address gets its own URL, or a tunnel to it once
 * its transport key is known (addressPin.ts).
 * (Ported from v0.3.1's app/services/pinnedTransport.ts.)
 */
export type TransportPath = "relay" | DirectKind;

/** The active path of the connection to a computer, for the app to show. */
export interface TransportPathInfo {
  path: TransportPath;
  /** The computer's address on that path; null on the relay. */
  host: string | null;
  /** The last measured round trip, in ms; null when not measured. */
  rttMs: number | null;
}

/**
 * Every dial to Mewla Relay failed and none was turned away by it: this phone did not get through (no network, a network
 * that blocks it, or the app's network held while it is in the background, as Android does after some 5 s). Before,
 * every failed dial said "Mewla Relay is offline", and the owner read that on 12-11 while the relay and the computer
 * were up the whole day (relay log: the route registered only at the computer's restarts; no rejection).
 */
export const LINK_UNREACHABLE_MESSAGE = "This phone could not reach Mewla Relay.";
/** A dial failed and the host did not say at which step (a build before the hosts said so): only that much is known. */
export const LINK_UNKNOWN_FAILURE_MESSAGE = "Mewla Relay could not be reached.";
/** The relay answered and closed the connection before the computer did: the computer is not on it now. */
export const LINK_OFFLINE_MESSAGE = "The computer is not on Mewla Relay. Keep mewla running and check its Mewla Relay connection.";
/** The hosts' words (LinkTransportHost): a dial the relay answered and then closed before the computer's TLS answered; a dial that never connected. */
const RELAY_CLOSED_MARK = "before the computer answered";
const NO_CONNECTION_MARK = "could not connect to Mewla Relay";
export const LINK_NEEDS_BUILD_MESSAGE = "Mewla Relay needs a current Android or iOS build. Update the app, then scan again.";
const LINK_PAIRING_UNREACHABLE_MESSAGE =
  "Mewla Relay could not reach this computer. Keep mewla running, wait for Mewla Relay to show connected, then scan a fresh QR.";

interface Selection {
  path: TransportPath;
  remoteURL: string;
  localOrigin: string;
  tunnelKey: string;
  rttMs: number;
  measuredAt: number;
}

// Per computer. `relay` stays open as the fallback while `current` is direct, so a lost direct
// address moves to the relay without measuring it again.
interface Paths {
  relay?: Selection;
  direct?: Selection;
  current?: "relay" | "direct";
}

const paths = new Map<string, Paths>();
/** The computers whose current path carries an open connection (`transportOpened` until `transportFailed`). */
const live = new Set<string>();
/** A direct path verified under a live relay connection, its tunnel open, for that connection to move onto (`checkDirectPath`). */
const moveCandidates = new Map<string, Selection>();
const directSuppressedUntil = new Map<string, number>();
const resolving = new Map<string, Promise<string>>();
const directProbes = new Map<string, Promise<Selection | null>>();
/**
 * Bumped per computer by `pathsAfresh`: a choice or probe begun before it lands without changing what is kept (its
 * tunnels are the same keys the fresh one opens, so they are left to it).
 */
const epochs = new Map<string, number>();
const epochOf = (serverId: string) => epochs.get(serverId) ?? 0;
const SELECTION_TTL_MS = 30_000;
// A direct address that cannot be verified in this long is treated as unreachable; the relay is
// already being measured meanwhile.
const DIRECT_PROBE_CAP_MS = 1_200;
// When the relay answers first, a direct answer this close behind still wins.
const DIRECT_GRACE_MS = 250;
const DIRECT_SUPPRESS_MS = 20_000;

function tunnels(): LinkTunnels {
  const value = platform().linkTunnels;
  if (!value) throw new Error(LINK_NEEDS_BUILD_MESSAGE);
  return value;
}

function pathsFor(serverId: string): Paths {
  let entry = paths.get(serverId);
  if (!entry) {
    entry = {};
    paths.set(serverId, entry);
  }
  return entry;
}

function fresh(selection: Selection): boolean {
  return Date.now() - selection.measuredAt < SELECTION_TTL_MS;
}

function infoFor(serverId: string): TransportPathInfo | null {
  const entry = paths.get(serverId);
  if (!entry?.current) return null;
  const selection = entry.current === "relay" ? entry.relay : entry.direct;
  if (!selection) return null;
  const rtt = Number.isFinite(selection.rttMs) ? selection.rttMs : null;
  if (selection.path === "relay") return { path: "relay", host: null, rttMs: rtt };
  let host: string | null = null;
  try {
    host = new URL(selection.remoteURL).hostname;
  } catch {
    // The address stays unnamed; the path is still known.
  }
  return { path: selection.path, host, rttMs: rtt };
}

// A snapshot is replaced only when something in it changed, so a subscriber re-renders on real moves.
const snapshots = new Map<string, TransportPathInfo>();
const pathListeners = new Set<() => void>();

function publishPath(serverId: string): void {
  const next = infoFor(serverId);
  const before = snapshots.get(serverId) ?? null;
  if (before === next || (before && next && before.path === next.path && before.host === next.host && before.rttMs === next.rttMs)) return;
  if (next) snapshots.set(serverId, next);
  else snapshots.delete(serverId);
  for (const listener of [...pathListeners]) listener();
}

/** The live path of the connection to a computer; null until chosen, after it fails, and for a computer paired by address. */
export function transportPathInfo(serverId: string): TransportPathInfo | null {
  return snapshots.get(serverId) ?? null;
}

/** Calls `listener` whenever any computer's path changes. Returns the unsubscribe. */
export function subscribeTransportPath(listener: () => void): () => void {
  pathListeners.add(listener);
  return () => void pathListeners.delete(listener);
}

/** The URL to reach a computer at now: its own address, or a pinned tunnel's loopback port. */
export async function resolveStoredServerURL(server: StoredServer): Promise<string> {
  await askAddressKey(server);
  const address = pinnedAddress(server);
  if (address) return addressTunnelURL(server, address);
  if (server.transportKind !== "link") return server.url;
  if (!/^[0-9a-f]{64}$/i.test(server.transportPin || "") || !/^[0-9a-f]{32}$/i.test(server.linkRouteId || "")) {
    throw new Error("Mewla Relay needs setup. Scan a fresh Mewla Relay QR code; the saved route or transport pin is missing.");
  }
  const entry = pathsFor(server.id);
  // While a connection is open on a path, every caller uses that path as it is: measuring it again under the
  // connection could close the tunnel it runs on (a failed re-check of a direct address stopped it). A better path is
  // found by `checkDirectPath` beside it, and the connection moves onto it itself. The next connection measures afresh.
  const carrying = live.has(server.id) ? currentSelection(entry) : undefined;
  if (carrying) return rewriteSelection(server, carrying);
  const direct = stillListed(server, entry.direct);
  if (direct && fresh(direct)) {
    entry.current = "direct";
    publishPath(server.id);
    return rewriteSelection(server, direct);
  }
  const relay = entry.relay;
  if (entry.current === "relay" && relay?.tunnelKey && fresh(relay) && linkCandidates(server).some((candidate) => candidate.url === relay.remoteURL)) {
    return rewriteSelection(server, relay);
  }
  // Callers that arrive while a choice is being made share it: tunnels are keyed per address, so
  // two overlapping races could stop each other's.
  let flight = resolving.get(server.id);
  if (!flight) {
    const started: Promise<string> = chooseTransport(server, entry, epochOf(server.id)).finally(() => {
      if (resolving.get(server.id) === started) resolving.delete(server.id);
      publishPath(server.id);
    });
    flight = started;
    resolving.set(server.id, flight);
  }
  return flight;
}

/**
 * The URL to reach a computer at right now, for callers that cannot wait (HTTP addresses, viewer
 * sockets): the tunnel the live connection chose, else the stored address (and a choice starts).
 * The connection resolves before any of them runs, so on Mewla Relay this is the tunnel's port.
 */
export function serverURLNow(server: StoredServer): string {
  const address = pinnedAddress(server);
  if (address) return addressURLNow(server, address);
  if (!addressSettled(server)) {
    void askAddressKey(server).catch(() => undefined);
    return secureAddressURL(server.url);
  }
  if (server.transportKind !== "link") return server.url;
  const entry = paths.get(server.id);
  const selection = entry ? currentSelection(entry) : undefined;
  if (selection) return rewriteSelection(server, selection);
  void resolveStoredServerURL(server).catch(() => undefined);
  return server.url;
}

function currentSelection(entry: Paths): Selection | undefined {
  return entry.current === "direct" ? entry.direct : entry.current === "relay" ? entry.relay : undefined;
}

async function chooseTransport(server: StoredServer, entry: Paths, epoch: number): Promise<string> {
  // A direct path that worked a moment ago is re-verified for its full budget before the relay is
  // considered; only a path never seen working gets the short grace below.
  const expectDirect = !!stillListed(server, entry.direct);
  const relayAttempt = measureRelay(server, entry, epoch);
  const directAttempt = probeDirect(server, entry, epoch);
  relayAttempt.catch(() => undefined);

  const first: { direct: Selection | null } | { relay: Selection | null } = expectDirect
    ? { direct: await directAttempt }
    : await Promise.race([
        directAttempt.then((selected) => ({ direct: selected })),
        relayAttempt.then(
          (selected) => ({ relay: selected }),
          () => ({ relay: null }),
        ),
      ]);
  let relayProblem = LINK_UNKNOWN_FAILURE_MESSAGE;
  const relayOrNull = () =>
    relayAttempt.catch((error: unknown) => {
      relayProblem = error instanceof Error ? error.message : relayProblem;
      return null;
    });
  let chosen: Selection | null;
  if ("direct" in first) chosen = first.direct ?? (await relayOrNull());
  else if (first.relay) chosen = (await Promise.race([directAttempt, sleep(DIRECT_GRACE_MS)])) ?? first.relay;
  else {
    await relayOrNull();
    chosen = await directAttempt;
  }
  if (!chosen) throw new Error(relayProblem);
  chosen.measuredAt = Date.now();
  // Begun before `pathsAfresh`: the fresh choice decides what is kept; this caller has been given up already.
  if (epoch !== epochOf(server.id)) return rewriteSelection(server, chosen);
  entry.current = chosen.path === "relay" ? "relay" : "direct";
  publishPath(server.id);
  return rewriteSelection(server, chosen);
}

// Dials every Link candidate, keeps the nearest one open as the relay path and closes the rest.
async function measureRelay(server: StoredServer, entry: Paths, epoch: number): Promise<Selection> {
  const candidates = linkCandidates(server);
  let turnedAway = false;
  let unknown = false;
  const attempts = await Promise.all(
    candidates.map(async (candidate, index) => {
      const tunnelKey = `server:${server.id}:${index}`;
      try {
        const parsed = requireTLSServerURL(candidate.url);
        const result = await tunnels().start(tunnelKey, parsed.hostname, parsed.port ? Number(parsed.port) : 443, server.transportPin!, "measure");
        return { candidate, tunnelKey, localOrigin: `ws://127.0.0.1:${result.port}`, rttMs: result.rttMs };
      } catch (error) {
        const words = error instanceof Error ? error.message : "";
        if (words.includes(RELAY_CLOSED_MARK)) turnedAway = true;
        else if (!words.includes(NO_CONNECTION_MARK)) unknown = true;
        return null;
      }
    }),
  );
  const available = attempts
    .filter((attempt): attempt is NonNullable<typeof attempt> => attempt !== null)
    .sort((left, right) => left.rttMs - right.rttMs || left.candidate.name.localeCompare(right.candidate.name));
  if (available.length === 0) throw new Error(turnedAway ? LINK_OFFLINE_MESSAGE : unknown ? LINK_UNKNOWN_FAILURE_MESSAGE : LINK_UNREACHABLE_MESSAGE);
  const best = available[0]!;
  const selection: Selection = {
    path: "relay",
    remoteURL: best.candidate.url,
    localOrigin: best.localOrigin,
    tunnelKey: best.tunnelKey,
    rttMs: best.rttMs,
    measuredAt: Date.now(),
  };
  if (epoch !== epochOf(server.id)) return selection;
  entry.relay = selection;
  await Promise.all(available.slice(1).map((attempt) => stopTunnel(attempt.tunnelKey)));
  return selection;
}

// Tries the addresses the computer published and keeps the first that proves it is the paired
// daemon. Resolves null, never rejects, within DIRECT_PROBE_CAP_MS: an unreachable address must
// not delay the relay.
function probeDirect(server: StoredServer, entry: Paths, epoch: number): Promise<Selection | null> {
  let probe = directProbes.get(server.id);
  if (!probe) {
    const started: Promise<Selection | null> = verifyDirect(server, entry, epoch).finally(() => {
      if (directProbes.get(server.id) === started) directProbes.delete(server.id);
      publishPath(server.id);
    });
    probe = started;
    directProbes.set(server.id, probe);
  }
  return probe;
}

async function verifyDirect(server: StoredServer, entry: Paths, epoch: number): Promise<Selection | null> {
  const addresses = directAddressesFor(server);
  if (addresses.length === 0) return null;
  if ((directSuppressedUntil.get(server.id) ?? 0) > Date.now()) return null;
  const current = stillListed(server, entry.direct);
  if (current && fresh(current)) return current;

  let winner: Selection | null = null;
  let rest = addresses;
  if (current) {
    // The path in use is checked on its own first: moving to another address would close the
    // tunnel the live connection is carried on.
    const inUse = addresses.find((address) => directURL(address) === current.remoteURL);
    rest = addresses.filter((address) => address !== inUse);
    winner = inUse ? await probeAddress(server, inUse, current) : null;
    if (!winner) delete entry.direct;
  }
  if (!winner) {
    winner = await firstVerified(
      rest.map((address) => probeAddress(server, address)),
      (late) => {
        if (late.tunnelKey !== entry.direct?.tunnelKey) void stopTunnel(late.tunnelKey);
      },
    );
  }
  if (epoch !== epochOf(server.id)) return winner;
  if (!winner) {
    directSuppressedUntil.set(server.id, Date.now() + DIRECT_SUPPRESS_MS);
    return null;
  }
  directSuppressedUntil.delete(server.id);
  entry.direct = winner;
  return winner;
}

function directURL(address: DirectAddress): string {
  return `wss://${address.host}:${address.port}`;
}

// `inUse` is the verified path a live connection is carried on. A re-check of it that is merely
// slow keeps it; only a connect error, a bad answer or a missing one drops it, because closing it
// would end that connection.
async function probeAddress(server: StoredServer, address: DirectAddress, inUse?: Selection): Promise<Selection | null> {
  const tunnelKey = `server:${server.id}:direct:${address.host}:${address.port}`;
  const abort = new AbortController();
  let timedOut = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const cap = new Promise<Selection | null>((resolve) => {
    timer = setTimeout(() => {
      timedOut = true;
      abort.abort();
      resolve(inUse ? { ...inUse, measuredAt: Date.now() } : null);
    }, DIRECT_PROBE_CAP_MS);
  });
  const keepOpen = () => timedOut && !!inUse;
  const attempt = (async (): Promise<Selection | null> => {
    // The TLS stream is pinned to the computer's transport key before a byte of HTTP flows, and
    // the challenge ties it to the daemon key. Only then is the address offered to the callers
    // that send the device header.
    const tunnel = await tunnels().start(tunnelKey, address.host, address.port, server.transportPin!, "measure");
    const answered = !timedOut && (await answersChallenge(server, tunnel.port, abort.signal));
    if (!answered) {
      if (!keepOpen()) await stopTunnel(tunnelKey);
      return null;
    }
    return {
      path: address.kind,
      remoteURL: directURL(address),
      localOrigin: `ws://127.0.0.1:${tunnel.port}`,
      tunnelKey,
      rttMs: tunnel.rttMs,
      measuredAt: Date.now(),
    };
  })().catch(async () => {
    if (!keepOpen()) await stopTunnel(tunnelKey);
    return null;
  });
  try {
    const selected = await Promise.race([attempt, cap]);
    // Whatever the dial is still doing is closed when it lands.
    if (!selected) await stopTunnel(tunnelKey);
    return selected;
  } finally {
    clearTimeout(timer);
  }
}

async function answersChallenge(server: StoredServer, localPort: number, signal: AbortSignal): Promise<boolean> {
  const challengeHex = bytesToHex(platform().randomBytes(16));
  const response = await platform().fetch(`http://127.0.0.1:${localPort}/health?challenge=${challengeHex}`, {
    method: "GET",
    headers: { Accept: "application/json" },
    signal,
  });
  if (!response.ok) return false;
  return verifyHealthChallenge({ challengeHex, daemonId: server.daemonId, daemonPublicKey: server.daemonPublicKey, payload: await response.json() });
}

// The first non-null result, or null once all are null. A result that lands after the winner is
// handed to `discard`.
function firstVerified<T>(attempts: Promise<T | null>[], discard: (late: T) => void): Promise<T | null> {
  return new Promise((resolve) => {
    let pending = attempts.length;
    let won = false;
    if (pending === 0) resolve(null);
    for (const attempt of attempts) {
      attempt.then(
        (result) => {
          if (result && !won) {
            won = true;
            resolve(result);
          } else if (result) {
            discard(result);
          }
          if (--pending === 0 && !won) resolve(null);
        },
        () => {
          if (--pending === 0 && !won) resolve(null);
        },
      );
    }
  });
}

// A verified direct path is only trusted while the computer still lists it.
function stillListed(server: StoredServer, selection: Selection | undefined): Selection | undefined {
  if (!selection || selection.path === "relay") return undefined;
  return directAddressesFor(server).some((address) => selection.remoteURL === directURL(address)) ? selection : undefined;
}

/**
 * Under a live connection to a plain address whose key was just learned: the tunnel for that connection to move onto.
 * Under one on the relay: verifies a direct address now (a pinned tunnel and the health challenge, never a
 * cached answer) without touching the path the connection is carried on, and keeps the verified tunnel open for the
 * connection to move onto (`Transport`'s make-before-break). The URL to open the new socket at, or null.
 */
export async function checkDirectPath(server: StoredServer): Promise<{ url: string; path: TransportPath | "address" } | null> {
  const address = pinnedAddress(server);
  if (address) return { url: await addressTunnelURL(server, address), path: "address" };
  if (server.transportKind !== "link") return null;
  const entry = paths.get(server.id);
  if (!entry || entry.current !== "relay" || !live.has(server.id)) return null;
  const addresses = directAddressesFor(server);
  const previous = moveCandidates.get(server.id);
  const winner = addresses.length === 0
    ? null
    : await firstVerified(
        addresses.map((address) => probeAddress(server, address)),
        (late) => {
          if (late.tunnelKey !== moveCandidates.get(server.id)?.tunnelKey && late.tunnelKey !== entry.direct?.tunnelKey) void stopTunnel(late.tunnelKey);
        },
      );
  // The connection ended, or moved, while this was checked: what it found is of no use.
  if (paths.get(server.id) !== entry || entry.current !== "relay" || !live.has(server.id)) {
    if (winner && winner.tunnelKey !== entry.direct?.tunnelKey) void stopTunnel(winner.tunnelKey);
    return null;
  }
  if (previous && previous.tunnelKey !== winner?.tunnelKey && previous.tunnelKey !== entry.direct?.tunnelKey) void stopTunnel(previous.tunnelKey);
  if (!winner) {
    moveCandidates.delete(server.id);
    return null;
  }
  moveCandidates.set(server.id, winner);
  return { url: rewriteSelection(server, winner), path: winner.path };
}

/**
 * The live connection moved onto the direct path `checkDirectPath` found: that path is the current one from now on.
 * The relay's tunnel stays open, as the fallback and for the old socket's last answers.
 */
export function transportMoved(server: StoredServer): void {
  const entry = paths.get(server.id);
  const candidate = moveCandidates.get(server.id);
  moveCandidates.delete(server.id);
  if (!entry || !candidate) return;
  entry.direct = candidate;
  entry.current = "direct";
  directSuppressedUntil.delete(server.id);
  live.add(server.id);
  publishPath(server.id);
}

/** A move onto the direct path did not happen: its tunnel is closed; the relay connection is left as it is. */
export function moveAbandoned(server: StoredServer): void {
  const candidate = moveCandidates.get(server.id);
  moveCandidates.delete(server.id);
  if (candidate && candidate.tunnelKey !== paths.get(server.id)?.direct?.tunnelKey) void stopTunnel(candidate.tunnelKey);
}

/** The connection on the current path opened: until it fails, that path is the one every caller uses (`resolveStoredServerURL`). */
export function transportOpened(server: StoredServer): void {
  if (server.transportKind === "link" && paths.get(server.id)?.current) live.add(server.id);
}

/**
 * A connection already open to the computer's hosted address (a pairing by that address that just became a Relay route,
 * `linkRouteChange`) counts as on the relay: the path label says so, and `checkDirectPath` looks for a direct path
 * beside it. It is no tunnel: its own TLS was checked when it opened. Once it ends, the relay is measured afresh through
 * a pinned tunnel like any other.
 */
export function adoptRelayConnection(server: StoredServer): void {
  if (server.transportKind !== "link") return;
  const entry = pathsFor(server.id);
  if (entry.current) return;
  const address = requireTLSServerURL(server.url);
  entry.relay = { path: "relay", remoteURL: server.url, localOrigin: `${address.protocol}//${address.host}`, tunnelKey: "", rttMs: NaN, measuredAt: Date.now() };
  entry.current = "relay";
  live.add(server.id);
  publishPath(server.id);
}

/**
 * The app is back in front, or on a new network (core/transport.ts `restart`): what was learned while it was away or on
 * the network before is let go. Android 15 blocks a background app's network (netpolicy `blocked=APP_BACKGROUND`), so a
 * direct path that failed then is tried again now rather than after `DIRECT_SUPPRESS_MS`, and a choice of path begun
 * then (its dials may hang until their own timeouts) is not waited on: the next caller starts a fresh one.
 */
export function pathsAfresh(server: StoredServer): void {
  addressTunnelAfresh(server.id);
  if (server.transportKind !== "link") return;
  epochs.set(server.id, epochOf(server.id) + 1);
  directSuppressedUntil.delete(server.id);
  resolving.delete(server.id);
  directProbes.delete(server.id);
}

/** The live connection failed: a failed direct path is closed and the relay kept ready; a failed relay is closed so it is measured afresh. */
export async function transportFailed(server: StoredServer): Promise<void> {
  if (server.transportKind !== "link") return closeAddressTunnel(server.id);
  live.delete(server.id);
  moveAbandoned(server);
  const entry = paths.get(server.id);
  if (!entry?.current) return invalidateStoredServerTransport(server);
  const failed = entry.current === "direct" ? entry.direct : entry.relay;
  if (entry.current === "direct") delete entry.direct;
  else delete entry.relay;
  delete entry.current;
  publishPath(server.id);
  if (failed) await stopTunnel(failed.tunnelKey);
}

/** Closes every tunnel kept for a computer (forgotten, re-paired, switched away from). */
export async function invalidateStoredServerTransport(server: StoredServer): Promise<void> {
  if (server.transportKind !== "link") return closeAddressTunnel(server.id);
  live.delete(server.id);
  moveAbandoned(server);
  const entry = paths.get(server.id);
  paths.delete(server.id);
  publishPath(server.id);
  await Promise.all([entry?.relay, entry?.direct].map((selection) => (selection ? stopTunnel(selection.tunnelKey) : undefined)));
}

/** A one-time tunnel to the pairing admission URL (`pair:<route>`); release it when the pairing ends. */
export function resolvePairingLinkURL(input: { routeId: string; transportPin: string; url: string }): Promise<string> {
  return resolveOnDemandLinkURL(`pair:${input.routeId}`, input);
}

export function releasePairingLinkTransport(routeId: string): Promise<void> {
  return stopTunnel(`pair:${routeId}`);
}

/** A tunnel to the route's stable URL, never the one-time admission, so it can ask an already-paired daemon about this phone. */
export function resolvePairingConfirmURL(input: { routeId: string; transportPin: string; url: string }): Promise<string> {
  return resolveOnDemandLinkURL(`pair-confirm:${input.routeId}`, input);
}

export function releasePairingConfirmTransport(routeId: string): Promise<void> {
  return stopTunnel(`pair-confirm:${routeId}`);
}

async function resolveOnDemandLinkURL(key: string, input: { transportPin: string; url: string }): Promise<string> {
  const parsed = requireTLSServerURL(input.url);
  const link = tunnels();
  let result: { port: number };
  try {
    result = await link.start(key, parsed.hostname, parsed.port ? Number(parsed.port) : 443, input.transportPin, "on-demand");
  } catch {
    throw new Error(LINK_PAIRING_UNREACHABLE_MESSAGE);
  }
  return rewriteURL(input.url, `ws://127.0.0.1:${result.port}`);
}

async function stopTunnel(key: string): Promise<void> {
  if (!key) return;
  await platform().linkTunnels?.stop(key).catch(() => undefined);
}

function linkCandidates(server: StoredServer): StoredTransportCandidate[] {
  const configured = (server.transportCandidates || []).filter((candidate) => candidate.kind === "link");
  return configured.length > 0 ? configured : [{ name: "Mewla Relay", kind: "link", url: server.url }];
}

function requireTLSServerURL(value: string): URL {
  const parsed = new URL(value);
  if (parsed.protocol !== "wss:") throw new Error("Mewla Relay requires a wss:// candidate.");
  return parsed;
}

function rewriteSelection(server: StoredServer, selection: Selection): string {
  // A direct address only ever reaches the phone's own loopback tunnel, on the request path the caller asked for.
  if (selection.path !== "relay") return rewriteURL(server.url, selection.localOrigin);
  const requested = new URL(server.url);
  const selected = new URL(selection.remoteURL);
  return requested.origin === selected.origin ? rewriteURL(server.url, selection.localOrigin) : rewriteURL(selection.remoteURL, selection.localOrigin);
}

function sleep(ms: number): Promise<null> {
  return new Promise((resolve) => setTimeout(() => resolve(null), ms));
}

function rewriteURL(remoteURL: string, localOrigin: string): string {
  const remote = new URL(remoteURL);
  const local = new URL(localOrigin);
  remote.protocol = local.protocol;
  remote.hostname = local.hostname;
  remote.port = local.port;
  return remote.toString();
}

/** Forgets every path and every learned address (tests). */
export function resetLinkTransportForTests(): void {
  forgetLearnedDirectAddressesForTests();
  resetAddressTunnelsForTests();
  paths.clear();
  live.clear();
  moveCandidates.clear();
  directSuppressedUntil.clear();
  resolving.clear();
  directProbes.clear();
  epochs.clear();
  snapshots.clear();
}
