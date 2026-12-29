import { effect, lifecycle, platform, untracked } from "nsh";
import { connection, current, currentTransport } from "./session";

/**
 * Tells the current computer that the person is there, by what only a person does: a touch, or the app opened on a
 * phone. What it makes for them by itself (the Feed's rounds) rests until then. A connection, or an app that runs or
 * was started again by its own update, says nothing, so none of those is told.
 */
const EVERY_MS = 60_000;
/** A touch with no connection is told once there is one, unless they are long gone by then. */
const STILL_MS = 10 * 60_000;

const told = new Map<string, number>();
let touched = 0;

export function personHere(): void {
  touched = Date.now();
  tell();
}

function tell(): void {
  const server = untracked(current);
  const transport = currentTransport();
  if (!server || transport?.state !== "connected") return;
  const now = Date.now();
  if (now - touched > STILL_MS || touched <= (told.get(server.id) ?? 0) || now - (told.get(server.id) ?? 0) < EVERY_MS) return;
  try {
    transport.send({ type: "person_here" });
    told.set(server.id, now);
  } catch {
    // The next connection says it.
  }
}

export function followPerson(): void {
  const phone = platform.os === "ios" || platform.os === "android";
  effect(() => {
    if (phone && lifecycle() === "active") personHere();
  });
  effect(() => {
    if (connection() === "connected") tell();
  });
}
