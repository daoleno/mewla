import type { LinkState } from "../motion/wait";
/**
 * Why a request card's buttons wait, in the words the composer and the header use (SPEC §16.1 `link.away`): Connecting…
 * through the first 10 s of a drop, then "{computer} is offline" (craft wave 6: the card said offline beside the
 * composer's Connecting…).
 */
export function cardWaitWords(link: LinkState, computer: string | undefined): string {
  return link === "away" ? `${computer || "Your computer"} is offline` : "Connecting…";
}
