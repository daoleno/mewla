import { offersKind } from "../timeline/asks";
import { isProviderActivityRunning, type CodexConversationEvent } from "./conversation";
import type { InterfaceChatThreadState } from "./thread";

/**
 * The next prompt Claude suggests, as a chat offers it in its empty composer
 * now: "" while a reply is coming, from a send until its reply, and while the
 * person has something to act on (`asked`: a request's card, a question) or a
 * message that did not go. Nor after a reply that offers a kind of phone data
 * (`connect=`): Claude then suggests "SMS is connected.", which only the phone
 * can say, and after a no it is not true. The composer adds its own rules:
 * nothing typed, nothing attached.
 */
export function offeredSuggestion(state: InterfaceChatThreadState, asked: boolean): string {
  if (!state.suggestion || asked || state.pendingUserMessages.length > 0) return "";
  if (isProviderActivityRunning(state.conversation?.activity)) return "";
  const last = lastSaid(state);
  if (last?.kind === "user_message" || offersKind(last?.body ?? "")) return "";
  return state.suggestion;
}

/** The last thing said: a reply, or the person's message whose reply has not come. */
function lastSaid(state: InterfaceChatThreadState): CodexConversationEvent | undefined {
  const events = state.conversation?.events ?? [];
  for (let index = events.length - 1; index >= 0; index--) {
    const event = events[index];
    if (event.aside) continue;
    if (event.kind === "assistant_message" || (event.kind === "user_message" && event.origin !== "provider")) return event;
  }
  return undefined;
}
