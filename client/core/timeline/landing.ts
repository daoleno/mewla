/**
 * Bringing a card into view in a list whose rows are placed by estimates until they lay out: after each scroll the card
 * is measured where it came to be, and this says whether it is there, else where the list should aim next.
 */
export interface LandingMeasure {
  /** The card's top in the list's viewport, and its height. */
  top: number;
  height: number;
  /** What floats over the list's top (the header, with its gap). */
  under: number;
  viewport: number;
  /** Where the row's top was asked to stand. */
  aim: number;
  /** Where the card's top stood before the list was asked to correct it. */
  was?: number;
}

/** A card shorter than the room stands in its middle; a taller one from its top. */
export function landingStep({ top, height, under, viewport, aim, was }: LandingMeasure): { there: boolean; aim: number } {
  const want = under + Math.max(0, (viewport - under - height) / 2);
  const off = top - want;
  if (Math.abs(off) <= 2) return { there: true, aim };
  const whole = top >= under - 2 && top + height <= viewport + 2;
  // By one of its ends the list cannot go further: what of the card shows there is all it can show.
  const stuck = was !== undefined && Math.abs(top - was) <= 1 && top < viewport && top + height > under;
  return { there: whole || stuck, aim: aim - off };
}
