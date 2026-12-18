import type { LoginStart } from "./requests";

/**
 * What one ask about a sign-in heard: still waiting, signed in, or no answer this time: the computer did not
 * answer the phone (`away`), or the computer could not reach the Mewla account service (`unreachable`).
 */
export type SignInAnswer = "pending" | "done" | "away" | "unreachable";

/** Why a sign-in is waiting longer than it should: it goes on by itself once the answer comes. */
export type SignInTrouble = "away" | "unreachable";

/** A start that got no answer (the computer, or the account service behind it): it is tried again. */
export class SignInNoAnswer extends Error {
  constructor(readonly trouble: SignInTrouble) {
    super(trouble === "away" ? "The computer did not answer" : "The computer could not reach Mewla");
  }
}

/** What the sign-in loop needs: the computer's sign-in, a clock and a way to wait. */
export interface SignInDeps {
  start(): Promise<LoginStart>;
  poll(loginId: string): Promise<SignInAnswer>;
  now(): number;
  wait(ms: number): Promise<void>;
  /** The code to show, or null once it is no longer wanted. */
  show(start: LoginStart | null): void;
  /** False once a newer turn-on, a cancel or a computer switch made this one stale. */
  current(): boolean;
  /** The last ask got no answer (or, with null, an answer again); the sign-in carries on either way. */
  trouble?(trouble: SignInTrouble | null): void;
}

/** How long between polls: what the service asks, never under 2 s. */
export function pollInterval(start: Pick<LoginStart, "interval_seconds">): number {
  return Math.max(2, start.interval_seconds || 5) * 1000;
}

/**
 * How long before a start that got no answer is tried again, growing: every start counts against the service's
 * sign-ins per hour, so a long outage never spends them.
 */
export const START_RETRY_MS = [5_000, 15_000, 30_000, 60_000];

/**
 * Signs the computer in to its Mewla account with a code the person enters on the
 * sign-in page: shows the code, polls until it is done or expired. Resolves true once
 * signed in, false when it was cancelled; rejects when the code expired or the
 * service ended the sign-in. An ask that got no answer (the computer away, the service
 * out of reach) never ends it: the approval the person gives meanwhile still counts.
 */
export async function signInComputer(deps: SignInDeps): Promise<boolean> {
  let start: LoginStart;
  for (let tries = 0; ; tries++) {
    try {
      start = await deps.start();
      break;
    } catch (reason) {
      if (!(reason instanceof SignInNoAnswer)) throw reason;
      if (!deps.current()) return false;
      deps.trouble?.(reason.trouble);
      await deps.wait(START_RETRY_MS[Math.min(tries, START_RETRY_MS.length - 1)]!);
      if (!deps.current()) return false;
    }
  }
  if (!deps.current()) return false;
  deps.trouble?.(null);
  deps.show(start);
  try {
    const interval = pollInterval(start);
    for (;;) {
      await deps.wait(interval);
      if (!deps.current()) return false;
      if (start.expires_at_ms && deps.now() > start.expires_at_ms) throw new Error("The sign-in code expired; try again");
      const answer = await deps.poll(start.login_id);
      if (!deps.current()) return false;
      if (answer === "done") return true;
      deps.trouble?.(answer === "pending" ? null : answer);
    }
  } finally {
    if (deps.current()) {
      deps.trouble?.(null);
      deps.show(null);
    }
  }
}

/** A sign-in's end in words, by the code the computer sends: its own, never another feature's. */
export const SIGN_IN_MESSAGES: Record<string, string> = {
  signin_expired: "The sign-in code expired; try again",
  signin_denied: "The sign-in was declined",
  signin_quota: "Your Mewla account has as many computers as it can; sign one out first",
  signin_conflict: "Another computer holds this computer's Mewla address; sign in from that one",
  signin_taken: "That account already belongs to another Mewla account",
  last_method: "An account keeps at least one way to sign in",
  no_method: "That way to sign in is no longer on the account",
  signin_unknown: "That sign-in is no longer open; try again",
  signin_busy: "Too many sign-ins from this network; try again later",
  signin_failed: "Mewla did not accept the sign-in; try again",
  signin_unreachable: "The computer could not reach Mewla; try again",
  signin_unavailable: "Mewla's sign-in is not answering right now; try again in a minute",
};
