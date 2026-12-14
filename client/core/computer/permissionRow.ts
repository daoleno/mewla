import type { AgentUseFix, AgentUseStatus } from "../settings/computer";
import { grantOf, type ComputerGrant } from "../settings/macGrants";
import type { FixRow } from "./needsFixing";
import { restartTryWords, type RestartTry } from "./restartFollow";

type PermissionComputer = Pick<NonNullable<AgentUseStatus["computer"]>, "fix" | "permission" | "permissions">;

/** The words of an agent-use fix's button: what tapping it does there. */
export function agentUseFixWord(fix: AgentUseFix): string {
  switch (fix) {
    case "install_extension": return "Install";
    case "open_extension": return "Open Chrome";
    // What Privacy & access calls the same grant's button: macOS's own request first where it can (mac-perm-guide), its
    // settings otherwise; the note under the row says what is left after the tap.
    case "open_settings": return "Allow";
    case "retry": return "Try again";
  }
}

/** What an operating-system permission stops while it is off: agents' use of the computer, by the permission. */
const PERMISSION_EFFECT: Record<string, string> = {
  screen_recording: "Agents can't see this computer's screen",
  accessibility: "Agents can't click or type on this computer",
};

/** What the permission stops while it is off, in one line; none for a permission this app has no words for. */
export function permissionEffect(permission: string | undefined): string | undefined {
  return PERMISSION_EFFECT[(permission ?? "screen_recording").toLowerCase().replace(/[\s-]+/g, "_")];
}

/** The permission the computer reports missing, when what it waits for is Mewla starting again (else null). */
export function waitingForRestart(computer: Pick<PermissionComputer, "permission" | "permissions">): ComputerGrant | null {
  const grant = grantOf(computer.permissions, computer.permission ?? "screen_recording");
  return grant?.state === "restart" ? grant : null;
}

/** Its words, wherever a permission waiting for Mewla to start again shows as a row (the computer page, Settings ›
 * Computer): given only where the computer says given; after an update, only that Mewla must start again. */
export function restartTitle(grant: Pick<ComputerGrant, "restart_for">, name: string): string {
  return grant.restart_for === "grant" ? `${name} allowed · restart Mewla to use it`
    : grant.restart_for === "update" ? `Mewla was updated · restart it to use ${name}`
    : `Restart Mewla to use ${name}`;
}

/**
 * The computer page's row for the operating-system permission the computer reports missing (`computer.permission`),
 * from the same reading as Privacy & access (`computer.permissions`, read afresh on every status, whoever gave it:
 * Mewla's guide or the person in System Settings by themselves). Given and waiting for Mewla to start again is not
 * "not allowed": it offers Restart Mewla (the same as Privacy & access), never by itself. After an update replaced the
 * app it does not say given. An older computer, reporting no grants: as before, not allowed with its Fix.
 *
 * Not allowed, waiting for a restart, and after a Restart Mewla (still waiting, unconfirmed, no answer, failed), the row
 * says under it what the permission stops (`detail`). Not allowed, its button says what the tap does (`agentUseFixWord`:
 * "Allow"), never a bare "Fix"; after a try, the try's own words and `note` (restartTryWords), with `restart_settings`
 * for System Settings on that permission's list.
 */
export function permissionFixRow(computer: PermissionComputer, name: string, after?: { tried: RestartTry | null; thisMac: boolean; where: string }): FixRow {
  const grant = waitingForRestart(computer);
  const tried = grant ? after?.tried ?? null : null;
  const effect = permissionEffect(computer.permission);
  const detail = effect ? { detail: effect } : {};
  if (grant && tried && after) {
    // After the person's Restart Mewla (REVIEW-919a184d9): what it did, and a step that is not the same press again.
    const words = restartTryWords(tried, { thisMac: after.thisMac, name: after.where, permission: name });
    const title = tried.end === "still_waiting" ? `${name} still waits after Restart Mewla` : restartTitle(grant, name);
    const action: FixRow["action"] = words.next === "settings" ? { kind: "restart_settings", permission: tried.permission } : words.next === "check" ? { kind: "recheck_restart" } : { kind: "restart_mewla" };
    return { key: "screen", title, ...detail, button: words.button, action, note: words.line, blocking: false };
  }
  if (grant) return { key: "screen", title: restartTitle(grant, name), ...detail, button: "Restart Mewla", action: { kind: "restart_mewla" }, blocking: false };
  return { key: "screen", title: `${name} not allowed`, ...detail, button: agentUseFixWord(computer.fix!), action: { kind: "agent_use", fix: computer.fix! }, blocking: false };
}
