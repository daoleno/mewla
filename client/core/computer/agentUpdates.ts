import { signedFetch, signedJSON } from "../more/daemon";
import type { AgentKind } from "../sessions/workerPresentation";
import type { StoredServer } from "../servers";

/** The agents installed on a computer, their versions, and what keeps one that is behind from being updated. */
export interface AgentVersion {
  id: string;
  /** What a Session started now runs; absent when the agent does not say. */
  version?: string;
  /** Last working release, only while this installation cannot start. */
  lastWorkingVersion?: string;
  /** The newer version it is behind, only with `reason`. */
  latest?: string;
  /** Why it stays behind; absent when it does not. */
  reason?: string;
  /** In a few words, why the update failed ("No network"). */
  cause?: string;
  /** The application a copy with `in_app` is inside. */
  app?: string;
  /** Updates it by hand. */
  command?: string;
  /** The reason is about Codex's background service, not its command. */
  service?: boolean;
  /** The computer is looking for an update, or putting one in, now. */
  updating?: boolean;
  /** A newer version waits for a turn to end. */
  waiting?: boolean;
  /** With `waiting`: it waits until none of the agent is open, which the end of a turn is not enough for. */
  open?: boolean;
}

/** null: this computer's Mewla does not say (an older one). */
export async function getAgentVersions(server: StoredServer): Promise<AgentVersion[] | null> {
  const response = await signedFetch(server, "GET", "/agent-updates", "mewla-agent-updates:GET:/agent-updates");
  if (response.status === 404 || response.status === 503) return null;
  if (!response.ok) throw new Error((await response.text().catch(() => "")).trim() || `${server.name} answered ${response.status}`);
  return ((await response.json()) as { agents?: AgentVersion[] }).agents ?? [];
}

/** Try again: the computer looks for updates now. */
export async function retryAgentUpdates(server: StoredServer): Promise<AgentVersion[]> {
  return (await signedJSON<{ agents?: AgentVersion[] }>(server, "POST", "/agent-updates", "mewla-agent-updates:POST:/agent-updates")).agents ?? [];
}

/** The agent an executor id is (`agy` is Antigravity's command). */
export function agentKindOf(id: string): AgentKind {
  return (id === "agy" ? "antigravity" : id) as AgentKind;
}

/** What an update that is on its way waits for. */
export function waitNote(agent: AgentVersion): string | null {
  if (!agent.waiting) return null;
  return agent.open ? "Updates once it is closed" : "Updates once its turn ends";
}

/**
 * An update that did not happen and waits for the person: it failed, the agent no longer starts, or it takes an
 * administrator. A version they pinned, turned off or update another way is their choice, not this.
 */
export function couldNotUpdate(agent: AgentVersion): boolean {
  return agent.reason === "failed" || agent.reason === "broken" || agent.reason === "not_writable" || (agent.reason === "recovery" && !agent.version);
}

/** The one line under an agent that stays behind, and the one thing to do about it. */
export function behindNote(agent: AgentVersion): { text: string; action?: "retry" | "copy" | "repair" } | null {
  if (!agent.reason) return null;
  const to = agent.latest || "the newest version";
  const which = agent.service ? "Its background service" : "";
  const copy = agent.command ? ("copy" as const) : undefined;
  const why = agent.cause ? ` · ${agent.cause}` : "";
  switch (agent.reason) {
    case "recovery":
      if (agent.version) return { text: "Mewla’s check failed, so try again or update the agent manually.", action: "retry" };
      if (agent.lastWorkingVersion) {
        return { text: `Reinstall ${agent.lastWorkingVersion}, the last version that worked.`, action: copy ? "repair" : "retry" };
      }
      return { text: "The agent didn’t start. Check the installation and try again.", action: "retry" };
    case "settings_unknown":
      return { text: "Couldn't read the update settings", action: "retry" };
    case "managed":
      return { text: "Updates are managed separately", action: copy };
    case "package_manager":
      return { text: `${to} is out · Check your package manager’s install settings`, action: copy };
    case "manual":
      return { text: "Check this installation with its own updater", action: copy };
    case "failed":
      return { text: `${which ? `${which} couldn't update to ${to}` : `Couldn't update to ${to}`}${why}`, action: "retry" };
    case "skipped":
      return { text: `${which || "It"} stays here · ${to} doesn't work with Mewla`, action: "retry" };
    case "broken":
      return { text: `It doesn't start${why}`, action: "retry" };
    case "in_app":
      return { text: `${to} comes with an update of ${agent.app || "the app it is part of"}` };
    case "not_writable":
      return { text: `${which || "It"} needs an administrator to update to ${to}`, action: copy };
    case "pinned":
      if (!agent.latest) return { text: "Version pinned in update settings", action: copy };
      return { text: `${which || "It"} is pinned · ${to} is out`, action: copy };
    case "turned_off":
      if (!agent.latest) return { text: "Automatic updates are off", action: copy };
      return { text: `${which || "It"} has updates turned off · ${to} is out`, action: copy };
    case "notify":
      return { text: `${to} is out`, action: copy };
    default:
      return { text: `${to} is out · Update it the way it was installed`, action: copy };
  }
}
