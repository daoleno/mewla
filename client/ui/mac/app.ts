import { host, platform } from "nsh";

/**
 * Mewla for Mac is this computer's Mewla: its host runs the daemon (client/macos), and the app is that daemon's
 * own client, paired with it without a step the person sees.
 */
export const isMacApp = (): boolean => platform.os === "macos" && host.available();

/**
 * A Mac app that is not the release: Mewla Dev, or a proof build. It is a test copy beside the person's own Mewla,
 * with its own state and no real Brain, and its window says so (`DevBadge`).
 */
export const isDevMacApp = (): boolean => isMacApp() && !(host.params as { release?: boolean } | undefined)?.release;
