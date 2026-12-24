import type { GoogleBrowser } from "../../../core/extensions/googleSignIn";
import { isThisMac } from "../../mac/local";
import { cleanup, effect, host, openUrl, platform as nshPlatform, signal, untracked } from "nsh";
import { ConnectionsFlow, initialFlowState, type FlowState, type WebDeps, type WebReturn } from "../../../core/extensions/connectionsFlow";
import type { ConnectionResponse } from "../../../core/extensions/connections";
import { isPluginReturnUrl, retainPluginReturn } from "../../../core/extensions/pluginOnboarding";
import { requestConnections } from "../../../core/extensions/requests";
import { platform } from "../../../core/platform";
import { servers } from "../../session";
import { daemon, daemonState } from "../daemon";
import { inFront } from "../../kit/inFront";
import { writeClipboard } from "../../kit/clipboard";
import { holdingApp } from "../../shell/held";

/**
 * The Plugins of the current computer: one connect flow per computer, made when
 * it becomes current and dropped when another does. A sign-in's return link
 * (`mewla://plugins?state=…`) reaches the flow it belongs to; one for a computer
 * that is not current is kept for it, and Extensions says so.
 */

export const flowState = signal<FlowState>(initialFlowState());
/** The computer a return was kept for while another one was current. */
export const deferredFor = signal<string | null>(null);
let deferredId: string | null = null;

let flow: ConnectionsFlow | null = null;
/** A return link that came before the computer it belongs to was ready (a cold start). */
let earlyReturn: string | null = null;
let restoring = false;

export function plugins(): ConnectionsFlow | null {
  return flow;
}

/**
 * How a sign-in's return opens Extensions (More, then Extensions), so the card
 * that finishes it is on screen. The app's shell sets it.
 */
let openExtensions: (() => void) | null = null;
/** A return that came before the shell was there to open Extensions (a cold start). */
let openPending = false;
export function setOpenExtensions(open: (() => void) | null): void {
  openExtensions = open;
  if (open && openPending) {
    openPending = false;
    open();
  }
}

function showExtensions(): void {
  if (openExtensions) openExtensions();
  else openPending = true;
}

/**
 * A Chat notice's Sign in: Extensions opens, where the sign-in card is, and the account's own sign-in starts
 * (an AWS Identity Center device code, a service's sign-in page). False when the current computer has no such account.
 */
export async function signInFromChat(accountId: string): Promise<boolean> {
  const current = flow;
  if (!current) return false;
  showExtensions();
  return current.signInAgain(accountId);
}

/** A socket is offline for a moment on every start; only an offline that lasts means the computer can't be reached. */
const OFFLINE_SETTLE_MS = 1_500;
export const offlineSettled = signal(false);
let settledFor: string | null = null;
effect(() => {
  const state = daemonState();
  const id = daemon()?.server.id ?? null;
  // Another computer starts over.
  if (id !== settledFor) {
    settledFor = id;
    untracked(() => offlineSettled.set(false));
  }
  if (state === "connected") {
    untracked(() => offlineSettled.set(false));
    return;
  }
  // Once out of reach, it stays so through the retries until it connects; still connecting is not offline yet.
  if (untracked(offlineSettled) || state === "connecting") return;
  const timer = setTimeout(() => offlineSettled.set(true), OFFLINE_SETTLE_MS);
  cleanup(() => clearTimeout(timer));
});

// The computer a kept return belongs to is current now: it finishes there, so the notice goes.
effect(() => {
  const id = daemon()?.server.id ?? null;
  untracked(() => {
    if (deferredId && deferredId === id) {
      deferredId = null;
      deferredFor.set(null);
    }
  });
});

/**
 * In a browser (the web host, web/host.js): the page's origin for `web_origin`,
 * a sign-in that takes this tab (`links.openHere`), and how the last one came
 * back (`links.pluginReturn`, read once as the page loads). The apps have none.
 */
const browser = nshPlatform.os === "web" && host.available();
const web: WebDeps | undefined = nshPlatform.os === "web"
  ? {
      origin: () => platform().pageOrigin?.() ?? null,
      openHere: async (url) => void (await host.call("links.openHere", { url })),
    }
  : undefined;
const webReturn: Promise<WebReturn | null> = browser
  ? host.call("links.pluginReturn").then(
      (value) => (value && typeof value === "object" ? (value as WebReturn) : null),
      () => null,
    )
  : Promise.resolve(null);
// A sign-in that came back to this page opens Extensions, where its card is.
void webReturn.then((returned) => {
  if (returned) showExtensions();
});

export const phoneGoogle: GoogleBrowser = {
  // The person is in the browser until it answers: the app waits for them as it is.
  open: (session) => holdingApp(host.call("app.googleSignIn", session, { timeout: 610_000 })) as Promise<string | null>,
  stop: (id) => void host.call("app.googleStop", { id }).catch(() => {}),
};

const secure = {
  get: (key: string) => platform().secure.getItem(key),
  set: (key: string, value: string) => platform().secure.setItem(key, value),
  remove: (key: string) => platform().secure.removeItem(key),
};

effect(() => {
  const current = daemon();
  untracked(() => {
    flow?.dispose();
    flow = null;
    flowState.set(initialFlowState());
    if (!current) return;
    const next = new ConnectionsFlow({
      serverId: current.server.id,
      google: (nshPlatform.os === "android" || nshPlatform.os === "ios") && (host.params as { googleLoopback?: boolean })?.googleLoopback
        ? phoneGoogle
        : isThisMac(current.server) || (current.server.transportKind !== "link" && /^wss?:\/\/(?:127\.0\.0\.1|localhost|\[::1\])[:/]/.test(current.server.url))
          ? "local" : undefined,
      request: (request) => requestConnections(current, request),
      store: secure,
      // A new tab the browser blocked (it came seconds after the tap) is said by `opened`: the card then leads with Open,
      // a tap the browser lets through.
      openUrl: (url) => openUrl(url).then((result) => result.opened),
      copy: (text) => writeClipboard(text),
      now: () => Date.now(),
      every: (ms, run) => {
        const timer = setInterval(run, ms);
        return () => clearInterval(timer);
      },
      active: inFront,
      web,
    });
    flow = next;
    next.onChange((state) => flowState.set(state));
    const stop = current.on("connections_changed", (frame) => {
      const connections = frame.connections as ConnectionResponse | undefined;
      if (connections && typeof connections === "object") next.apply(connections);
    });
    const stopState = current.onState((state) => {
      if (state === "connected") {
        void next.list();
        void next.check();
      }
    });
    const dispose = next.dispose.bind(next);
    next.dispose = () => {
      stop();
      stopState();
      dispose();
    };
    if (current.state === "connected") void next.list();
    restoring = true;
    // A callback can arrive while secure storage is still loading the matching flow.
    const restored = browser
      ? webReturn.then((returned) => flow === next ? next.restore(null, takeWebReturn(returned)) : undefined)
      : next.restore();
    void restored.then(() => {
      if (flow !== next) return;
      restoring = false;
      const url = earlyReturn;
      earlyReturn = null;
      if (url) deliverPluginReturn(url);
    });
  });
});

/** The page's return belongs to the first flow made after the page loaded: once. */
let webReturnTaken = false;
function takeWebReturn(returned: WebReturn | null): WebReturn | null {
  if (webReturnTaken) return null;
  webReturnTaken = true;
  return returned;
}

// Back in front: a sign-in left waiting may have finished in the browser (in a browser, back from another tab).
effect(() => {
  if (inFront()) untracked(() => void flow?.check());
});

/** Consumes a native browser return from the phone host or the Mac's URL scheme. */
export function openPluginReturn(url: string): boolean {
  if (!isPluginReturnUrl(url) && url !== "mewla://plugins") return false;
  showExtensions();
  deliverPluginReturn(url);
  return true;
}

function deliverPluginReturn(url: string): void {
  if (flow?.handleLink(url)) return;
  if (!flow || restoring) {
    earlyReturn = url;
    return;
  }
  // Not this computer's sign-in: keep it for the computer it belongs to.
  const others = servers().map((server) => server.id).filter((id) => id !== daemon()?.server.id);
  void retainPluginReturn(others, url, { getItemAsync: secure.get, setItemAsync: secure.set }).then((serverId) => {
    if (!serverId || serverId === daemon()?.server.id) return;
    deferredId = serverId;
    deferredFor.set(servers().find((server) => server.id === serverId)?.name ?? "another computer");
  });
}

/** Whether the list is still on its way (the computer has not answered it yet, and may still). */
export function catalogLoading(): boolean {
  const state = flowState();
  return !state.catalog.length && (state.running === "list" || (!state.loaded && !offlineSettled()));
}

/** Why there is no list: the computer's refusal, or a computer that stayed out of reach. */
export function catalogProblem(): string {
  const state = flowState();
  if (state.catalog.length) return "";
  return state.error || (!state.loaded && offlineSettled() ? "Can't reach your computer." : "");
}
