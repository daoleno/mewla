import type { AgentUseStatus } from "../settings/computer";
import { chromeAccess, type ChromeAccess } from "../settings/computerModel";
import { grantRow, type ComputerGrant, type GrantRow } from "../settings/macGrants";
import type { ComputerPeer } from "../settings/computerTeam";
import type { SessionActor } from "../settings/sessionActor";

/**
 * Settings › Permissions (DESIGN mewla-permissions-settings-1214): every permission of one computer in one place, and
 * the words for them wherever else they show (one line and Open). Pure: the page reads the computer, this says what
 * each row is.
 */

/** A macOS grant the screen needs, by the daemon's id. */
export type GrantId = "screen_recording" | "accessibility";

/** One row of a computer's Permissions, as a jump names it: the page opens there and, once it is done, goes back. */
export type PermissionItem =
  | "agents"
  | GrantId
  | "chrome"
  | "iphone"
  | "outside_agents"
  | "see_screen"
  | "phone_use"
  | `computer:${string}`;

/** macOS's own names: the person finds them so in System Settings. */
const TITLES: Record<string, string> = { screen_recording: "Screen recording", accessibility: "Accessibility", chrome: "Chrome" };

/** A permission's name wherever it shows (the daemon sends its id: `screen_recording`). */
export function permissionTitle(id: string | undefined): string {
  if (!id) return "Screen recording";
  const named = TITLES[id.toLowerCase()];
  if (named) return named;
  const words = id.replace(/[_-]+/g, " ").trim();
  return words ? words[0]!.toUpperCase() + words.slice(1).toLowerCase() : "Screen recording";
}

/** One macOS grant's row: allowed, Allow, or Restart Mewla (given, in effect once Mewla starts again). */
export interface GrantView {
  id: string;
  title: string;
  row: GrantRow;
  grant?: ComputerGrant;
}

/**
 * The computer's macOS grants, every one it reports (`computer.permissions`), in its order. A computer older than
 * that list names only the first one missing (`computer.permission`): that one row. None off a Mac.
 */
export function grantViews(status: AgentUseStatus | null | undefined): GrantView[] {
  const computer = status?.computer;
  if (!computer) return [];
  if (computer.permissions?.length) {
    return computer.permissions.flatMap((grant) => {
      const row = grantRow(grant.state);
      return row ? [{ id: grant.id, title: permissionTitle(grant.id), row, grant }] : [];
    });
  }
  if (computer.state === "permission" && computer.permission) {
    const id = computer.permission.toLowerCase();
    return [{ id, title: permissionTitle(id), row: "allow" }];
  }
  return [];
}

/** Chrome's row: the extension on, the one action that fixes it, or the plain state. */
export function chromeView(status: AgentUseStatus | null | undefined): ChromeAccess | null {
  return chromeAccess(status ?? null);
}

/** What the computer says of its screen when nothing can be done from here (locked, turned off there): one line, or none. */
export function screenState(status: AgentUseStatus | null | undefined, name: string): string | null {
  switch (status?.computer?.state) {
    case "locked": return "Locked";
    case "screen_off": return `Turned off on ${name}`;
    case "unavailable": return "Unavailable";
    default: return null;
  }
}

/** A computer that may run Workers on this one, or could: its switch. */
export interface WorkerSwitch {
  daemonId: string;
  name: string;
  /** The person let it run Workers here. */
  allowed: boolean;
  /** This app's own entry for it, when it is paired here too. */
  serverId?: string;
  /** The Session that said yes, and when; absent when the person did. */
  allowedBy?: SessionActor;
  allowedAt?: string;
}

interface PairedHere {
  id: string;
  name: string;
  daemonId: string;
}

/** A peer's daemon id: its own, or the paired computer whose id its device id starts with (an inbound one may know only that). */
function peerDaemonId(peer: ComputerPeer, servers: readonly PairedHere[]): string {
  if (peer.daemon_id) return peer.daemon_id.toLowerCase();
  const prefix = peer.device_id?.replace(/^computer-/, "").toLowerCase();
  if (!prefix || prefix.length < 16) return "";
  return servers.find((server) => server.daemonId.toLowerCase().startsWith(prefix))?.daemonId.toLowerCase() ?? "";
}

/**
 * "Who runs Workers here" on the computer `self`: one switch per other computer, by daemon id, never by name. The
 * computers it lists (`/computers`, either way) and the other computers paired with this app, which it may not know
 * yet (a yes introduces them). On is the person's yes there (`allowed`).
 */
export function workerSwitches(peers: readonly ComputerPeer[], servers: readonly PairedHere[], self: string): WorkerSwitch[] {
  const me = self.toLowerCase();
  const rows = new Map<string, WorkerSwitch>();
  for (const peer of peers) {
    const id = peerDaemonId(peer, servers);
    if (!id || id === me) continue;
    const server = servers.find((s) => s.daemonId.toLowerCase() === id);
    const known = rows.get(id);
    rows.set(id, {
      daemonId: id,
      name: server?.name || known?.name || peer.name,
      allowed: Boolean(known?.allowed || peer.allowed),
      ...(peer.allowed && peer.allowed_by ? { allowedBy: peer.allowed_by, allowedAt: peer.allowed_at } : known?.allowedBy ? { allowedBy: known.allowedBy, allowedAt: known.allowedAt } : {}),
      ...(server ? { serverId: server.id } : {}),
    });
  }
  for (const server of servers) {
    const id = server.daemonId.toLowerCase();
    if (!id || id === me || rows.has(id)) continue;
    rows.set(id, { daemonId: id, name: server.name, allowed: false, serverId: server.id });
  }
  return [...rows.values()].sort((a, b) => a.name.localeCompare(b.name));
}

/** The rows of a computer not ready, in page order: what Settings' row counts and what a line elsewhere names. */
export function offItems(status: AgentUseStatus | null | undefined): PermissionItem[] {
  if (!status) return [];
  if (!status.enabled) return ["agents"];
  const items: PermissionItem[] = [];
  for (const grant of grantViews(status)) if (grant.row !== "allowed" && (grant.id === "screen_recording" || grant.id === "accessibility")) items.push(grant.id);
  if (chromeView(status)?.kind === "action") items.push("chrome");
  return items;
}

/**
 * What the computer page's Needs fixing names: what is off, but not the agents' switch (the person's own) and not a
 * Chrome extension nobody began to add (no problem for someone who never started browser setup).
 */
export function needsFixingItems(status: AgentUseStatus | null | undefined): PermissionItem[] {
  if (!status?.enabled) return [];
  return offItems(status).filter((item) => item !== "chrome" || status.browser.state !== "no_extension" || Boolean(status.browser.error));
}

/** "Screen recording, Accessibility and Chrome": the names of `items`, as one line elsewhere says what is off. */
export function itemNames(items: readonly PermissionItem[]): string {
  const names = items.map((item) => (item === "agents" ? "Agents" : permissionTitle(item)));
  if (names.length <= 1) return names[0] ?? "";
  return `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
}

/** What Settings' Permissions row says of the computer in use: how many are off, or nothing when all are on. */
export function offCount(status: AgentUseStatus | null | undefined): string | undefined {
  const items = offItems(status);
  if (!items.length) return undefined;
  return items[0] === "agents" ? "Off" : `${items.length} off`;
}

/**
 * Whether a jump's row is done, so the page goes back where the person came from: in effect (a grant given but
 * waiting for Mewla to start again is not), the extension on, the switch on.
 */
export function itemDone(item: PermissionItem, read: { status?: AgentUseStatus | null; workers?: readonly WorkerSwitch[]; seeScreen?: boolean }): boolean {
  const status = read.status;
  if (item === "agents") return status?.enabled === true;
  if (item === "screen_recording" || item === "accessibility") {
    const grant = status?.computer?.permissions?.find((one) => one.id === item);
    if (grant) return grant.state === "granted";
    return Boolean(status && status.computer && !(status.computer.state === "permission" && status.computer.permission === item));
  }
  if (item === "chrome") return status?.browser.state === "ready";
  if (item === "see_screen") return read.seeScreen === true;
  if (item.startsWith("computer:")) {
    const id = item.slice("computer:".length).toLowerCase();
    return read.workers?.some((row) => row.daemonId === id && row.allowed) === true;
  }
  // The rest open a page of their own: nothing to wait for here.
  return false;
}
