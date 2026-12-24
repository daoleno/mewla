/**
 * A question answered in its Needs you row (or settled elsewhere while it was open there) says so for a moment before
 * its row leaves. The computer drops it from what needs the person at once; these keep the row where it stood.
 */
import type { TrayRequest } from "./model";

export interface LeavingRequest {
  request: TrayRequest;
  /** Answered or settled, or passed with no answer. */
  mark: "done" | "passed";
  /** What the row says: the answer, "Not needed". */
  answer: string;
  /** Its moment is over: it goes once the computer no longer asks. */
  over?: boolean;
}

/** The same question again (its words too): an ask Brain changed under the same id is a new question. */
const sameAsk = (a: TrayRequest, b: TrayRequest) => a.key === b.key && a.title === b.title;

/** What still waits for the person: `needs` without what was just answered here. */
export function stillAsked(needs: readonly TrayRequest[], leaving: readonly LeavingRequest[]): TrayRequest[] {
  return needs.filter((request) => !leaving.some((gone) => sameAsk(gone.request, request)));
}

/** The leaving rows that go on being drawn: not those whose moment is over, nor whose question was asked anew. */
export function stillLeaving(leaving: readonly LeavingRequest[], needs: readonly TrayRequest[]): LeavingRequest[] {
  return leaving.filter((gone) => {
    const now = needs.find((request) => request.key === gone.request.key);
    return now ? sameAsk(gone.request, now) : !gone.over;
  });
}

/**
 * The rows as they are drawn: what still waits, and each held row (leaving, or open here and gone from `needs`) where
 * it stood, after the row that was before it in `drawn`.
 */
export function withHeld(waiting: readonly TrayRequest[], held: readonly TrayRequest[], drawn: readonly string[]): TrayRequest[] {
  const out = [...waiting];
  for (const request of [...held].sort((a, b) => drawn.indexOf(a.key) - drawn.indexOf(b.key))) {
    if (out.some((row) => row.key === request.key)) continue;
    const before = drawn.slice(0, Math.max(0, drawn.indexOf(request.key))).reverse();
    const after = before.map((key) => out.findIndex((row) => row.key === key)).find((index) => index >= 0);
    out.splice(after === undefined ? 0 : after + 1, 0, request);
  }
  return out;
}
