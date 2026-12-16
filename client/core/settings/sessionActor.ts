/**
 * The Session on a computer (Brain or a Worker) that paired, approved, added or removed something there, as the
 * daemon kept it: who it was called and when it acted. Absent when the person did it, so only an agent's doing
 * shows a mark.
 */
export interface SessionActor {
  session?: string;
  name?: string;
}

/** What the Session was called, else its id; "" when no Session did it. */
export function sessionLabel(by: SessionActor | null | undefined): string {
  return (by?.name || by?.session || "").trim();
}
