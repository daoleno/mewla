import type { AgentUseStatus } from "../settings/computer";
import { grantOf, type ComputerGrant } from "../settings/macGrants";
import type { FixRow } from "./needsFixing";
import { restartTryWords, type RestartTry } from "./restartFollow";

type PermissionComputer = Pick<NonNullable<AgentUseStatus["computer"]>, "fix" | "permission" | "permissions">;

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
 * Merge note (computers-page-redesign, f8076fc29 and before): that branch gives this row a `detail` (what the
 * permission stops) and its button `agentUseFixWord(fix)` ("Allow"); keep both here for the not-allowed row, and for
 * the restart row keep "Restart Mewla" with the same detail. Its ComputerPage `fix()` must keep the `restart_mewla`,
 * `recheck_restart` and `restart_settings` cases and render the row's `note`; the rows after a try (still waiting,
 * unconfirmed, no answer, failed) keep that detail too, with their own button words (never a generic "Fix").
 */
export function permissionFixRow(computer: PermissionComputer, name: string, after?: { tried: RestartTry | null; thisMac: boolean; where: string }): FixRow {
  const grant = waitingForRestart(computer);
  const tried = grant ? after?.tried ?? null : null;
  if (grant && tried && after) {
    // After the person's Restart Mewla (REVIEW-919a184d9): what it did, and a step that is not the same press again.
    const words = restartTryWords(tried, { thisMac: after.thisMac, name: after.where, permission: name });
    const title = tried.end === "still_waiting" ? `${name} still waits after Restart Mewla` : restartTitle(grant, name);
    const action: FixRow["action"] = words.next === "settings" ? { kind: "restart_settings", permission: tried.permission } : words.next === "check" ? { kind: "recheck_restart" } : { kind: "restart_mewla" };
    return { key: "screen", title, button: words.button, action, note: words.line, blocking: false };
  }
  if (grant) return { key: "screen", title: restartTitle(grant, name), button: "Restart Mewla", action: { kind: "restart_mewla" }, blocking: false };
  return { key: "screen", title: `${name} not allowed`, button: "Fix", action: { kind: "agent_use", fix: computer.fix! }, blocking: false };
}
