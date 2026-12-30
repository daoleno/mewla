/**
 * Where the person was when the app's code started again in place (client/ui/update/packageUpdate.ts): the pages open on
 * the current computer, kept just before and reopened once, right after. Older than `KEPT_PLACE_MS` it is not used: a
 * start the person made themselves opens Brain, as always.
 */
export interface KeptPlace<R = unknown> {
  serverId: string;
  at: number;
  /** The stack, home first, and what stood beside Brain. */
  routes: R[];
  beside: R[];
  tray: boolean;
  cat: boolean;
  /** The earlier Brain thread open for reading (a notification's link), null for the current chat. */
  thread: string | null;
}

export const KEPT_PLACE_KEY = "mewla:v1:kept_place";
/** A restart takes about a second; a slow phone on a cold engine gets the rest. */
export const KEPT_PLACE_MS = 30_000;

/**
 * Pages that show what the computer or the phone keeps, and come back whole by their route: the app may start again
 * under them by itself. The others (a form half filled in, a terminal's or a screen's page, pairing, files, sign-ins)
 * wait for the person's own restart.
 */
const REOPENED: ReadonlySet<string> = new Set([
  "home", "session", "allSessions", "feed", "feedCard", "computer", "peer", "workDetail", "workThing", "workFile", "calendar", "item", "run", "triggers", "trigger", "triggerCheck",
  "settings", "settings-permissions", "settings-agents", "settings-licenses", "settings-license", "stats", "resources",
]);

export function reopensWhole(routes: readonly { name: string }[]): boolean {
  return routes.every((route) => REOPENED.has(route.name));
}

/** What was kept, when it is whole, fresh and this computer's; null for anything else. */
export function readKeptPlace<R extends { name: string }>(raw: string | null, now: number, serverId: string | undefined): KeptPlace<R> | null {
  if (!raw || !serverId) return null;
  try {
    const kept = JSON.parse(raw) as Partial<KeptPlace<R>> | null;
    if (!kept || kept.serverId !== serverId || typeof kept.at !== "number" || now < kept.at || now - kept.at > KEPT_PLACE_MS) return null;
    const pages = (value: unknown): value is R[] => Array.isArray(value) && value.every((route) => typeof (route as R | null)?.name === "string");
    if (!pages(kept.routes) || kept.routes[0]?.name !== "home" || !pages(kept.beside)) return null;
    return { serverId, at: kept.at, routes: kept.routes, beside: kept.beside, tray: kept.tray === true, cat: kept.cat === true, thread: typeof kept.thread === "string" && kept.thread ? kept.thread : null };
  } catch {
    return null;
  }
}
