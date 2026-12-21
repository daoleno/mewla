import { effect, signal, untracked } from "nsh";
import { getOrCreateLocalDeviceIdentity } from "../../core/auth";
import { phonesAndBrowsers, removedDevices, renamedTo, type DeviceRow, type RemovedRow } from "../../core/mac/thisMac";
import { forgetRemovedDevice, listPairedDevices, renameDevice, restoreDevice, revokeDevice, type PairedDevice } from "../../core/settings/computer";
import type { StoredServer } from "../../core/servers";
import { showAlert } from "../shell/alert";
import { connection, current } from "../session";

/**
 * The current computer's phones and apps (owner 12-17; 12-21 redesign): one list the computer page shows and each
 * device's own page reads. Read while the computer page shows it and its connection is up. What was read is that
 * computer's only: another computer in use shows none of it (it is cleared at the switch, wherever the person is), and
 * a revoke's Undo is offered only on the computer it was made on. A dropped connection keeps the list as it was.
 */
const listed = signal<PairedDevice[]>([]);
const ownId = signal("");
const removedList = signal<RemovedRow[]>([]);
/** Which computer the list is of (its stored id), once read. */
const readFor = signal("");
/** What did not go through, said under the list, or under a device's page. */
export const devicesFailed = signal("");

/** A revoke the person just made, still undoable for a moment (the computer holds the device two minutes). */
export const UNDO_MS = 15_000;
const revokedOn = signal<{ ids: string[]; name: string; serverId: string } | null>(null);
/** The revoke still undoable on the computer in use, else null. */
export const revoked = (): { ids: string[]; name: string } | null => {
  const last = revokedOn();
  return last && last.serverId === current()?.id ? last : null;
};
let revokedTimer: ReturnType<typeof setTimeout> | null = null;

/** Whether the list was read for the computer in use (a device missing from it is gone, not unread). */
export const devicesRead = (): boolean => Boolean(readFor()) && readFor() === current()?.id;
export const deviceRows = (): DeviceRow[] => (devicesRead() ? phonesAndBrowsers(listed(), ownId(), new Date()) : []);
export const removedRows = (): RemovedRow[] => (devicesRead() ? removedList() : []);
/** The device a page shows, by its row's id; null once it is gone (revoked, another computer). */
export const deviceById = (id: string): DeviceRow | null => deviceRows().find((row) => row.id === id) ?? null;
function read(server: StoredServer): Promise<void> {
  return Promise.all([listPairedDevices(server), getOrCreateLocalDeviceIdentity()])
    .then(([list, identity]) => {
      if (untracked(current)?.id !== server.id) return;
      listed.set(list.devices);
      ownId.set(identity.deviceId);
      removedList.set(removedDevices(list.removed, new Date()));
      readFor.set(server.id);
    })
    .catch(() => {});
}

/** Reads the list now (a page shown again). */
export function readDevices(): void {
  const server = untracked(current);
  if (server && untracked(connection) === "connected") void read(server);
}

/** Another computer's list is not this one's: what was read, a revoke's Undo and a failure go. */
function forgetList(): void {
  forgetUndo();
  devicesFailed.set("");
  listed.set([]);
  removedList.set([]);
  readFor.set("");
}

/** Keeps the list for the computer in use while the caller is shown (its effect: the computer page's). */
export function followDevices(): void {
  effect(() => {
    const server = current();
    const up = connection() === "connected";
    untracked(() => {
      if (readFor() && readFor() !== server?.id) forgetList();
      if (server && up) void read(server);
    });
  });
}

/** Runs `work` for the computer in use, then reads the list again; a failure is said (`because`). */
async function onServer(work: (server: StoredServer) => Promise<boolean>, because: string): Promise<boolean> {
  const server = untracked(current);
  if (!server) return false;
  devicesFailed.set("");
  const ok = await work(server).catch(() => false);
  if (untracked(current)?.id !== server.id) return false;
  if (!ok) devicesFailed.set(because);
  await read(server);
  return ok;
}

function forgetUndo(): void {
  if (revokedTimer) clearTimeout(revokedTimer);
  revokedTimer = null;
  revokedOn.set(null);
}

/** Rename: the platform's own text field in an alert, the name selected; every pairing of the device takes it. */
export async function renameDeviceRow(row: DeviceRow): Promise<void> {
  const { action, value } = await showAlert({
    title: "Rename",
    input: { defaultValue: row.name, placeholder: row.name, selectTextOnFocus: true, required: true },
    actions: [{ id: "cancel", label: "Cancel", role: "cancel" }, { id: "save", label: "Save" }],
  });
  const name = action === "save" ? renamedTo(value, row.name) : null;
  if (!name) return;
  await onServer(async (server) => (await Promise.all(row.ids.map((id) => renameDevice(server, id, name)))).every(Boolean), "Couldn't rename it");
}

/**
 * Revoke access, after the person's yes: the device loses access at once (every pairing of it), and for a moment a
 * toast offers Undo. Whether it was revoked.
 */
export async function revokeDeviceRow(row: DeviceRow): Promise<boolean> {
  const { action } = await showAlert({
    title: `Revoke access for ${row.name}?`,
    actions: [{ id: "cancel", label: "Cancel", role: "cancel" }, { id: "revoke", label: "Revoke", role: "destructive" }],
  });
  if (action !== "revoke") return false;
  forgetUndo();
  const done = await onServer(async (server) => (await Promise.all(row.ids.map((id) => revokeDevice(server, id)))).every(Boolean), "Couldn't revoke it");
  if (!done) return false;
  revokedOn.set({ ids: row.ids, name: row.name, serverId: untracked(current)?.id ?? "" });
  revokedTimer = setTimeout(forgetUndo, UNDO_MS);
  return true;
}

/** Undo of the revoke: the computer trusts those pairings again, with their keys. */
export async function undoRevoke(): Promise<void> {
  const last = untracked(revoked);
  if (!last) return forgetUndo();
  forgetUndo();
  await onServer(async (server) => (await Promise.all(last.ids.map((id) => restoreDevice(server, id)))).every(Boolean), "Couldn't undo it");
}

/** Clear: the devices Sessions removed leave the list. The computer's device log keeps them. */
export async function clearRemoved(): Promise<void> {
  const gone = untracked(removedList).map((row) => row.id);
  if (!gone.length) return;
  removedList.set([]);
  await onServer(async (server) => (await Promise.all(gone.map((id) => forgetRemovedDevice(server, id)))).every(Boolean), "Couldn't clear them");
}
