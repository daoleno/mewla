/**
 * The top of a Work's page (owner 12-09, V3 "由结局算出"): the Work read from its outcomes as the daemon's judge marks
 * them (`judgedProgress.ts`), never from what an agent wrote for another. The outcomes with what is not done first and the done ones folded when many; beside each, the deliverables the judge
 * attached as its proof. A deliverable no outcome claims is listed with the latest report under them (`unclaimedDeliverables`).
 */
import type { JudgedOutcome } from "./judgedProgress";
import type { WorkDeliverable, WorkThreadItem } from "./thread";

/** The word a closed Work's head shows: Done only when every outcome is; Closed when one is unmet. */
export function closedWord(outcomes: readonly JudgedOutcome[]): "Done" | "Closed" {
  return outcomes.some((outcome) => outcome.text.trim() && outcome.state !== "done") ? "Closed" : "Done";
}

/** Done outcomes fold behind one "Done N" row when something is still not done and more than this many are done. */
export const DONE_UNFOLDED = 4;

/**
 * The outcomes as the page lists them: what is not done first (under way before not started, each in the judge's
 * order), then what is done, folded when there is something not done and the done ones are many.
 */
export function outcomeSections(outcomes: readonly JudgedOutcome[]): { open: JudgedOutcome[]; done: JudgedOutcome[]; fold: boolean } {
  const listed = outcomes.filter((outcome) => outcome.text.trim());
  const open = [...listed.filter((outcome) => outcome.state === "doing"), ...listed.filter((outcome) => outcome.state === "todo")];
  const done = listed.filter((outcome) => outcome.state === "done");
  return { open, done, fold: open.length > 0 && done.length > DONE_UNFOLDED };
}

/** The deliverables an outcome's proof names that the page has, in the judge's order; a key it lacks is skipped. */
export function outcomeProofs(outcome: JudgedOutcome, deliverables: readonly WorkDeliverable[]): WorkDeliverable[] {
  const byKey = new Map(deliverables.map((d) => [d.key, d] as const));
  const keys = Array.isArray(outcome.proof) ? outcome.proof.filter((key): key is string => typeof key === "string") : [];
  return [...new Set(keys)].map((key) => byKey.get(key)).filter((d): d is WorkDeliverable => Boolean(d));
}

/**
 * What the Work produced that no outcome shown names as its proof, in the page's order: listed with its report, not
 * lost under Process. While the done outcomes are folded (`doneShown` false) their proofs are not shown, so they are
 * listed here too; opened, each is beside its outcome and here no more, never in both places.
 */
export function unclaimedDeliverables(outcomes: readonly JudgedOutcome[], deliverables: readonly WorkDeliverable[], doneShown = true): WorkDeliverable[] {
  const sections = outcomeSections(outcomes);
  const shown = [...sections.open, ...(sections.fold && !doneShown ? [] : sections.done)];
  const claimed = new Set(shown.flatMap((outcome) => (Array.isArray(outcome.proof) ? outcome.proof : [])));
  return deliverables.filter((d) => !claimed.has(d.key));
}
