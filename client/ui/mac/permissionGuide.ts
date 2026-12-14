import { cleanup, host, untracked } from "nsh";
import { GuideTurns, guideAnswer, guidedHere, hostGuide, watchGuide, type GuideAnswer } from "../../core/mac/permissionGuide";
import { changeAgentUse, getAgentUse, type AgentUseStatus } from "../../core/settings/computer";
import { grantOf } from "../../core/settings/macGrants";
import type { StoredServer } from "../../core/storedServerContract";
import { current, switches } from "../session";
import { isThisMac } from "./local";

/**
 * Whether a permission's Allow or Fix goes to this Mac's host (client/macos permissions.rs): Screen Recording and
 * Accessibility of this Mac's own daemon, in Mewla for Mac. Elsewhere (another computer, a phone) the daemon there asks.
 */
export function guidesHere(server: StoredServer | null | undefined, permission: string | undefined): permission is "screen_recording" | "accessibility" {
  return Boolean(server && isThisMac(server) && guidedHere(permission));
}

const turns = new GuideTurns();

/** An entry's guides (a page, a card): once it is gone, nothing a guide of it answers late changes anything. */
export interface GuideScope {
  alive: boolean;
}

/** The calling component's scope: ends with it. Call in a component's body. */
export function useGuideScope(): GuideScope {
  const scope = { alive: true };
  cleanup(() => {
    scope.alive = false;
  });
  return scope;
}

export interface GuideOptions {
  /** The entry the press came from; its guide stops with it. */
  scope?: GuideScope;
  /** The row's line, as what is on screen changes (restart pending, macOS's prompt gone, System Settings closed). */
  onLine?: (line: string) => void;
  /** The grant is in effect (the daemon's reading, never a restart pending): once, for the same press, computer and
   * entry only. */
  onGiven?: (status: AgentUseStatus) => void;
}

/**
 * Every Allow and Fix for a permission on this Mac (the computer page, Settings › Computer, Screen, Brain's card,
 * Privacy & access, Labs): the host decides (macOS's own request where Mewla is not in the list yet, else System
 * Settings on the list with the panel beside it) and answers where that left the person; the daemon is told to follow
 * the grant, which it applies by itself (a restart in place where macOS needs one). Opening System Settings is not
 * the grant: `onGiven` runs once the daemon reads it in effect, for the caller to carry on (read again, connect).
 * `current` is false once another press, another computer or the entry's end superseded this one: the caller then
 * shows nothing of it, and an answer already stale when the host gives it does not have the daemon follow either. A
 * failure throws, for the caller to say and offer again.
 */
export async function guidePermission(
  server: StoredServer,
  permission: "screen_recording" | "accessibility",
  options: GuideOptions = {},
): Promise<{ current: true; answer: GuideAnswer | null; status: AgentUseStatus } | { current: false; answer: GuideAnswer | null }> {
  const turn = turns.start(server.id);
  // A switch to another computer (or away and back) ends this guide: its panel is closed, by its own id.
  const switchedAt = untracked(switches);
  const switched = () => untracked(switches) !== switchedAt;
  const isCurrent = () => turns.current(turn, untracked(current)?.id) && !switched() && options.scope?.alive !== false;
  const closeAfterSwitch = (answer: GuideAnswer | null) => {
    if (switched() && answer?.guide != null) void host.call("app.permissionGuide", { close: answer.guide }).catch(() => {});
  };
  const answer = guideAnswer(await host.call("app.permissionGuide", { permission }));
  if (!isCurrent()) {
    // Asked here, then switched before the host answered: that guide's panel is this Mac's, not the next computer's.
    closeAfterSwitch(answer);
    return { current: false, answer };
  }
  const status = await changeAgentUse(server, { follow: permission });
  if (!isCurrent()) {
    closeAfterSwitch(answer);
    return { current: false, answer };
  }
  void watchGuide(
    answer,
    permission,
    {
      grant: async () => {
        const read = await getAgentUse(server);
        const grant = grantOf(read.computer?.permissions, permission);
        return { state: grant?.state, restartFor: grant?.restart_for, status: read };
      },
      host: async () => (answer?.guide == null ? null : hostGuide(await host.call("app.permissionGuide", { guide: answer.guide }))),
      current: isCurrent,
      sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
      now: () => Date.now(),
    },
    {
      line: (text) => options.onLine?.(text),
      given: (read) => {
        // This guide's panel only: a later one, for the same permission, is the person's now.
        void host.call("app.permissionGuide", answer?.guide == null ? { given: permission } : { given: permission, guide: answer.guide }).catch(() => {});
        options.onGiven?.(read);
      },
    },
  ).then((end) => {
    turns.end(turn);
    // Another computer now (or away and back): this guide's panel goes, by its id (an older host's, naming none: {}).
    if (end === "stale" && (switched() || untracked(current)?.id !== server.id)) {
      void host.call("app.permissionGuide", answer?.guide == null ? {} : { close: answer.guide }).catch(() => {});
    }
  });
  return { current: true, answer, status };
}
