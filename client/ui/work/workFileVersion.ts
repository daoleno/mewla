/** Where a Work file page's text stands: as on the computer, edited since, or being saved. */
export type WorkFileSaveState = "saved" | "unsaved" | "saving";

/**
 * What a version of the file the computer sends does to the page (WorkFilePage): `keep` its text, `take` the version
 * (nothing of the person's is unsaved), or say a `newer` version waits. `saveOut`: one of the page's own saves has not
 * answered yet; its echo can come before its answer, so nothing is decided until the answer moves the page's base.
 * Only a version later than the one the text is on is someone else's.
 */
export function arrivedVersion(saveOut: boolean, state: WorkFileSaveState, currentMtime: string, loadedMtime: string): "keep" | "take" | "newer" {
  if (saveOut || state === "saving" || !(Date.parse(currentMtime) > Date.parse(loadedMtime))) return "keep";
  return state === "saved" ? "take" : "newer";
}
