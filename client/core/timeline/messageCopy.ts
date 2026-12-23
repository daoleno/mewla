import { readableAsks } from "./asks";

/**
 * What "Copy message" puts on the clipboard: the message as it was written, its own Markdown (a reply's numbers and
 * bullets, fences, emphasis and links; the person's own words as typed). The thread draws a list's numbers and bullets as
 * views beside the text, so a copy of what is selected leaves them out (owner 12-17); the message's source has them.
 */
export function messageCopyText(body: string): string {
  return readableAsks(body);
}
