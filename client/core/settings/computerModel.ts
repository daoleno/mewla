import type { ConnectionState } from "../transport";
import { compareVersions } from "../update/version";
import { type AgentUseFix, type AgentUseStatus, type ComputerCheck, type DaemonUpdateStatus } from "./computer";
import { agentUseFixWord, restartTitle, waitingForRestart } from "../computer/permissionRow";
import { restartTryWords, type RestartTry } from "../computer/restartFollow";
import { permissionName } from "../computer/needsFixing";

/** One word for a computer's row: what the user would want to know first. */
export function computerStatusWord(input: {
  current: boolean;
  connection: ConnectionState | undefined;
  /** Why the current computer refuses this phone, when it says so. */
  issue: "device_not_paired" | "other" | null | undefined;
  check: ComputerCheck | undefined;
}): string {
  if (input.current) {
    if (input.connection === "connected") return "In use";
    if (input.issue) return input.issue === "device_not_paired" ? "Pair again" : "Can't connect";
    if (input.connection === "connecting") return "Connecting…";
    // Turned off on this phone; the probe answering doesn't make it in use.
    return "Not connected";
  }
  switch (input.check?.state) {
    case "online":
      return "Online";
    case "unpaired":
      return "Pair again";
    case "offline":
      return "Offline";
    default:
      return "";
  }
}

/** What a problem's one button does. */
export type ComputerAction =
  | { kind: "fix"; fix: AgentUseFix; target: "browser" | "computer" }
  | { kind: "paste_key" }
  /** A permission given, in effect once Mewla starts again: the computer's restart in place, on the person's press. */
  | { kind: "restart_mewla" }
  /** After a Restart Mewla that did not say what it did: one reading of the computer again. */
  | { kind: "recheck_restart" }
  /** After a Restart Mewla that left it waiting: System Settings on that permission's list, opened by its daemon. */
  | { kind: "restart_settings"; permission: string }
  | { kind: "update" };

export interface ComputerProblem {
  key: string;
  text: string;
  /** A line under it that stays with it (what a Restart Mewla left). */
  note?: string;
  action?: { label: string; does: ComputerAction; destructive?: boolean };
}

/**
 * The things on a computer someone can act on, one line each. States nothing
 * can change from here (a headless server without a desktop, a screen agents
 * can't use on this system, tools still getting ready) show nothing, and so do
 * a missing Chrome or Node.js: they are not a problem for someone who never
 * started browser setup. Browser use stays reachable through one quiet row.
 */
export function computerProblems(status: AgentUseStatus | null, after?: { tried: RestartTry | null; thisMac: boolean; where: string }): ComputerProblem[] {
  if (!status) return [];
  const problems: ComputerProblem[] = [];
  if (!status.enabled) return problems;

  const browser = status.browser;
  switch (browser.state) {
    case "no_extension":
      if (browser.error) {
        // Add extension ran and did not finish: its reason, and the same button again.
        problems.push({
          key: "browser",
          text: `Couldn't add the extension: ${browser.error}`,
          action: { label: "Try again", does: { kind: "fix", fix: browser.fix ?? "install_extension", target: "browser" } },
        });
        break;
      }
      // Not a problem: nobody has started browser setup. One plain row is the
      // way in; the person who taps it is then walked through the rest.
      problems.push({
        key: "browser",
        text: "Let agents use Chrome",
        action: { label: "Set up", does: { kind: "fix", fix: browser.fix ?? "install_extension", target: "browser" } },
      });
      break;
    case "no_key":
      // Mewla does not read the key out of Chrome: the extension shows it and
      // the person hands it over.
      if (browser.fix === "install_extension") {
        problems.push({
          key: "browser",
          text: "Add the Mewla extension to Chrome. It needs no key.",
          action: { label: "Set up", does: { kind: "fix", fix: browser.fix, target: "browser" } },
        });
      } else if (browser.fix) {
        problems.push({
          key: "browser",
          text: "Open the Playwright extension in Chrome and copy its PLAYWRIGHT_MCP_EXTENSION_TOKEN.",
          action: { label: "Open it", does: { kind: "fix", fix: browser.fix, target: "browser" } },
        });
      }
      problems.push({
        key: "browser-key",
        text: "Or, with the older Playwright extension, run mewla agent-use key on that computer, or paste its key here.",
        action: { label: "Paste key", does: { kind: "paste_key" } },
      });
      break;
    case "failed":
      problems.push({
        key: "browser",
        text: "The browser tools didn't install.",
        action: { label: "Try again", does: { kind: "fix", fix: browser.fix ?? "retry", target: "browser" } },
      });
      break;
    default:
      // ready, off, preparing, no_desktop, no_chrome, no_node: nothing to show.
      break;
  }

  const computer = status.computer;
  const restart = computer?.state === "permission" ? waitingForRestart(computer) : null;
  const tried = restart ? after?.tried ?? null : null;
  if (restart && tried && after) {
    // After the person's Restart Mewla: what it did, and the step that is left (REVIEW-919a184d9), as the computer page.
    const name = permissionName(computer!.permission);
    const words = restartTryWords(tried, { thisMac: after.thisMac, name: after.where, permission: name });
    const does: ComputerAction = words.next === "settings" ? { kind: "restart_settings", permission: tried.permission } : words.next === "check" ? { kind: "recheck_restart" } : { kind: "restart_mewla" };
    problems.push({ key: "computer", text: tried.end === "still_waiting" ? `${name} still waits after Restart Mewla.` : `${restartTitle(restart, name)}.`, note: words.line, action: { label: words.button, does } });
  } else if (restart) {
    // Given (or an update replaced the app): not "allow", Restart Mewla, as the computer page and Privacy & access.
    problems.push({ key: "computer", text: `${restartTitle(restart, permissionName(computer!.permission))}.`, action: { label: "Restart Mewla", does: { kind: "restart_mewla" } } });
  } else if (computer?.state === "permission" && computer.fix) {
    // The computer page's words (permissionFixRow): the permission's name, never its id, and never "on this Mac" for a
    // computer that may be another; Allow, as there and in Privacy & access (integration REVIEW-3fe96a989).
    problems.push({
      key: "computer",
      text: `${permissionName(computer.permission)} not allowed.`,
      action: { label: agentUseFixWord(computer.fix), does: { kind: "fix", fix: computer.fix, target: "computer" } },
    });
  }
  return problems;
}

/**
 * What Privacy & access says of Chrome on this Mac: always one thing, never a blank row. The extension on, or
 * the one action that fixes it (add the extension, open it, try again), or the plain state when nothing can be
 * done from here (Chrome missing, no desktop session, the tools still getting ready). `null` only until the
 * computer has answered.
 */
export type ChromeAccess =
  | { kind: "on"; label: string }
  /** reason: why the last try did not finish, shown with the button at once. */
  | { kind: "action"; label: string; fix: AgentUseFix; reason?: string }
  | { kind: "state"; label: string };

export function chromeAccess(status: AgentUseStatus | null): ChromeAccess | null {
  if (!status) return null;
  if (!status.enabled) return { kind: "state", label: "Agents off" };
  const browser = status.browser;
  if (browser.state === "ready") return { kind: "on", label: "Extension on" };
  const fix = browser.fix;
  if (fix === "install_extension" && browser.error) return { kind: "action", label: "Try again", fix, reason: browser.error };
  if (fix === "install_extension") return { kind: "action", label: "Add extension", fix };
  if (fix === "open_extension") return { kind: "action", label: "Open it", fix };
  if (fix === "retry") return { kind: "action", label: "Try again", fix };
  switch (browser.state) {
    case "off":
      return { kind: "state", label: "Off" };
    case "no_chrome":
      return { kind: "state", label: "Chrome isn't installed" };
    case "no_desktop":
      return { kind: "state", label: "No desktop session" };
    case "no_node":
      return { kind: "state", label: "Needs Node.js" };
    case "preparing":
      return { kind: "state", label: "Getting ready…" };
    case "failed":
      return { kind: "state", label: "Couldn't start" };
    default:
      // no_extension / no_key without a fix: the computer's own line says what is missing.
      return { kind: "state", label: "Not set up" };
  }
}

/** Mewla is adding its extension to Chrome (or getting the browser tools ready): the row is followed closely. */
export function chromeBusy(status: AgentUseStatus | null): boolean {
  return status?.browser.state === "preparing";
}

/** Whether anything shown can change while the page is open. */
export function computerProblemsMayChange(status: AgentUseStatus | null): boolean {
  if (!status) return false;
  if (status.computer?.active) return true;
  if (!status.enabled) return false;
  return (
    ["no_extension", "no_key", "preparing", "failed"].includes(status.browser.state) ||
    status.computer?.state === "permission"
  );
}

/**
 * The computer's Mewla needs, or is getting, an update: one line, and the one
 * button when it can update itself. An app and computer that no longer fit
 * together say so with the same button.
 */
export function computerUpdateProblem(update: DaemonUpdateStatus | null, minVersion: string): ComputerProblem | null {
  if (!update) return null;
  const button = update.supported ? { label: "Update", does: { kind: "update" } as ComputerAction } : undefined;
  if (update.updating) return { key: "update", text: "Updating…" };
  if (compareVersions(update.version, minVersion) === -1) {
    return { key: "update", text: "This computer needs an update to work with this app.", action: button };
  }
  if (update.latest && update.supported) {
    return { key: "update", text: `Update available · ${update.latest}`, action: button };
  }
  if (update.error && !staleUpdateFailure(update)) return { key: "update", text: update.error };
  return null;
}

/**
 * A failed update the computer is already past: it runs that version or a newer one. A computer before daemon
 * a623e2890 still reports such a failure ("Mewla 0.4.74 did not start; still on 0.4.75"); it says nothing now.
 * Read from its `failed_version`, never from the words.
 */
export function staleUpdateFailure(update: Pick<DaemonUpdateStatus, "version" | "failed_version">): boolean {
  if (!update.failed_version || !update.version) return false;
  const order = compareVersions(update.failed_version, update.version);
  return order !== null && order <= 0;
}


