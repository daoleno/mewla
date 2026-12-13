import { host, untracked } from "nsh";
import { GuideTurns, guideAnswer, guideDone, guidedHere, type GuideAnswer } from "../../core/mac/permissionGuide";
import { changeAgentUse, getAgentUse, type AgentUseStatus } from "../../core/settings/computer";
import { grantOf } from "../../core/settings/macGrants";
import type { StoredServer } from "../../core/storedServerContract";
import { current } from "../session";
import { isThisMac } from "./local";

/**
 * Whether a permission's Allow or Fix goes to this Mac's host (client/macos permissions.rs): Screen Recording and
 * Accessibility of this Mac's own daemon, in Mewla for Mac. Elsewhere (another computer, a phone) the daemon there asks.
 */
export function guidesHere(server: StoredServer | null | undefined, permission: string | undefined): permission is "screen_recording" | "accessibility" {
  return Boolean(server && isThisMac(server) && guidedHere(permission));
}

const turns = new GuideTurns();
let watching: ReturnType<typeof setInterval> | null = null;

/**
 * Every Allow and Fix for a permission on this Mac (the computer page, Settings › Computer, Screen, Brain's card,
 * Privacy & access, Labs): the host decides (macOS's own request where Mewla is not in the list yet, else System
 * Settings on the list with the panel beside it) and answers where that left the person; the daemon is told to follow
 * the grant, which it applies by itself (a restart in place where macOS needs one). Opening System Settings is not
 * the grant: `onGiven` runs once the daemon reads it in effect, for the caller to carry on (read again, connect).
 * A failure throws, for the caller to say and offer again.
 */
export async function guidePermission(
  server: StoredServer,
  permission: "screen_recording" | "accessibility",
  onGiven?: (status: AgentUseStatus) => void,
): Promise<{ answer: GuideAnswer | null; status: AgentUseStatus }> {
  const turn = turns.start(server.id);
  const answer = guideAnswer(await host.call("app.permissionGuide", { permission }));
  const status = await changeAgentUse(server, { follow: permission });
  if (turns.current(turn, untracked(current)?.id)) watchUntilGiven(server, permission, turn, onGiven);
  return { answer, status };
}

/**
 * Until the daemon reads the grant as given (a fresh process's answer, never a kept one), up to 15 minutes: then the
 * panel closes, and `onGiven`. A later guide or a switch to another computer ends it (the panel closes with the switch).
 */
function watchUntilGiven(server: StoredServer, permission: string, turn: number, onGiven?: (status: AgentUseStatus) => void): void {
  if (watching) clearInterval(watching);
  const until = Date.now() + 15 * 60_000;
  const stop = () => {
    clearInterval(timer);
    if (watching === timer) watching = null;
    turns.end(turn);
  };
  const timer = setInterval(() => {
    if (Date.now() > until) return stop();
    if (!turns.current(turn, untracked(current)?.id)) {
      // Another computer now: its grants are not this Mac's, and this Mac's panel goes.
      if (untracked(current)?.id !== server.id) void host.call("app.permissionGuide", {}).catch(() => {});
      return stop();
    }
    void getAgentUse(server).then((status) => {
      if (!turns.current(turn, untracked(current)?.id) || !guideDone(grantOf(status.computer?.permissions, permission)?.state)) return;
      stop();
      void host.call("app.permissionGuide", { given: permission }).catch(() => {});
      onGiven?.(status);
    }).catch(() => {});
  }, 1_500);
  watching = timer;
}
