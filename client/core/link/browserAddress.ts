import { newChallenge } from "../daemonProof";
import { platform } from "../platform";
import type { StoredServer } from "../storedServerContract";
import { verifyHealthChallenge } from "./directAddresses";
import { verifiedRouteAddresses } from "./routeUpgrade";

/**
 * Where a phone's own browser reaches a computer, for a page handed to it (core/files/sessionPage.ts). Never the
 * app's tunnel: that is a loopback port of this app, which answers only while the app is in front (Android takes a
 * background app's network after some seconds, iOS stops the app), so a reload a minute later fails. A computer
 * signed in to remote access has a name of its own with a certificate every browser takes, its key on the computer
 * (docs/internal/mewla-relay.md), and answers there whatever the app does.
 */
const CHECK_MS = 5_000;

export const NO_BROWSER_ADDRESS_MESSAGE =
  "Your phone's browser could not reach this computer. Try again. If it never opens, run mewla login on the computer to give it a web address.";

/** The addresses each computer named on Mewla Relay this run, under its own signature (`link_route`). */
const named = new Map<string, string[]>();

/** Keeps the hosted addresses in a `link_route`: a computer paired at a plain address has them too. */
export function noteRouteAddresses(server: StoredServer, frame: Record<string, unknown>): void {
  const urls = verifiedRouteAddresses(server, frame);
  if (urls.length) named.set(server.id, urls);
}

/**
 * The origin to open in the phone's browser. An https address of the computer that answers with a certificate the
 * phone itself trusts and proves it is this computer (each relay's name is tried: the certificate is for one of
 * them), else the plain address it was paired at (home network, Tailscale) where it takes plain HTTP. Rejects with what to do when there is none.
 */
export async function browserOrigin(server: StoredServer): Promise<string> {
  const link = server.transportKind === "link";
  const own = httpOrigin(server.url);
  // The app is on this very address, by the phone's own trust.
  if (!link && own?.startsWith("https://")) return own;
  const hosted = [...(named.get(server.id) ?? []), ...(server.transportCandidates ?? []).filter((candidate) => candidate.kind === "link").map((candidate) => candidate.url), ...(link ? [server.url] : [])];
  const origins = [...new Set(hosted.map(httpOrigin))].filter((origin): origin is string => !!origin?.startsWith("https://"));
  const answered = await firstAnswering(server, origins);
  if (answered) return answered;
  if (!link && own && (await servesPlain(server, own))) return own;
  throw new Error(NO_BROWSER_ADDRESS_MESSAGE);
}

/** `https://host[:port]` or `http://…` of a stored address. */
function httpOrigin(url: string): string | null {
  try {
    const parsed = new URL(url);
    if (parsed.protocol === "ws:") parsed.protocol = "http:";
    if (parsed.protocol === "wss:") parsed.protocol = "https:";
    return parsed.protocol === "http:" || parsed.protocol === "https:" ? parsed.origin : null;
  } catch {
    return null;
  }
}

async function firstAnswering(server: StoredServer, origins: string[]): Promise<string | null> {
  if (origins.length === 0) return null;
  const abort = new AbortController();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<null>((resolve) => (timer = setTimeout(() => resolve(null), CHECK_MS)));
  try {
    return await Promise.race([late, Promise.any(origins.map((origin) => answers(server, origin, abort.signal))).catch(() => null)]);
  } finally {
    clearTimeout(timer);
    abort.abort();
  }
}

/**
 * Whether a browser is answered at a plain address the app reaches encrypted: a computer started without `--lan` takes
 * TLS alone there, and refuses a plain request with an answer that is not its own. No answer decides nothing (iOS may
 * refuse the app a plain request a browser may make): the browser then tries.
 */
async function servesPlain(server: StoredServer, origin: string): Promise<boolean> {
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), CHECK_MS);
  try {
    return await signedHealth(server, origin, abort.signal);
  } catch {
    return true;
  } finally {
    clearTimeout(timer);
  }
}

/** Resolves with `origin` once this computer answered there, by the phone's own certificate trust; rejects otherwise. */
async function answers(server: StoredServer, origin: string, signal: AbortSignal): Promise<string> {
  if (await signedHealth(server, origin, signal)) return origin;
  throw new Error(`${origin} is not this computer.`);
}

async function signedHealth(server: StoredServer, origin: string, signal: AbortSignal): Promise<boolean> {
  const challengeHex = newChallenge();
  const response = await platform().fetch(`${origin}/health?challenge=${challengeHex}`, { method: "GET", headers: { Accept: "application/json" }, signal });
  return response.ok && (await verifyHealthChallenge({ challengeHex, daemonId: server.daemonId, daemonPublicKey: server.daemonPublicKey, payload: await response.json() }));
}

/** Forgets what was heard (tests). */
export function resetBrowserAddressesForTests(): void {
  named.clear();
}
