import { getOrCreateLocalDeviceIdentity } from "../auth";
import { answerIsTheComputers, newChallenge, PROBE_CHALLENGE_PURPOSE } from "../daemonProof";
import { bodyPurpose, sha256Hex, signedFetch, signedJSON } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";
import type { ComputerGrant } from "./macGrants";
import type { SessionActor } from "./sessionActor";

/** One computer as Settings shows it: whether it answers, what agents may use there, its Mewla. */

export type AgentUseFix = "install_extension" | "open_extension" | "retry" | "open_settings";

/** What agents can use on one computer, as that computer reports it. */
export interface AgentUseStatus {
  /** The one switch: agents can use this computer. On by default. */
  enabled: boolean;
  browser: {
    state: "ready" | "off" | "no_chrome" | "no_extension" | "no_key" | "no_node" | "no_desktop" | "preparing" | "failed";
    /** One line to show as is. */
    summary: string;
    fix?: AgentUseFix;
    profile?: string;
    key_pasted?: boolean;
    /** Why the last Add extension did not finish, in the computer's words; until the next try. */
    error?: string;
  };
  /** The screen, keyboard and pointer; reported by computers with Screen. */
  computer?: {
    state: "ready" | "off" | "unsupported" | "screen_off" | "permission" | "locked" | "unavailable";
    summary: string;
    fix?: "open_settings";
    permission?: string;
    active?: { worker: string; name?: string; since: string };
    agents?: { worker: string; name?: string; since: string }[];
    /** Each operating-system grant the screen needs (a Mac's), read afresh. */
    permissions?: ComputerGrant[];
    /** When the daemon process that answered started: a new value after Restart Mewla is the restart (older: absent). */
    started?: string;
  };
}

export type AgentUseChange =
  | { enabled: boolean }
  | { fix: AgentUseFix }
  /** System Settings on this permission's list: Allow on another computer, and the step a restart that left it waiting offers. */
  | { fix: "open_settings"; permission: string }
  | { key: string }
  | { stop_agent: true }
  /** The person is giving this grant at the Mac now (the panel beside System Settings): Mewla applies it once given. */
  | { follow: string }
  /** Restart Mewla so a given grant takes effect. */
  | { restart: true };

/** What a computer reports about its own Mewla. */
export interface DaemonUpdateStatus {
  version: string;
  /** False for builds that do not update themselves (development builds, betas). */
  supported: boolean;
  latest?: string;
  updating?: boolean;
  /** The newer version downloaded and verified, waiting to install (0.4.88 on). */
  staged?: string;
  /** The download under way (0.4.88 on). */
  progress?: { received: number; total: number };
  /** Why the person's last Update did not take; empty while one is under way (0.4.88 on). */
  install_error?: string;
  /** Why the last update did not take; the previous version kept running. */
  error?: string;
  /** The version `error` is about, and whether it failed to start (never tried again) rather than to install. */
  failed_version?: string;
  failed_to_start?: boolean;
  /** What a downloaded update waits for before it restarts Mewla ("a permission answer"). */
  waiting_for?: string;
  /** When a waiting update installs anyway (RFC 3339). */
  install_by?: string;
  /** The session host's version: it outlives Mewla's updates, so it can be older. */
  host_version?: string;
  /** The terminals must restart to finish updating; they do on their own once that ends nothing. */
  terminals_restart?: boolean;
  /** How many terminals restarting them now would end. */
  live_terminals?: number;
}

export type ComputerCheck = { state: "online"; name?: string } | { state: "unpaired" } | { state: "offline" };

/** The oldest computer this app works with, and SemVer order: one definition, the update's. */
export { MIN_COMPUTER_VERSION } from "../update/version";

export function getAgentUse(server: StoredServer): Promise<AgentUseStatus> {
  return signedJSON<AgentUseStatus>(server, "GET", "/agent-use", "mewla-agent-use:GET:/agent-use");
}

/** Applies one change. The signature covers the body, which may carry a key. */
export function changeAgentUse(server: StoredServer, change: AgentUseChange): Promise<AgentUseStatus> {
  return signedJSON<AgentUseStatus>(server, "POST", "/agent-use", bodyPurpose("mewla-agent-use:POST:/agent-use"), { body: change });
}

/** Watch's switch (Settings › Privacy & access, "Notice what changes in your projects"). */
export interface WatchSwitch {
  enabled: boolean;
}

/** Watch's switch on the computer, or null when it has none to show: a daemon older than /watch, or no Watch there. */
export async function getWatch(server: StoredServer): Promise<WatchSwitch | null> {
  const response = await signedFetch(server, "GET", "/watch", "mewla-watch:GET:/watch");
  if (response.status === 404 || response.status === 503) return null;
  if (!response.ok) throw new Error((await response.text().catch(() => "")).trim() || `${server.name} answered ${response.status}`);
  return (await response.json()) as WatchSwitch;
}

/** Turns Watch on or off. The signature covers the body. */
export function setWatch(server: StoredServer, enabled: boolean): Promise<WatchSwitch> {
  return signedJSON<WatchSwitch>(server, "POST", "/watch", bodyPurpose("mewla-watch:POST:/watch"), { body: { enabled } });
}

/** Screen in Quick Chat on a Mac (Settings › Labs): the switch, and Brain on the person's screen now. */
export interface QuickScreenState {
  enabled: boolean;
  acting?: QuickScreenRun;
}

/**
 * Brain on the person's screen: since when, the person's ask it works on (one line), the steps it took, and what it
 * acts on now (points from the primary display's top left), which the app outlines.
 */
export interface QuickScreenRun {
  since: string;
  task?: string;
  steps?: number;
  target?: { x: number; y: number; width: number; height: number };
}

/** A `quick_screen` push: the state whenever it changes. */
export function decodeQuickScreenPush(frame: Record<string, unknown>): QuickScreenState | null {
  if (frame.type !== "quick_screen" || typeof frame.enabled !== "boolean") return null;
  const acting = frame.acting as Record<string, unknown> | undefined;
  if (!acting || typeof acting.since !== "string") return { enabled: frame.enabled };
  const target = acting.target as Record<string, unknown> | undefined;
  const box = target && ["x", "y", "width", "height"].every((key) => typeof target[key] === "number")
    ? { x: target.x as number, y: target.y as number, width: target.width as number, height: target.height as number }
    : undefined;
  return {
    enabled: frame.enabled,
    acting: {
      since: acting.since,
      ...(typeof acting.task === "string" && acting.task ? { task: acting.task } : {}),
      ...(typeof acting.steps === "number" ? { steps: acting.steps } : {}),
      ...(box ? { target: box } : {}),
    },
  };
}

/** One glance at the person's front window, as files for the next message; `nothing` when only Mewla was in front. */
export interface QuickScreenRead {
  app: string;
  bundle_id?: string;
  window?: string;
  url?: string;
  attachments: { name: string; path: string; content_type?: string }[];
  nothing?: boolean;
}

/** The switch, or null where there is none (not a Mac, or a Mewla older than it). */
export async function getQuickScreen(server: StoredServer): Promise<QuickScreenState | null> {
  const response = await signedFetch(server, "GET", "/quick-screen", "mewla-quick-screen:GET:/quick-screen");
  if (response.status === 404) return null;
  if (!response.ok) throw new Error((await response.text().catch(() => "")).trim() || `${server.name} answered ${response.status}`);
  return (await response.json()) as QuickScreenState;
}

/** Turns Screen in Quick Chat on or off, stops Brain on the screen (the person's Stop), or drops an unsent glance's files. */
export function changeQuickScreen(server: StoredServer, change: { enabled?: boolean; stop?: boolean; drop?: { name: string; path: string }[] }): Promise<QuickScreenState> {
  return signedJSON<QuickScreenState>(server, "POST", "/quick-screen", bodyPurpose("mewla-quick-screen:POST:/quick-screen"), { body: change });
}

/** Reads the window in front of the person once (this Mac's own app only). */
export function readQuickScreen(server: StoredServer): Promise<QuickScreenRead> {
  return signedJSON<QuickScreenRead>(server, "POST", "/quick-screen/read", bodyPurpose("mewla-quick-screen:POST:/quick-screen/read"), { body: {} });
}

/** The computer's version and update, or null when it is too old to report one. */
export async function getDaemonUpdate(server: StoredServer): Promise<DaemonUpdateStatus | null> {
  const response = await signedFetch(server, "GET", "/daemon-update", "mewla-daemon-update:GET:/daemon-update");
  if (response.status === 404 || response.status === 503) return null;
  if (!response.ok) throw new Error((await response.text().catch(() => "")).trim() || `${server.name} answered ${response.status}`);
  return (await response.json()) as DaemonUpdateStatus;
}

/** Updates the computer now: it downloads, verifies, restarts, and keeps the old version if the new one will not start. */
export function installDaemonUpdate(server: StoredServer): Promise<DaemonUpdateStatus> {
  return signedJSON<DaemonUpdateStatus>(server, "POST", "/daemon-update", "mewla-daemon-update:POST:/daemon-update");
}

/** Restarts the computer's terminals now (its session host): every terminal ends, Brain comes back in its conversation. */
export function restartComputerTerminals(server: StoredServer): Promise<DaemonUpdateStatus> {
  return signedJSON<DaemonUpdateStatus>(server, "POST", "/daemon-update/terminals", "mewla-daemon-update:POST:/daemon-update/terminals");
}

/**
 * Whether a computer, current or not, is up and still trusts this phone, and what it
 * calls itself. Something else answering at the address is not this computer.
 */
export async function checkComputer(server: StoredServer): Promise<ComputerCheck> {
  try {
    const challengeHex = newChallenge();
    const response = await signedFetch(server, "GET", "/auth-check", "mewla-probe", { timeoutMs: 8_000, nonceHex: challengeHex, answerProves: true });
    if (response.status === 401) return { state: "unpaired" };
    if (!response.ok) return { state: "offline" };
    const body = (await response.json()) as { name?: unknown; proof?: unknown; assertion_timestamp?: string; assertion_nonce?: string; assertion_signature?: string };
    const genuine = await answerIsTheComputers({
      purpose: PROBE_CHALLENGE_PURPOSE,
      oldPurpose: "mewla-probe",
      challengeHex,
      daemonId: server.daemonId,
      daemonPublicKey: server.daemonPublicKey,
      body,
    });
    if (!genuine) return { state: "offline" };
    const name = typeof body.name === "string" ? body.name.trim() : "";
    return name ? { state: "online", name } : { state: "online" };
  } catch {
    return { state: "offline" };
  }
}

/**
 * Asks the computer to forget this phone before the phone forgets it. Best effort and
 * bounded (3 s): an offline computer never blocks the removal.
 */
export async function revokeThisDevice(server: StoredServer): Promise<boolean> {
  try {
    const identity = await getOrCreateLocalDeviceIdentity();
    return await revokeDevice(server, identity.deviceId);
  } catch {
    return false;
  }
}

/** Asks the computer to forget one of its paired devices (an old pairing of a phone): whether it did. */
export async function revokeDevice(server: StoredServer, deviceId: string): Promise<boolean> {
  const target = await sha256Hex(deviceId);
  const response = await signedFetch(server, "DELETE", "/devices", `mewla-device-admin:revoke:DELETE:/devices:sha256=${target}`, {
    body: { device_id: deviceId },
    timeoutMs: 3_000,
  });
  return response.ok;
}

/** Names a paired phone, browser or app, as the person wants it called: whether the computer did. */
export async function renameDevice(server: StoredServer, deviceId: string, name: string): Promise<boolean> {
  const target = await sha256Hex(`${deviceId.trim()}\u0000${name}`);
  const response = await signedFetch(server, "PUT", "/devices", `mewla-device-admin:rename:PUT:/devices:sha256=${target}`, {
    body: { device_id: deviceId, name },
    timeoutMs: 5_000,
  });
  return response.ok;
}

/**
 * Takes back a revoke the person made a moment ago (Undo): the computer trusts the device again, with its key. It
 * says so only for a short while (two minutes) after the revoke; later it answers no.
 */
export async function restoreDevice(server: StoredServer, deviceId: string): Promise<boolean> {
  const target = await sha256Hex(deviceId.trim());
  const response = await signedFetch(server, "POST", "/devices", `mewla-device-admin:restore:POST:/devices:sha256=${target}`, {
    body: { device_id: deviceId },
    timeoutMs: 5_000,
  });
  return response.ok;
}

/** Clears the record of a device a Session removed ("removed by …") from the computer's list; its audit stays. */
export async function forgetRemovedDevice(server: StoredServer, deviceId: string): Promise<boolean> {
  const target = await sha256Hex(deviceId.trim());
  const response = await signedFetch(server, "DELETE", "/devices", `mewla-device-admin:forget:DELETE:/devices:sha256=${target}`, {
    body: { device_id: deviceId, removed: true },
    timeoutMs: 3_000,
  });
  return response.ok;
}

/** A device paired with a computer, as it lists them (GET /devices): a phone, a browser, this Mac's app, a computer. */
export interface PairedDevice {
  id: string;
  name: string;
  /** "computer" for another computer; empty for an app. */
  kind?: string;
  added_at: string;
  last_seen_at: string;
  app_version?: string;
  /** "android", "ios", "web" or "desktop". */
  app_platform?: string;
  /** Where its build came from: "github", "play", "app-store" or "testflight"; absent for an app that did not say. */
  app_channel?: string;
  /** The Session that paired it; absent when the person did. */
  paired_by?: SessionActor;
  /** Where it paired from: a browser let in by its code or a pairing link (its own word). */
  paired_from?: { ip?: string; via?: string; user_agent?: string; /** "Chrome on macOS", from its User-Agent. */ browser?: string };
}

/** "203.0.113.9 · remote access": where a device paired from, as one line; "" when unknown. */
export function pairedFromWords(device: Pick<PairedDevice, "paired_from">): string {
  return [device.paired_from?.ip, device.paired_from?.via].filter((part) => part && part.trim()).join(" · ");
}

/** A device a Session removed, kept so the list can still say who and when. */
export interface RemovedDevice {
  id: string;
  name: string;
  kind?: string;
  removed_at: string;
  removed_by: SessionActor;
}

/** The devices paired with `server`, and the ones Sessions removed from it. */
export async function listPairedDevices(server: StoredServer): Promise<{ devices: PairedDevice[]; removed: RemovedDevice[] }> {
  const body = await signedJSON<{ devices?: PairedDevice[]; removed?: RemovedDevice[] }>(server, "GET", "/devices", "mewla-device-admin:list:GET:/devices");
  return { devices: Array.isArray(body.devices) ? body.devices : [], removed: Array.isArray(body.removed) ? body.removed : [] };
}
