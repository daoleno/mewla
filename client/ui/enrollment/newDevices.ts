import { computed, signal, Storage, untracked } from "nsh";
import { getOrCreateLocalDeviceIdentity } from "../../core/auth";
import { listPairedDevices, type PairedDevice } from "../../core/settings/computer";
import type { StoredServer } from "../../core/storedServerContract";
import { current, onTransport } from "../session";
import { addBrowserOpen } from "./state";

/**
 * Devices paired with the current computer since this app last looked (security report 12-20: three stranger browsers
 * were let in and nothing said so). Each is shown once, with Revoke (DeviceAdded.tsx); "It's mine" or Revoke settles it.
 * The first look at a computer takes what is paired then as known, so an update shows nothing old.
 */
const KNOWN_KEY = (server: StoredServer) => `mewla:v1:devices-known:${server.daemonPublicKey || server.id}`;
/** A device paired longer ago than this is not news. */
const NEWS_DAYS = 7;

const unseen = signal<PairedDevice[]>([]);
let known: { serverId: string; ids: Set<string> } | null = null;

async function knownIds(server: StoredServer): Promise<Set<string> | null> {
  if (known?.serverId === server.id) return known.ids;
  try {
    const raw = await Storage.getItem(KNOWN_KEY(server));
    const ids = raw ? new Set(JSON.parse(raw) as string[]) : null;
    if (ids) known = { serverId: server.id, ids };
    return ids;
  } catch {
    return null;
  }
}

function keep(server: StoredServer, ids: Set<string>): void {
  known = { serverId: server.id, ids };
  void Storage.setItem(KNOWN_KEY(server), JSON.stringify([...ids])).catch(() => {});
}

let reading = false;
async function refresh(): Promise<void> {
  const server = untracked(current);
  if (!server || reading) return;
  reading = true;
  try {
    const [{ devices }, identity, ids] = await Promise.all([listPairedDevices(server), getOrCreateLocalDeviceIdentity(), knownIds(server)]);
    if (untracked(current)?.id !== server.id) return;
    const people = devices.filter((device) => device.kind !== "computer");
    if (!ids) {
      keep(server, new Set(people.map((device) => device.id)));
      return unseen.set([]);
    }
    const since = Date.now() - NEWS_DAYS * 86_400_000;
    unseen.set(people.filter((device) => device.id !== identity.deviceId && !ids.has(device.id) && Date.parse(device.added_at) >= since)
      .sort((a, b) => Date.parse(a.added_at) - Date.parse(b.added_at)));
  } catch {
    // Read again on the next connect or announcement.
  } finally {
    reading = false;
  }
}

onTransport((transport) => {
  unseen.set([]);
  const stops = [transport.on("connected", () => void refresh()), transport.on("device_added", () => void refresh())];
  return () => {
    stops.forEach((stop) => stop());
    unseen.set([]);
  };
});

/** The oldest device to tell the person about, or null; none while Add a browser is open (it says so itself). */
export const newDevice = computed(() => (addBrowserOpen() ? null : (unseen()[0] ?? null)));

/** This device let it in, or the person said it is theirs, or it was revoked: no more news of it. */
export function settleDevice(id: string): void {
  const server = untracked(current);
  unseen.set(untracked(unseen).filter((device) => device.id !== id));
  if (!server || known?.serverId !== server.id) return;
  keep(server, new Set([...known.ids, id]));
}
