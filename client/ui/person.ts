import { effect, lifecycle, platform, untracked, type MouseEvent } from "nsh";
import { connection, current, currentTransport } from "./session";

/**
 * Tells the current computer that the person is there, by what only a person does: the app opened on a phone, a browser's
 * page come back to, the mouse moved over the app, the Feed or the quick chat opened. What it makes for them by itself (the
 * Feed's rounds) rests until then. A connection, or an app that runs or was started again by its own update, says nothing,
 * so none of those is told.
 *
 * No view listens for touches here: one that does takes the long press from the text under it, and with it the selection.
 */
const EVERY_MS = 60_000;
/** What they did with no connection is told once there is one, unless they are long gone by then. */
const STILL_MS = 10 * 60_000;
const phone = platform.os === "ios" || platform.os === "android";

const told = new Map<string, number>();
let did = 0;

export function personHere(): void {
  did = Date.now();
  tell();
}

function tell(): void {
  const server = untracked(current);
  const transport = currentTransport();
  if (!server || transport?.state !== "connected") return;
  const now = Date.now();
  const last = told.get(server.id) ?? 0;
  if (now - did > STILL_MS || did <= last || now - last < EVERY_MS) return;
  try {
    transport.send({ type: "person_here" });
    told.set(server.id, now);
  } catch {
    // The next connection says it.
  }
}

let mouse: { x: number; y: number } | null = null;
/** The app's own root hears it. A mouse that only lies where the window opened, or a key held, moves nothing. */
export const mouseMoved = phone ? undefined : ({ position }: MouseEvent): void => {
  const moved = mouse && Math.abs(position.x - mouse.x) + Math.abs(position.y - mouse.y) > 2;
  if (moved || !mouse) mouse = { x: position.x, y: position.y };
  if (moved) personHere();
};

export function followPerson(): void {
  let away = phone;
  effect(() => {
    const state = lifecycle();
    if (state === "active" && away && (phone || platform.os === "web")) personHere();
    away = phone || (state === "background") || (away && state !== "active");
  });
  effect(() => {
    if (connection() === "connected") tell();
  });
}

/** Whether they are looking: the app is in front on a phone, or they moved the mouse over it lately. */
export const personLooks = (): boolean => (phone ? untracked(lifecycle) === "active" : Date.now() - did < LOOKS_MS);
const LOOKS_MS = 2 * 60_000;
