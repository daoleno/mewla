import { appUpdatePending, type AppUpdateState } from "./appUpdate";

/**
 * The phone's hint that this app has an update (owner, 2026-11-14, again 2026-12-01: 「头像上提示点击引导去更新」): an
 * ink dot on home's cat while a newer release of this app has not been looked at yet; a tap on the cat then opens
 * Settings, whose first row is the update with its Update button. Red stays "your move": the red dot
 * (`catNeedsYouOf`) wins over this one, and the cat opens the computer page for it.
 *
 * The cat's dot goes once the person has seen that row, not only once it is installed: home stays calm for someone
 * who chose to wait, and the next version lights it again. The computer page's Settings row keeps its dot until the
 * update is in, so it is still found. Mewla for Mac has its Update button instead, and no dot.
 */

/** What the person has seen: this app's update mark. */
export interface SeenUpdates {
  app?: string;
  /** The old app's move card (core/update/moved.ts): "seen" once Settings showed it (the dot goes), "done" once its button was pressed (the card goes). */
  moved?: "seen" | "done";
}

/** Which waiting update of this app it is (TestFlight: version and build); null while none waits. */
export function appUpdateMark(state: AppUpdateState): string | null {
  if (state.kind === "testflightAvailable") return `${state.update.version}+${state.update.buildNumber}`;
  return "update" in state && appUpdatePending(state) ? state.update.version : null;
}

/** Whether home's cat carries the ink dot: an update of this app waits that the person has not seen. */
export function catUpdateHintOf(input: { app: string | null; /** The move card shows and has not been seen. */ moved?: boolean; /** Null until it has been read, so the dot never flashes at launch. */ seen: SeenUpdates | null }): boolean {
  return Boolean(input.seen && ((input.app && input.seen.app !== input.app) || (input.moved && !input.seen.moved)));
}

/** What is stored, read leniently: anything of the wrong shape reads as nothing seen. */
export function parseSeenUpdates(raw: string | null): SeenUpdates {
  if (!raw) return {};
  try {
    const value = JSON.parse(raw) as unknown;
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    const { app, moved } = value as Record<string, unknown>;
    return { ...(typeof app === "string" ? { app } : {}), ...(moved === "seen" || moved === "done" ? { moved } : {}) };
  } catch {
    return {};
  }
}
