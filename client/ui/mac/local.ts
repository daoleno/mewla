import { host, signal, untracked } from "nsh";
import { titleBar, Window, windowState, type TitleBarOptions } from "nsh/desktop";
import { NOT_RUNNING, ownEntryPlan } from "../../core/mac/thisMac";
import { PairingUnreachableError } from "../../core/pairing";
import { pairWith, readPairingLink } from "../../core/pairFlow";
import { platform } from "../../core/platform";
import { getServers, removeServer, saveServer } from "../../core/servers";
import type { StoredServer } from "../../core/storedServerContract";
import { checkComputer } from "../../core/settings/computer";
import { addPairedServer, current, servers, switchTo } from "../session";
import { isMacApp } from "./app";
import { lightsInset, STRIP } from "../../core/mac/strip";
import { windowZoom } from "./zoom";

export { isMacApp };

/**
 * The window's frame (DESIGN-MAC.md §2.3, client/DESIGN.md "The strip"): full-size content without a title bar, the
 * traffic lights in the strip's top left, as far from the window's top as from its side (core/mac/strip.ts); the panes'
 * headers share the strip's height.
 */
export function macTitleBar(): TitleBarOptions {
  const inset = lightsInset(windowZoom());
  return { style: "hidden", height: STRIP.height, controlsOffset: { x: inset, y: inset } };
}

/** The window, shown again after ⌘W hid it, in front. */
export function showMainWindow(): void {
  const main = Window.get("main");
  main?.show();
  main?.focus();
}

/**
 * The traffic lights' row at the top of the left pane: the hidden title bar's height; 0 in full screen and off the Mac.
 * Full screen is the window's mode, not the bar's height: on a display whose menu bar stays above the window (a
 * MacBook's notch) NSH keeps reporting the app's 46 pt bar in full screen (nsh-platform-macos `title_bar_area`), its
 * buttons' width only while AppKit reveals them. There the window has no row of its own for them: the reveal is
 * passing, as AppKit's bar sliding over the app elsewhere, and nothing reflows with it.
 */
export const macLightsRow = (): number => (isMacApp() && windowState()?.mode !== "fullScreen" ? titleBar().height : 0);

/** `mewla pair -json` of the app's own daemon, as the host's `app.pairing` gives it. */
export type DaemonPairing = {
  mac_lan?: boolean;
  expires_at: string;
  daemon_id: string;
  daemon_public_key: string;
  phone_address?: string;
  phone_link?: string;
  /** The phone link goes through Mewla Relay: a phone on any network reaches this Mac with it. */
  phone_relay?: boolean;
  phone_qr?: { size: number; rows: string[] };
  wifi_address?: string;
  wifi_link?: string;
  wifi_qr?: { size: number; rows: string[] };
  local_link?: string;
  /** Why launchd will not start this Mac's daemon, when the app found it cannot (client/macos agent.rs). */
  launch_problem?: string;
};

/** A fresh one-time pairing of this computer's daemon (15 minutes): the phone QR and the app's own link. */
export async function daemonPairing(): Promise<DaemonPairing> {
  return (await host.call("app.pairing", {}, { timeout: 120_000 })) as DaemonPairing;
}

/**
 * Hands a link to the Mac's share menu (AppKit's `NSSharingServicePicker`, client/macos `app.share`): AirDrop,
 * Messages, Mail. The host answers once the menu is scheduled; what the user picks is not reported.
 */
export async function shareLink(url: string): Promise<void> {
  await host.call("app.share", { url });
}

export async function setMacLAN(enabled: boolean): Promise<void> {
  await host.call("app.setLAN", { enabled }, { timeout: 100_000 });
}

/** Why the app could not join its own daemon, in one plain line; empty while it starts or once it has. */
export const localProblem = signal("");

/** This Mac's daemon's public key: kept across launches, so this Mac's entry is known before its daemon answers. */
const LOCAL_KEY = "mewla:v1:mac_local_daemon_key";
const localDaemonKey = signal("");

/**
 * The person chose This Mac in the computers list before it has an entry: the window shows it starting, or why not,
 * with Try Again, until the join makes it the computer (or they go back).
 */
export const thisMacChosen = signal(false);

/** This Mac's name before its entry exists: the Mac's own (System Settings › Sharing). */
export function thisMacName(): string {
  return (host.params as { computerName?: string }).computerName || "This Mac";
}

/** Whether `server` is this Mac's own daemon (This Mac's page, DESIGN-MAC.md §2.4). */
export function isThisMac(server: { daemonPublicKey: string } | null | undefined): boolean {
  return Boolean(server && isMacApp() && localDaemonKey() && sameKey(server.daemonPublicKey, localDaemonKey()));
}

/** This Mac's own entry (its daemon), whichever computer is current. */
export function thisMacServer(): StoredServer | null {
  return servers().find((server) => isThisMac(server)) ?? null;
}

const sameKey = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase();

let retry: ReturnType<typeof setTimeout> | null = null;

/**
 * This Mac is the app's computer, always (owner 11-23): one entry for its daemon, at its own loopback address, with no
 * pairing step and no confirmation. A missing entry is paired again; an old one stored by the hosted name or Mewla
 * Relay moves to loopback in place (same id: its Sessions and name stay); a second one goes; a daemon that no longer
 * knows this app is paired again. Until the daemon answers, why not is said, and the app asks again every 20 s.
 */
let joining: Promise<void> | null = null;

export function joinLocalDaemon(): Promise<void> {
  joining ??= join().finally(() => (joining = null));
  return joining;
}

async function join(): Promise<void> {
  if (retry) clearTimeout(retry);
  retry = null;
  if (!untracked(localDaemonKey)) {
    const known = await platform().storage.getItem(LOCAL_KEY).catch(() => null);
    if (known && !untracked(localDaemonKey)) localDaemonKey.set(known);
  }
  let refused = "";
  try {
    const pairing = await daemonPairing();
    refused = pairing.launch_problem ?? "";
    localDaemonKey.set(pairing.daemon_public_key);
    void platform().storage.setItem(LOCAL_KEY, pairing.daemon_public_key).catch(() => {});
    const payload = pairing.local_link ? readPairingLink(pairing.local_link) : null;
    const plan = payload
      ? ownEntryPlan(untracked(servers), pairing.daemon_public_key, payload.url, untracked(current)?.id ?? null)
      : { keep: untracked(servers).find((server) => sameKey(server.daemonPublicKey, pairing.daemon_public_key)) ?? null, drop: [], rewrite: false };
    for (const id of plan.drop) await removeServer(id);
    let own = plan.keep;
    if (own && plan.rewrite && payload) {
      own = await saveServer({ id: own.id, name: own.name, url: payload.url, daemonId: own.daemonId, daemonPublicKey: own.daemonPublicKey, transportKind: "manual" });
    }
    if (plan.drop.length || plan.rewrite) servers.set(await getServers());
    // Its daemon's job refused by macOS: said until the join finds it can start (`mewla pair` answers without it).
    localProblem.set(refused);
    if (own) {
      thisMacChosen.set(false);
      // Made current, or connected again where it now is: an entry moved to loopback in place keeps its id, and the
      // connection that was current kept dialing the old address (the 0.4.27 gate: Offline after the update, Try
      // again dialing the hosted name again, Online only on the next launch).
      const now = untracked(current);
      if (now?.id !== own.id || now.url !== own.url || (now.transportKind ?? "manual") !== (own.transportKind ?? "manual")) switchTo(own);
      // A daemon that revoked this app (the entry removed while it answered) is paired again, in place.
      const entry = own;
      if (payload && (await checkComputer(entry)).state === "unpaired") {
        await saveServer({ ...(await pairWith(payload)), id: entry.id, name: entry.name });
        servers.set(await getServers());
        switchTo(untracked(servers).find((server) => server.id === entry.id) ?? null);
      }
      return;
    }
    if (!payload) throw new Error("This Mac's Mewla gave no address.");
    const params = host.params as { computerName?: string };
    await addPairedServer(await pairWith({ ...payload, name: params.computerName || payload.name }));
    thisMacChosen.set(false);
  } catch (error) {
    // Nothing answered at its own loopback address: its Mewla is not running (never the phone's adb-reverse advice),
    // or macOS would not start it, which says why.
    localProblem.set(refused || (error instanceof PairingUnreachableError ? NOT_RUNNING : error instanceof Error ? error.message : String(error)));
    retry = setTimeout(() => void joinLocalDaemon(), 20_000);
  }
}
