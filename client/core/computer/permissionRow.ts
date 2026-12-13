import type { AgentUseStatus } from "../settings/computer";
import { grantOf } from "../settings/macGrants";
import type { FixRow } from "./needsFixing";

/**
 * The computer page's row for the operating-system permission the computer reports missing (`computer.permission`),
 * from the same reading as Privacy & access (`computer.permissions`, read afresh on every status, whoever gave it:
 * Mewla's guide or the person in System Settings by themselves). Given and waiting for Mewla to start again is not
 * "not allowed": it offers Restart Mewla (the same as Privacy & access), never by itself. After an update replaced the
 * app it does not say given. An older computer, reporting no grants: as before, not allowed with its Fix.
 *
 * Merge note (computers-page-redesign, f8076fc29 and before): that branch gives this row a `detail` (what the
 * permission stops) and its button `agentUseFixWord(fix)` ("Allow"); keep both here for the not-allowed row, and for
 * the restart row keep "Restart Mewla" with the same detail. Its ComputerPage `fix()` must keep the `restart_mewla` case.
 */
export function permissionFixRow(computer: Pick<NonNullable<AgentUseStatus["computer"]>, "fix" | "permission" | "permissions">, name: string): FixRow {
  const grant = grantOf(computer.permissions, computer.permission ?? "screen_recording");
  if (grant?.state === "restart") {
    const title =
      grant.restart_for === "grant" ? `${name} allowed · restart Mewla to use it`
      : grant.restart_for === "update" ? `Mewla was updated · restart it to use ${name}`
      : `Restart Mewla to use ${name}`;
    return { key: "screen", title, button: "Restart Mewla", action: { kind: "restart_mewla" }, blocking: false };
  }
  return { key: "screen", title: `${name} not allowed`, button: "Fix", action: { kind: "agent_use", fix: computer.fix! }, blocking: false };
}
