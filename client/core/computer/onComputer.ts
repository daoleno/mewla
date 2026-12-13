/**
 * Where a request a person started for one computer stands when its answer comes back: the same computer, with no switch
 * since (session `switches`). A switch away and back again is a switch: what that page showed was read again on the way
 * back, and an answer from before it is older than that.
 */
export interface OnComputer {
  id: string;
  switches: number;
}

export function sameComputerSince(at: OnComputer, now: OnComputer | null): boolean {
  return now !== null && now.id === at.id && now.switches === at.switches;
}

/**
 * Runs `work` for the computer `at`, then applies its answer (`apply`), or says its failure (`fail`), only while it is
 * still `at` (`now`): an answer or error that comes back after a switch is dropped, never written to what the next
 * computer shows. `work` answers with what applying means, so it reads nothing shared before the check.
 */
export async function settleOnComputer<T>(
  at: OnComputer,
  now: () => OnComputer | null,
  work: () => Promise<T>,
  apply: (value: T) => void,
  fail: (error: unknown) => void,
): Promise<"applied" | "failed" | "dropped"> {
  let value: T;
  try {
    value = await work();
  } catch (error) {
    if (!sameComputerSince(at, now())) return "dropped";
    fail(error);
    return "failed";
  }
  if (!sameComputerSince(at, now())) return "dropped";
  apply(value);
  return "applied";
}
