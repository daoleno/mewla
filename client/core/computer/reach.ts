/**
 * One computer as the computer page lists it and its own page shows it, whatever way this app reaches it: one
 * identity (its daemon id, else the stored entry's id; never its name), one row, one page. What differs is only
 * what can be done with it:
 *
 * - current: the computer in use; its page is the computer page itself.
 * - direct:  paired with this app; one tap makes it the one in use.
 * - via:     not paired with this app; the computer in use reaches it (its Brain runs Work there). Seen from here;
 *            pairing it is the way to switch to it.
 * - both:    paired with this app and reached by the computer in use.
 * - none:    paired once, but it forgot this app (pair again).
 *
 * Pure: ui/computer/ComputerDetail.tsx feeds it the stored computers and the current computer's `computers` view.
 */
import { memoryUsedBytes, primaryDisk } from "../resources/presentation";
import type { ResourceTelemetry } from "../resources/resourceTelemetry";
import type { ComputerCheck } from "../settings/computer";
import type { StoredServer } from "../storedServerContract";
import { cpuBusy, peerOf, type ComputersView, type PairedComputer, type PeerLoad } from "./computers";

export type Reach = "current" | "direct" | "via" | "both" | "none";

export interface ComputerEntry {
  /** Its page's key: the daemon id when known, else the stored entry's id. */
  key: string;
  name: string;
  reach: Reach;
  server?: StoredServer;
  peer?: PairedComputer;
}

/** The key of a stored computer's page. */
export function serverKey(server: Pick<StoredServer, "id" | "daemonId">): string {
  return server.daemonId?.toLowerCase() || `server:${server.id}`;
}

/**
 * Computers that share a name, told apart by the start of each one's daemon id (the words `mewla computers` takes
 * for one: "name it by the start of its id"), by page key. A name no other computer has gets none.
 */
export function twinTags(items: readonly { key: string; name: string; daemonId?: string }[]): Record<string, string> {
  const seen = new Map<string, Set<string>>();
  for (const item of items) {
    const name = item.name.trim().toLowerCase();
    if (!seen.has(name)) seen.set(name, new Set());
    seen.get(name)!.add(item.key);
  }
  const out: Record<string, string> = {};
  for (const item of items) {
    if ((seen.get(item.name.trim().toLowerCase())?.size ?? 0) > 1 && item.daemonId) out[item.key] = `ID ${item.daemonId.toLowerCase().slice(0, 6)}`;
  }
  return out;
}

/** The computer a page key names, from what the app knows now; undefined once it is gone from both. */
export function computerEntry(key: string, input: { servers: readonly StoredServer[]; currentId?: string | null; view: ComputersView | null; checks?: Record<string, ComputerCheck | undefined> }): ComputerEntry | undefined {
  const server = input.servers.find((s) => serverKey(s) === key);
  const peer = server ? peerOf(input.view, server) : input.view?.computers.find((c) => c.daemonId === key);
  if (!server && !peer) return undefined;
  const name = server?.name || peer?.name || server?.url || "Computer";
  if (server && server.id === input.currentId) return { key, name, reach: "current", server };
  if (server && input.checks?.[server.id]?.state === "unpaired") return { key, name, reach: "none", server, ...(peer ? { peer } : {}) };
  if (server) return { key, name, reach: peer ? "both" : "direct", server, ...(peer ? { peer } : {}) };
  return { key, name, reach: "via", peer: peer! };
}

/** Whether one tap can make it the computer in use. */
export const canSwitch = (reach: Reach): boolean => reach === "direct" || reach === "both";

/** A resource tile: one meaning for all three, the share in use, in the same unit as its words. */
export interface LoadTile {
  label: "CPU" | "Memory" | "Disk";
  /** "3%": the share in use. */
  value: string;
  /** "18.5 of 64 GB": the amounts the share is of. */
  detail?: string;
  /** 0–1, the bar: the same share as `value`. */
  share?: number;
}

const GB = 1024 ** 3;
/** "18.5 GB", "926 GB": one decimal under 100 GB. */
export function gbWords(bytes: number): string {
  const gb = bytes / GB;
  return `${gb >= 100 ? Math.round(gb) : Math.round(gb * 10) / 10} GB`;
}
const pct = (share: number) => `${Math.round(share * 100)}%`;

/** The three tiles of a computer's load: CPU, memory and disk in use, each value its bar. */
export function loadTiles(load: PeerLoad): LoadTile[] {
  const tiles: LoadTile[] = [];
  const cpu = cpuBusy(load);
  tiles.push({ label: "CPU", value: cpu === undefined ? "—" : `${Math.round(cpu)}%`, detail: load.cores ? `Load ${load.load1.toFixed(1)} · ${load.cores} cores` : `Load ${load.load1.toFixed(1)}`, ...(cpu === undefined ? {} : { share: cpu / 100 }) });
  if (load.memoryTotal && load.memoryUsed !== undefined) {
    const share = Math.min(1, load.memoryUsed / load.memoryTotal);
    tiles.push({ label: "Memory", value: pct(share), detail: `${gbWords(load.memoryUsed)} of ${gbWords(load.memoryTotal)}`, share });
  } else tiles.push({ label: "Memory", value: "—" });
  if (load.diskTotal && load.diskFree !== undefined) {
    const used = Math.max(0, load.diskTotal - load.diskFree);
    const share = Math.min(1, used / load.diskTotal);
    tiles.push({ label: "Disk", value: pct(share), detail: `${gbWords(load.diskFree)} free of ${gbWords(load.diskTotal)}`, share });
  } else tiles.push({ label: "Disk", value: "—" });
  return tiles;
}

/**
 * The computer in use's load, from its own resource reading (no computer says its load in its own `computers` view):
 * the figures its Resources page shows, in the shape the others report theirs.
 */
export function loadOfReading(reading: ResourceTelemetry): PeerLoad {
  const disk = primaryDisk(reading);
  const used = memoryUsedBytes(reading);
  return {
    sampledAt: reading.sampledAt,
    cpuPercent: reading.cpu.utilizationPercent,
    load1: reading.cpu.load1 ?? 0,
    cores: reading.cpu.perCorePercent.length || undefined,
    memoryTotal: reading.memory.totalBytes,
    memoryUsed: used,
    diskTotal: disk?.totalBytes,
    diskFree: disk?.freeBytes,
  };
}

/** A sample older than this is said with its time, not as now. */
export const LOAD_FRESH_MS = 2 * 60_000;
