import { platform, signal } from "nsh";

/**
 * True while the app shows nothing, right before its code starts again in place (update/packageUpdate.ts). NSH on
 * Android (0.11) keeps what the old code's views were bound to by their ids, and the new code counts its ids from the
 * start again: a reply stood turned by the angle a spinner of the same id had stopped at (owner 12-25), and a view could
 * as well be faded or out of place. A view taken down leaves nothing, so all of them go first. Delete this file and its
 * two uses once Mewla is on an NSH whose Android forgets them itself (longbridge/nsh#8009).
 */
export const cleared = signal(false);

/** Long enough for the views' removal to reach the host before the call that follows. */
const REMOVED_MS = 50;

/** Takes the whole app off the screen for `restart`; it comes back when the host refuses. */
export async function withNothingShown(restart: () => Promise<unknown>): Promise<void> {
  if (platform.os !== "android") return void (await restart());
  cleared.set(true);
  try {
    await new Promise((resolve) => setTimeout(resolve, REMOVED_MS));
    await restart();
  } catch (error) {
    cleared.set(false);
    throw error;
  }
}
