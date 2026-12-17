/**
 * The other computers, as the current computer sees them (daemon WIRE §5, the `computers` message):
 * each paired computer's reachability, last seen and open requests, this computer's own count, and
 * its remote access connection. One source: the current computer's message. The phone does not ask
 * each computer for its state. Pure: ui/computer/computers.ts feeds it the frames.
 */
import type { ComputerCheck } from "../settings/computer";
import type { SessionActor } from "../settings/sessionActor";
import type { StoredServer } from "../storedServerContract";

export interface PairedComputer {
  daemonId?: string;
  name: string;
  /** This computer's channel to it is up now. */
  online: boolean;
  /** The newest frame on that channel (ms); absent: never seen. */
  lastSeen?: number;
  /** Its own count, only while online; absent means unknown, never 0. */
  openRequests?: number;
  version?: string;
  /** How busy it is, as it last said; only while online, from a computer the current one may use. */
  load?: PeerLoad;
  /** Whether it lets the current computer start Workers there, as it last said; absent while unknown. */
  lets?: boolean;
  /** The current computer uses it (it dialed it: an outbound entry). */
  uses?: boolean;
  /** It paired into the current computer (an inbound entry): it may run Workers there once the person says yes. */
  pairedIn?: boolean;
  /** The person let it start Workers on the current computer (Settings › Permissions); absent from an older computer. */
  allowed?: boolean;
  /** The Session that paired it here, and when (ms); absent when the person did. */
  addedBy?: SessionActor;
  addedAt?: number;
  /** What it runs, as it said: Go's GOOS ("darwin", "linux", "windows") and a Linux one's os-release ID; absent until said. */
  os?: string;
  distro?: string;
}

/** Another computer's CPU, memory and disk (daemon computers/load.go). */
export interface PeerLoad {
  sampledAt: number;
  /** "ok" | "warn" | "critical", as its own Resources page says. */
  state?: string;
  cpuPercent?: number;
  load1: number;
  cores?: number;
  memoryTotal?: number;
  memoryUsed?: number;
  diskTotal?: number;
  diskFree?: number;
}

export interface ComputerConnection {
  phase: "connecting" | "connected" | "offline";
  relay?: string;
  cause?: string;
  connectedAt?: number;
  /** The newest cause of the newest failed stretch, and when that stretch began. */
  lastFailure?: string;
  lastFailureAt?: number;
}

export interface ComputersView {
  computers: PairedComputer[];
  /** The current computer's own count. */
  openRequests: number;
  /** Absent while remote access is off, or with a self-hosted relay. */
  connection?: ComputerConnection;
  /** The current computer shows its Workers on other computers in their Terminal view (it proxies their pane). */
  remoteTerminal?: boolean;
  /** What the current computer runs (its mark); absent from an older computer. */
  system?: { os: string; distro?: string };
}

const str = (value: unknown): string | undefined => (typeof value === "string" && value.trim() ? value.trim() : undefined);
const count = (value: unknown): number | undefined => (typeof value === "number" && Number.isFinite(value) && value >= 0 ? Math.floor(value) : undefined);
const time = (value: unknown): number | undefined => {
  const at = typeof value === "string" ? Date.parse(value) : NaN;
  return Number.isFinite(at) ? at : undefined;
};

const num = (value: unknown): number | undefined => (typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : undefined);

export function decodeLoad(raw: unknown): PeerLoad | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const l = raw as Record<string, unknown>;
  const sampledAt = time(l.sampled_at);
  if (sampledAt === undefined) return undefined;
  return {
    sampledAt,
    state: str(l.state),
    cpuPercent: num(l.cpu_percent),
    load1: num(l.load1) ?? 0,
    cores: count(l.cores) || undefined,
    memoryTotal: num(l.memory_total) || undefined,
    memoryUsed: num(l.memory_used),
    diskTotal: num(l.disk_total) || undefined,
    diskFree: num(l.disk_free),
  };
}

/** How busy all its cores are, 0–100: the system's figure where it gives one, else the 1-minute load over the cores. */
export function cpuBusy(load: PeerLoad): number | undefined {
  if (load.cpuPercent !== undefined) return Math.min(100, load.cpuPercent);
  return load.cores ? Math.min(100, (load.load1 / load.cores) * 100) : undefined;
}

const GB = 1024 ** 3;
const gb = (bytes: number) => (bytes >= 100 * GB ? Math.round(bytes / GB).toString() : (Math.round((bytes / GB) * 10) / 10).toString());

/** A computer row's figures: "CPU 34% · RAM 20/64 GB · 2 Workers"; what it did not say is left out. */
export function peerLoadWords(load: PeerLoad | undefined, workers: number): string {
  const parts: string[] = [];
  const cpu = load ? cpuBusy(load) : undefined;
  if (cpu !== undefined) parts.push(`CPU ${Math.round(cpu)}%`);
  if (load?.memoryTotal && load.memoryUsed !== undefined) parts.push(`RAM ${gb(load.memoryUsed)}/${gb(load.memoryTotal)} GB`);
  if (workers > 0) parts.push(workers === 1 ? "1 Worker" : `${workers} Workers`);
  return parts.join(" · ");
}

/** The computers the current one knows that this phone is not paired with: shown from the current computer. */
export function unpairedPeers(view: ComputersView | null, servers: readonly Pick<StoredServer, "daemonId">[]): PairedComputer[] {
  const paired = new Set(servers.map((s) => s.daemonId?.toLowerCase()).filter(Boolean));
  return (view?.computers ?? []).filter((peer) => peer.daemonId && !paired.has(peer.daemonId));
}

export function decodeConnection(raw: unknown): ComputerConnection | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const c = raw as Record<string, unknown>;
  const phase = c.phase === "connecting" || c.phase === "connected" || c.phase === "offline" ? c.phase : undefined;
  if (!phase) return undefined;
  return {
    phase,
    relay: str(c.relay),
    cause: str(c.cause),
    connectedAt: time(c.connected_at),
    lastFailure: str(c.last_failure),
    lastFailureAt: time(c.last_failure_at),
  };
}

/** A `computers` frame, or null when it is not one this client can read. */
export function decodeComputers(frame: Record<string, unknown>): ComputersView | null {
  if (!Array.isArray(frame.computers)) return null;
  const computers: PairedComputer[] = [];
  for (const raw of frame.computers) {
    if (!raw || typeof raw !== "object") continue;
    const c = raw as Record<string, unknown>;
    const online = c.online === true;
    const direction = str(c.direction);
    const one: PairedComputer = {
      daemonId: str(c.daemon_id)?.toLowerCase(),
      name: str(c.name) ?? "",
      online,
      lastSeen: time(c.last_seen),
      // Offline is unknown: a count from before it went away says nothing now.
      openRequests: online ? count(c.open_requests) : undefined,
      version: str(c.version),
      load: online ? decodeLoad(c.load) : undefined,
      ...(typeof c.allowed_there === "boolean" ? { lets: c.allowed_there } : {}),
      // An older computer names no direction: what it lists, it uses.
      ...(direction === "inbound" ? { pairedIn: true } : { uses: true }),
      ...(typeof c.allowed === "boolean" ? { allowed: c.allowed } : {}),
      ...(c.added_by && typeof c.added_by === "object" ? { addedBy: c.added_by as SessionActor, addedAt: time(c.added_at) } : {}),
      ...(str(c.os) ? { os: str(c.os)!.toLowerCase() } : {}),
      ...(str(c.distro) ? { distro: str(c.distro)!.toLowerCase() } : {}),
    };
    // A computer paired both ways is two entries with one daemon id: one row, both ways (by that id, never by name).
    const twin = one.daemonId ? computers.find((other) => other.daemonId === one.daemonId) : undefined;
    if (!twin) {
      computers.push(one);
      continue;
    }
    const merged: PairedComputer = { ...twin, ...(twin.uses ? twin : one), uses: twin.uses || one.uses, pairedIn: twin.pairedIn || one.pairedIn };
    const allowed = twin.allowed || one.allowed;
    if (twin.allowed !== undefined || one.allowed !== undefined) merged.allowed = allowed;
    else delete merged.allowed;
    if (!merged.uses) delete merged.uses;
    if (!merged.pairedIn) delete merged.pairedIn;
    computers[computers.indexOf(twin)] = merged;
  }
  const system = frame.system && typeof frame.system === "object" ? (frame.system as Record<string, unknown>) : null;
  return {
    computers,
    openRequests: count(frame.open_requests) ?? 0,
    connection: decodeConnection(frame.connection),
    ...(frame.remote_terminal === true ? { remoteTerminal: true } : {}),
    ...(system && str(system.os) ? { system: { os: str(system.os)!.toLowerCase(), ...(str(system.distro) ? { distro: str(system.distro)!.toLowerCase() } : {}) } } : {}),
  };
}

/** The paired computer that is this stored one, by its daemon id. */
export function peerOf(view: ComputersView | null, server: Pick<StoredServer, "daemonId">): PairedComputer | undefined {
  const id = server.daemonId?.toLowerCase();
  return id ? view?.computers.find((peer) => peer.daemonId === id) : undefined;
}

export interface OtherComputerState {
  /** The words under its name: "Online · 1 needs you", "Offline · last seen 13:40", "Pair again". */
  word: string;
  /** Its row's red dot (and the cat's): it forgot this phone, or something there waits on the person. */
  needsYou: boolean;
  dim: boolean;
}

/**
 * Another computer's row (SPEC §1.3 "Computers"). The phone's own record says when it must be paired
 * again; the rest is the current computer's view of it. A computer the current one does not know (not
 * joined yet) says what the phone found when it last looked, or nothing.
 */
export function otherComputerState(input: { check?: ComputerCheck; peer?: PairedComputer; when: (at: number) => string }): OtherComputerState {
  if (input.check?.state === "unpaired") return { word: "Pair again", needsYou: true, dim: false };
  const peer = input.peer;
  if (peer) {
    if (peer.online) {
      const n = peer.openRequests ?? 0;
      return n > 0 ? { word: `Online · ${n === 1 ? "1 needs you" : `${n} need you`}`, needsYou: true, dim: false } : { word: "Online", needsYou: false, dim: false };
    }
    return { word: peer.lastSeen ? `Offline · last seen ${input.when(peer.lastSeen)}` : "Offline", needsYou: false, dim: true };
  }
  if (input.check?.state === "online") return { word: "Online", needsYou: false, dim: false };
  if (input.check?.state === "offline") return { word: "Offline", needsYou: false, dim: true };
  return { word: "", needsYou: false, dim: false };
}

/**
 * The current computer's own word on why it cannot be reached through Mewla's relay, with when that
 * began: "Relay unreachable · 13:40". None while its relay connection is up, or when it said no cause.
 */
export function relayDiagnosis(connection: ComputerConnection | undefined, when: (at: number) => string): string | null {
  if (!connection || connection.phase === "connected") return null;
  const cause = connection.lastFailure ?? connection.cause;
  if (!cause) return null;
  const words = cause[0]!.toUpperCase() + cause.slice(1);
  return connection.lastFailureAt ? `${words} · ${when(connection.lastFailureAt)}` : words;
}

/** "13:40" today, else "Nov 11": how a last-seen or a failure time reads. */
export function whenWords(at: number, now: number, format: { time: (at: number) => string; shortDate: (at: number) => string; sameDay: (a: number, b: number) => boolean }): string {
  return format.sameDay(at, now) ? format.time(at) : format.shortDate(at);
}
