import { isProviderActivityRunning } from "./conversation";
import type { InterfaceChatThreadState } from "./thread";

/**
 * The next prompt Claude suggests, as a chat offers it in its empty composer
 * now: "" while a reply is coming, from a send until its reply, and while the
 * person has something to act on (`asked`: a request's card, a question) or a
 * message that did not go. The composer adds its own rules: nothing typed,
 * nothing attached.
 */
export function offeredSuggestion(state: InterfaceChatThreadState, asked: boolean): string {
  if (!state.suggestion || asked || state.pendingUserMessages.length > 0) return "";
  if (isProviderActivityRunning(state.conversation?.activity)) return "";
  return awaitsReply(state) ? "" : state.suggestion;
}

/** Whether the person's message is the last thing said: its reply has not come. */
function awaitsReply(state: InterfaceChatThreadState): boolean {
  const events = state.conversation?.events ?? [];
  for (let index = events.length - 1; index >= 0; index--) {
    const event = events[index];
    if (event.aside) continue;
    if (event.kind === "assistant_message") return false;
    if (event.kind === "user_message" && event.origin !== "provider") return true;
  }
  return false;
}
