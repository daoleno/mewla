import { platform, lifecycle } from "nsh";

/**
 * Whether the app is in front, for what streams or polls while it is (reactive).
 * A phone leaves when another app or the system covers it. A window on a computer
 * (a browser page, the Mac app) stays in front while another window has the focus:
 * it is still on screen. Only a hidden or minimized window, or another tab, hides it.
 */
export function inFront(): boolean {
  const state = lifecycle();
  return platform.os === "ios" || platform.os === "android" ? state === "active" : state !== "background";
}
