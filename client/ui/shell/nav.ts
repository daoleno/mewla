import { computed, effect, Keyboard, signal, untracked } from "nsh";
import { createNavStack } from "nsh/base";
import type { TerminalRouteSessionHint } from "../../core/session/sessionRoute";
import type { PageNav } from "../more/routes";
import type { Route } from "./routes";
import { beside, inspector, rightTucked, setPaneHidden } from "./layout";
import { allBeside, besideShows, enlargedBeside, intoBeside, isInspectorPage, openedBeside, opensBeside, samePage, shownRoutes } from "../../core/web/beside";

/**
 * The app's one stack (SPEC §3): home at the bottom, every other page pushed on it. Pages take
 * it as their `nav`; links, notifications and the tray open places through the helpers below,
 * which build the natural stack under the page so Back leads somewhere sensible (§3.8).
 */
export const nav = createNavStack<Route>([{ name: "home" }]);

/** The beside pane's routes (core/web/beside.ts): an empty root, then the previews opened beside Brain. */
export type BesideRoute = Route | { name: "empty" };
const EMPTY: BesideRoute = { name: "empty" };
export const besideNav = createNavStack<BesideRoute>([EMPTY]);

/** Previews stand beside Brain: the split is up, Brain is the page on the stack and a preview is open (shown, or hidden by the person). */
export function besideOpen(): boolean {
  return besideShows(beside(), nav.routes().length, besideNav.routes().length - 1);
}

/** The beside pane shows: previews stand beside Brain and the person has not hidden the right column (core/shell/panes.ts). */
export function besideShown(): boolean {
  return besideOpen() && !rightTucked();
}

/** A preview the person opened shows: a right column they hid comes back with it (never for what happens by itself). */
let restoring = false;
function revealBeside(): void {
  if (!restoring) setPaneHidden("right", false);
}

/** Runs `fn` as a restore (Back, Forward, a reload's URL): what it reopens beside Brain stays as the person left the column. */
export function asRestore(fn: () => void): void {
  restoring = true;
  try {
    fn();
  } finally {
    restoring = false;
  }
}

/** Whether `route`, opened now from Brain or a page beside it, goes in the beside pane (a preview opens the pane). */
function goesBeside(route: Route): boolean {
  return untracked(nav.routes).length === 1 && opensBeside(route, untracked(beside), untracked(inspector));
}

/** Whether the beside page at `index` is the one shown. */
export function isBesideTop(index: number): boolean {
  return besideShown() && index === besideNav.routes().length - 1;
}

/** The beside pane closed (a computer switch: what it held was the old computer's). */
export function closeBeside(): void {
  if (untracked(besideNav.routes).length > 1) besideNav.popToRoot();
}

/** Puts `pages` beside Brain (the split crossed, a URL restored). */
export function setBesidePages(pages: readonly Route[]): void {
  besideNav.setRoutes([EMPTY, ...pages]);
}

/** The pages open beside Brain, without the empty root. */
export function besidePages(): Route[] {
  return besideNav.routes().slice(1) as Route[];
}

/** What shows: Brain and what stands beside it, or the stack (core/web/beside.ts): the URL, the tab and the left pane's selection. */
export const shown = computed(() => shownRoutes(nav.routes(), besidePages(), beside()));

/** Home's tray (SPEC §3.2): home's own overlay. It stays open while a page pushed from it is on the stack. */
export const trayOpen = signal(false);

/** The cat's page on a phone (the computer page, ui/home/CatPanel.tsx): home's own overlay, in from the left where the cat is. */
export const catOpen = signal(false);

/** Whether the page at `index` is the one shown (the top of the stack). */
export function isTop(index: number): boolean {
  return index === nav.routes().length - 1;
}

/** Home is shown: nothing is pushed on it. */
export function homeShown(): boolean {
  return nav.routes().length === 1;
}

/** Replaces everything above home with `routes`. */
export function openPage(...routes: Route[]): void {
  // With the split up, a preview stands beside Brain in place of what stood there; a preview over a preview goes on
  // top of it, so Back returns to the first.
  const opened = routes.filter((route) => route.name !== "home");
  if (allBeside(opened, untracked(beside), untracked(inspector))) {
    if (untracked(nav.routes).length > 1) nav.popToRoot();
    besideNav.setRoutes([EMPTY, ...openedBeside(untracked(besidePages), opened)]);
    revealBeside();
    return;
  }
  // Home stays the page it is (its draft, thread scroll and tray, SPEC §3.8): only what is above it changes.
  nav.setRoutes([untracked(nav.routes)[0] ?? { name: "home" }, ...routes.filter((route) => route.name !== "home")]);
}

/**
 * Mewla for Mac's inspector on the whole window (its expand button, ⌥⌘↩): Brain › what the inspector held, the
 * inspector empty. `inspectorEnlarged` then puts it back (contract, Esc).
 */
export function enlargeInspector(): void {
  const stack = enlargedBeside(untracked(nav.routes), untracked(besidePages));
  if (!stack) return;
  besideNav.popToRoot();
  nav.setRoutes(stack);
}

/** The page on the whole window came from the inspector and can go back there: a Work or a Session over Brain, on a Mac window. */
export const inspectorEnlarged = computed(() => inspector() && nav.routes().length > 1 && nav.routes().slice(1).every((route) => isInspectorPage(route as { name: string })));

/** The whole-window page back into the inspector beside the thread (contract, Esc). */
export function restoreInspector(): void {
  if (!untracked(inspectorEnlarged)) return;
  const moved = intoBeside(untracked(nav.routes), true);
  if (!moved) return;
  nav.setRoutes(moved.main);
  besideNav.setRoutes([EMPTY, ...moved.beside]);
  revealBeside();
}

/** Back to home, the tray closed (a computer switch, "Ask Brain about this", a link to Brain). */
export function goHome(options: { tray?: boolean } = {}): void {
  trayOpen.set(Boolean(options.tray));
  catOpen.set(false);
  nav.popToRoot();
}

/** Pushes a Session of the current computer on whatever is shown. */
export function openSession(workerId: string, hint?: TerminalRouteSessionHint): void {
  push({ name: "session", workerId, hint });
}

/**
 * Pushes a page: on the beside pane while Brain shows and it opens there (a file a chat names, a link inside a
 * preview), else on the one stack. The page already on top is not pushed again.
 */
export function push(route: Route): void {
  if (!goesBeside(route)) return nav.push(route);
  if (!samePage(untracked(besideNav.routes).at(-1), route)) besideNav.push(route);
  revealBeside();
}

/** A Session in place of the Session shown (New session from a Session). */
export function replaceSession(route: Route): void {
  nav.replace(route);
}

/** Brain's own Session on its terminal (Brain's menu › Open terminal). */
export function openBrainTerminal(workerId: string): void {
  push({ name: "session", workerId, brain: true });
}

export function openWorkDetail(workId: string): void {
  push({ name: "workDetail", workId });
}

/** Calendar, and an item (and one of its runs) on it, as a link opens them. */
export function openCalendarItem(id: string, runId?: string): void {
  nav.setRoutes([...untracked(nav.routes), { name: "calendar" }, { name: "item", id }, ...(runId ? [{ name: "run" as const, itemId: id, runId }] : [])]);
}

/** A Trigger's page, over the Triggers page of the Calendar it lives in. */
export function openTrigger(id: string): void {
  nav.setRoutes([...untracked(nav.routes), { name: "calendar" }, { name: "triggers" }, { name: "trigger", id }]);
}

/** How the computer page's children push their next page and leave. */
export const pageNav: PageNav = {
  push: (route) => nav.push(route),
  pop: () => nav.pop(),
  routes: () => nav.routes(),
  openWork: (workId) => openWorkDetail(workId),
};

// Leaving a page (Back, a pop) takes its field's keyboard down with it; a page pushed on top
// may focus its own field, so only its page's composer lets go then (Composer's `active`).
let depth = untracked(() => nav.routes().length);
effect(() => {
  const now = nav.routes().length;
  if (now < depth) Keyboard.dismiss();
  depth = now;
});
