import { verifyDaemonAssertion } from "../deviceAuthContract";
import { answerError, bodyPurpose, signedFetch } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";

/**
 * The computers paired with this phone, working as one team once the person says yes
 * to each two: then each can start Workers, read files and run commands on the other,
 * as the person. The phone, trusted by every one of them, asks that question once per
 * pair, introduces the two on a yes and tells both; it never joins two by itself. When
 * one is removed, it tells the others to forget it.
 */

/** A computer another one works with, as that one lists it (GET /computers). */
export interface ComputerPeer {
  name: string;
  daemon_id?: string;
  device_id?: string;
  direction: "outbound" | "inbound";
  online: boolean;
  last_seen?: string;
  version?: string;
  last_error?: string;
  /** The person said yes to this pair here: that computer may start Workers, read files and run commands on this one. */
  allowed?: boolean;
  /** What the other computer last said of the same yes, when it said. */
  allowed_there?: boolean;
}

/** A computer's entries in a peer list, either way: an inbound one may know only the start of the daemon id, from its device id. */
export function peersForDaemon(peers: readonly ComputerPeer[], daemonId: string): ComputerPeer[] {
  const id = daemonId.toLowerCase();
  if (!id) return [];
  return peers.filter((peer) => {
    if (peer.daemon_id) return peer.daemon_id.toLowerCase() === id;
    const prefix = peer.device_id?.replace(/^computer-/, "").toLowerCase();
    return Boolean(prefix && prefix.length >= 16 && id.startsWith(prefix));
  });
}

/** Whether a computer whose peer list is `peers` dials the computer `daemonId`. */
export function dials(peers: readonly ComputerPeer[], daemonId: string): boolean {
  return peersForDaemon(peers, daemonId).some((peer) => peer.direction === "outbound");
}

/** The addresses of `other` another computer could dial. The phone's own Link tunnel is never passed on. */
export function otherComputerURLs(other: StoredServer): string[] {
  const urls: string[] = [];
  const add = (value: string | undefined) => {
    const trimmed = value?.trim();
    if (!trimmed) return;
    try {
      const parsed = new URL(trimmed);
      if (parsed.protocol === "ws:") parsed.protocol = "http:";
      if (parsed.protocol === "wss:") parsed.protocol = "https:";
      if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return;
      const base = `${parsed.protocol}//${parsed.host}`;
      if (!urls.includes(base)) urls.push(base);
    } catch {
      // Not an address.
    }
  };
  if (other.transportKind !== "link") add(other.url);
  for (const candidate of other.transportCandidates ?? []) {
    if (candidate.kind === "manual") add(candidate.url);
  }
  return urls;
}

/** The computers `server` works with. */
export async function listComputers(server: StoredServer): Promise<ComputerPeer[]> {
  const response = await signedFetch(server, "GET", "/computers", "mewla-computer-admin:list:GET:/computers");
  if (!response.ok) throw await answerError(server, response);
  const body = (await response.json()) as { computers?: ComputerPeer[] };
  return body.computers ?? [];
}

/** The computer's own rules: every Worker started there gets them, whichever Brain started it. */
export async function getComputerRules(server: StoredServer): Promise<string> {
  const response = await signedFetch(server, "GET", "/computers/rules", "mewla-computer-admin:rules:GET:/computers/rules");
  if (!response.ok) throw await answerError(server, response);
  const body = (await response.json()) as { rules?: string };
  return body.rules ?? "";
}

/** Replaces the computer's own rules ("" clears them); answers what it now holds. */
export async function setComputerRules(server: StoredServer, rules: string): Promise<string> {
  const response = await signedFetch(server, "PUT", "/computers/rules", bodyPurpose("mewla-computer-admin:rules:PUT:/computers/rules"), {
    body: { rules },
  });
  if (!response.ok) throw await answerError(server, response);
  const body = (await response.json()) as { rules?: string };
  return body.rules ?? "";
}

/**
 * Lets `from` hand work to `to`: the phone asks `to` for a one-time invite and gives it
 * to `from`, which pairs with `to` itself and pins the key this phone pinned.
 */
export async function connectComputers(from: StoredServer, to: StoredServer): Promise<void> {
  const inviteResponse = await signedFetch(to, "POST", "/computers/invite", "mewla-computer-admin:invite:POST:/computers/invite");
  if (!inviteResponse.ok) throw await answerError(to, inviteResponse);
  const invite = (await inviteResponse.json()) as { invite?: string; assertion_timestamp?: string; assertion_nonce?: string; assertion_signature?: string };
  const signed = await verifyDaemonAssertion({
    purpose: "mewla-computer-invite",
    daemonId: to.daemonId,
    daemonPublicKey: to.daemonPublicKey,
    timestamp: invite.assertion_timestamp,
    nonceHex: invite.assertion_nonce,
    signatureHex: invite.assertion_signature,
  });
  if (!signed || !invite.invite) throw new Error(`${to.name} did not answer with its own key`);
  const response = await signedFetch(from, "POST", "/computers", bodyPurpose("mewla-computer-admin:add:POST:/computers"), {
    body: { invite: invite.invite, name: to.name, urls: otherComputerURLs(to), expected_daemon_id: to.daemonId },
  });
  if (!response.ok) throw await answerError(from, response);
}

async function forgetOn(server: StoredServer, daemonId: string): Promise<void> {
  const response = await signedFetch(server, "DELETE", "/computers", bodyPurpose("mewla-computer-admin:remove:DELETE:/computers"), {
    body: { expected_daemon_id: daemonId },
  });
  if (!response.ok) throw await answerError(server, response);
}

/**
 * Ends working together between `current` and the computer whose daemon is `otherDaemonId`,
 * both ways: `current` forgets it, and `other` forgets `current` when this phone knows it.
 * Throws when `current` could not be told.
 */
export async function forgetComputer(current: StoredServer, otherDaemonId: string, other: StoredServer | null): Promise<void> {
  await forgetOn(current, otherDaemonId);
  if (other) await forgetOn(other, current.daemonId).catch(() => {});
}

/** Allows (or, with `deny`, stops) the computer `otherDaemonId` on `server`: the person's yes, said there. */
export async function allowComputer(server: StoredServer, otherDaemonId: string, deny = false): Promise<void> {
  const response = await signedFetch(server, "POST", "/computers/allow", bodyPurpose("mewla-computer-admin:allow:POST:/computers/allow"), {
    body: deny ? { expected_daemon_id: otherDaemonId, deny: true } : { expected_daemon_id: otherDaemonId },
  });
  if (!response.ok) throw await answerError(server, response);
}

/** Two computers on this phone that could not be introduced after the person said yes. */
interface ComputersApart {
  daemonIds: [string, string];
  at: number;
}

/** Two computers on this phone that do not work as one yet: they wait for the person's yes. */
export interface WaitingPair {
  key: string;
  daemonIds: [string, string];
  /** One already dials the other: only the yes is missing. */
  joined: boolean;
}

export interface TeamDeps {
  list: (server: StoredServer) => Promise<ComputerPeer[]>;
  connect: (from: StoredServer, to: StoredServer) => Promise<void>;
  allow: (server: StoredServer, otherDaemonId: string) => Promise<void>;
  now: () => number;
}

const defaultDeps: TeamDeps = { list: listComputers, connect: connectComputers, allow: allowComputer, now: () => Date.now() };

const apart = new Map<string, ComputersApart>();
const waiting = new Map<string, WaitingPair>();
let running: Promise<void> | null = null;
const listeners = new Set<() => void>();

export const pairKey = (left: string, right: string) => [left, right].sort().join(":");

/**
 * Looks at every two of `servers` (computers that answer now): a pair works as one when
 * one dials the other and both hold the person's yes; any other pair waits for it.
 * Nothing is joined or allowed here. One run at a time; a second call joins the first.
 */
export function reviewComputers(servers: readonly StoredServer[], deps: TeamDeps = defaultDeps): Promise<void> {
  if (running) return running;
  running = reviewAll(servers, deps).finally(() => {
    running = null;
    listeners.forEach((listener) => listener());
  });
  return running;
}

async function reviewAll(servers: readonly StoredServer[], deps: TeamDeps): Promise<void> {
  const peers = new Map<string, ComputerPeer[]>();
  await Promise.all(
    servers.map(async (server) => {
      try {
        peers.set(server.id, await deps.list(server));
      } catch {
        // It does not answer now; its pairs keep what the last look found.
      }
    }),
  );
  for (let i = 0; i < servers.length; i += 1) {
    for (let j = i + 1; j < servers.length; j += 1) {
      const left = servers[i];
      const right = servers[j];
      const leftPeers = peers.get(left.id);
      const rightPeers = peers.get(right.id);
      if (!leftPeers || !rightPeers || left.daemonId === right.daemonId) continue;
      const key = pairKey(left.daemonId, right.daemonId);
      // Joined means one of the two dials the other. An inbound entry alone is
      // a key the other computer forgot: nobody dials.
      const joined = dials(leftPeers, right.daemonId) || dials(rightPeers, left.daemonId);
      // A computer from before the question says nothing of it (it has no door to open).
      const said = (list: readonly ComputerPeer[], id: string) => peersForDaemon(list, id).some((peer) => peer.allowed !== false);
      if (joined && said(leftPeers, right.daemonId) && said(rightPeers, left.daemonId)) {
        waiting.delete(key);
        apart.delete(key);
        continue;
      }
      waiting.set(key, { key, daemonIds: [left.daemonId, right.daemonId], joined });
    }
  }
}

/**
 * The person's yes to `left` and `right` working as one: introduces them when neither
 * dials the other, then tells both. Throws when it could not; that pair then says it.
 */
export async function allowPair(left: StoredServer, right: StoredServer, deps: TeamDeps = defaultDeps): Promise<void> {
  const key = pairKey(left.daemonId, right.daemonId);
  const [leftPeers, rightPeers] = await Promise.all([deps.list(left), deps.list(right)]);
  if (!dials(leftPeers, right.daemonId) && !dials(rightPeers, left.daemonId)) {
    // The one with an address another computer can reach is dialled; a computer
    // reached only through Mewla Link can still dial out.
    const [from, to] = otherComputerURLs(right).length === 0 && otherComputerURLs(left).length > 0 ? [right, left] : [left, right];
    try {
      await deps.connect(from, to);
    } catch {
      try {
        await deps.connect(to, from);
      } catch (error) {
        apart.set(key, { daemonIds: [left.daemonId, right.daemonId], at: deps.now() });
        listeners.forEach((listener) => listener());
        throw error;
      }
    }
  }
  apart.delete(key);
  await deps.allow(left, right.daemonId);
  await deps.allow(right, left.daemonId);
  waiting.delete(key);
  listeners.forEach((listener) => listener());
}

/** Runs `listener` after every look and every yes. */
export function onComputersJoined(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** The pairs that wait for the person's yes. */
export function waitingPairs(): WaitingPair[] {
  return [...waiting.values()];
}

/** The daemon ids of the computers that wait for the person's yes to work with `server`. */
export function computersWaitingFor(server: StoredServer): string[] {
  return idsWith(waiting.values(), server);
}

/** The daemon ids of the computers `server` could not be introduced to. */
export function computersApartFrom(server: StoredServer): string[] {
  return idsWith(apart.values(), server);
}

function idsWith(entries: Iterable<{ daemonIds: [string, string] }>, server: StoredServer): string[] {
  const ids: string[] = [];
  for (const entry of entries) {
    const [left, right] = entry.daemonIds;
    if (left === server.daemonId) ids.push(right);
    else if (right === server.daemonId) ids.push(left);
  }
  return ids;
}

/** How long each other computer gets to answer when one is removed. */
export const FORGET_TIMEOUT_MS = 8_000;

/**
 * Before `removed` leaves this phone, every other computer forgets it (and it them).
 * Returns the ones that could not be told: they keep working with `removed` until told there.
 */
export async function forgetEverywhere(
  removed: StoredServer,
  others: readonly StoredServer[],
  forget: (current: StoredServer, otherDaemonId: string, other: StoredServer) => Promise<unknown> = forgetComputer,
  timeoutMs = FORGET_TIMEOUT_MS,
): Promise<StoredServer[]> {
  const missed: StoredServer[] = [];
  await Promise.all(
    others
      .filter((other) => other.id !== removed.id && other.daemonId !== removed.daemonId)
      .map(async (other) => {
        try {
          await withTimeout(forget(other, removed.daemonId, removed), timeoutMs);
        } catch {
          missed.push(other);
        }
      }),
  );
  return others.filter((other) => missed.includes(other));
}

/** What a removal says when some computers did not answer. */
export function missedComputersMessage(removed: StoredServer, missed: readonly StoredServer[]): { title: string; detail: string } | null {
  if (missed.length === 0) return null;
  return {
    title: `${missed.map((other) => other.name).join(", ")} didn't answer`,
    detail: `It still works with ${removed.name}. On it, run mewla computers remove "${removed.name}".`,
  };
}

export function resetComputerTeamForTests(): void {
  apart.clear();
  waiting.clear();
  running = null;
}

function withTimeout<T>(promise: Promise<T>, ms: number): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("timed out")), ms);
    promise.then(
      (value) => {
        clearTimeout(timer);
        resolve(value);
      },
      (error) => {
        clearTimeout(timer);
        reject(error);
      },
    );
  });
}

/**
 * The stored server for another computer, so its page can be opened there.
 * The daemon may know only the start of that computer's id.
 */
export function serverForComputer(
  servers: readonly StoredServer[],
  daemonId: string | undefined,
  currentServerId: string | null,
): StoredServer | null {
  const id = daemonId?.trim().toLowerCase();
  if (!id || id.length < 16) return null;
  const matches = servers.filter(
    (server) => server.id !== currentServerId && server.daemonId?.toLowerCase().startsWith(id),
  );
  return matches.length === 1 ? matches[0] : null;
}
