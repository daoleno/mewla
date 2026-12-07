import { host, openUrl, platform, signal } from "nsh";
import { MOVED_URL, newAppUrl, parseMovedFlags } from "../../core/update/moved";
import type { UpdateHostInfo } from "../../core/update/appUpdate";

/**
 * The old app's pointer to the new one (core/update/moved.ts): where this phone's new app is, once it is real, and null
 * everywhere else (the new app itself, Mac, the web, a build that cannot say what it is).
 */
export const newAppLink = signal<string | null>(null);

export interface MovedDeps {
  info(): Promise<UpdateHostInfo | null>;
  fetchText(url: string): Promise<string>;
}

const hostedDeps = (): MovedDeps => ({
  info: async () => (host.available() ? await host.call<UpdateHostInfo>("update.info") : null),
  fetchText: async (url) => {
    const response = await fetch(url, { headers: { Accept: "application/json" } });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    return response.text();
  },
});

/** Once at start: learns whether this is the old app, then whether its new app is real. A failure is nothing yet. */
export async function checkMoved(os: string = platform.os, deps: MovedDeps = hostedDeps()): Promise<void> {
  if (os !== "android" && os !== "ios") return;
  try {
    const info = await deps.info().catch(() => null);
    if (!info) return;
    newAppLink.set(newAppUrl(os, info, parseMovedFlags(await deps.fetchText(MOVED_URL))));
  } catch {
    newAppLink.set(null);
  }
}

export async function openNewApp(): Promise<void> {
  const url = newAppLink();
  if (url) await openUrl(url);
}
