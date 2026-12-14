/**
 * A Mac's permissions for the screen (Screen Recording, Accessibility) as its daemon reads them afresh on every status
 * (`/agent-use` computer.permissions): granted; off (Mewla is in the list, switched off); missing (not in the list:
 * never asked, its row removed with −, or a row of another signature of Mewla); restart (given, in effect once Mewla
 * starts again, which it does by itself once quiet).
 */
export type GrantState = "granted" | "off" | "missing" | "restart";

export interface ComputerGrant {
  id: string;
  name: string;
  state: GrantState;
  /** Why a `restart` waits: `grant`, given and in effect for a new Mewla process; `update`, an update replaced the app,
   * so whether it is given is not known until Mewla starts again. Absent from an older computer (and for other states). */
  restart_for?: "grant" | "update";
}

/**
 * What a grant waiting for Mewla to start again says, wherever it shows (the computer page, Privacy & access, the
 * guide's line): given only where the computer says it was given; after an update, only that Mewla must start again.
 * Never "allowed" as if in effect: nothing that needs the grant goes ahead on it.
 */
export function restartWords(grant: Pick<ComputerGrant, "restart_for"> | undefined): string {
  switch (grant?.restart_for) {
    case "grant":
      return "Allowed in macOS. It counts once Mewla restarts.";
    case "update":
      return "Mewla was updated. It reads this once Mewla restarts.";
    default:
      return "It counts once Mewla restarts.";
  }
}

/** What a grant's row offers: Allowed; Allow (System Settings and the panel to drag Mewla in); Restart Mewla. */
export type GrantRow = "allowed" | "allow" | "restart";

export function grantRow(state: GrantState | undefined): GrantRow | null {
  switch (state) {
    case "granted":
      return "allowed";
    case "off":
    case "missing":
      return "allow";
    case "restart":
      return "restart";
    default:
      return null;
  }
}

/** The grant `id` in a computer's status, or undefined when the computer reports none (not a Mac, or an older one). */
export function grantOf(grants: readonly ComputerGrant[] | undefined, id: string): ComputerGrant | undefined {
  return grants?.find((grant) => grant.id === id);
}
