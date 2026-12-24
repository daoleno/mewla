import { computed, effect, Storage, untracked } from "nsh";
import { firstTimeForComputer } from "../../core/sessions/deviceState";
import { listTime } from "../../core/sessions/listRow";
import type { Worker } from "../../core/sessions/workers";

/**
 * What a Session's page says of the other computer it runs on: while that one is not heard from, since when (""
 * otherwise). One whose Mewla is too old to give the chat is told to `once`, one time per computer on this device.
 */
export function createAwayLine(worker: () => Worker | undefined, once: (text: string) => void): () => string {
  const outdated = computed(() => (worker()?.computer_outdated ? worker()?.computer_id ?? "" : ""));
  effect(() => {
    const id = outdated();
    if (!id) return;
    const name = untracked(worker)?.computer;
    void firstTimeForComputer(Storage, id).then((first) => {
      if (first) once(`Update Mewla on ${name} to get this Session's chat here.`);
    }).catch(() => {});
  });
  return computed(() => {
    const w = worker();
    return w?.computer && w.computer_quiet_since ? `Not heard from ${w.computer} since ${listTime(w.computer_quiet_since)}` : "";
  });
}
