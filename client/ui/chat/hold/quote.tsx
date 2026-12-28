import { createAnimatedValue, effect, reduceMotion, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import type { MessageReply } from "../../../core/timeline/types";
import { motion } from "../../../core/motion/tokens";
import { curve } from "../../kit/moves";
import { Icon } from "../../kit/Icon";
import { onTransport } from "../../session";

/** What the next message to Brain answers: the held piece's Reply. It goes with that message only; another computer's Brain never gets it. */
export const replyingTo = signal<MessageReply | null>(null);
onTransport(() => () => replyingTo.set(null));

const whose = (reply: MessageReply) => reply.work?.title || (reply.from === "you" ? "You" : "Brain");

/** The quote's two lines: whose words (a Work by its title) and the words, one line each. */
function QuoteLines(props: { reply: () => MessageReply; lines: 1 | 2 }) {
  return (
    <View class="min-w-0 shrink">
      <Text class="text-caption font-semibold text-foreground line-clamp-1">{whose(props.reply())}</Text>
      <If when={props.reply().words}><Text class={`text-caption text-muted-foreground ${props.lines === 1 ? "line-clamp-1" : "line-clamp-2"}`}>{props.reply().words}</Text></If>
    </View>
  );
}

/** In the composer's card, over the text: what the message being written answers. It opens as the piece comes down to it. */
export function ComposerQuote(props: { reply: () => MessageReply; onRemove: () => void }) {
  const open = createAnimatedValue(untracked(reduceMotion) ? 1 : 0);
  void open.timing(1, { duration: motion.dur.base, delay: motion.held.after, easing: curve("enter") });
  // Another piece, while one is quoted: its words come in anew.
  let was = untracked(props.reply);
  effect(() => {
    const now = props.reply();
    if (now === was) return;
    was = now;
    if (untracked(reduceMotion)) return;
    open.set(0);
    void open.timing(1, { duration: motion.dur.base, easing: curve("enter") });
  });
  return (
    <View testID="composer-quote" class="flex-row items-center pl-3 pr-0.5 pt-2" style={{ opacity: open, transform: [{ translateY: open.interpolate({ inputRange: [0, 1], outputRange: [-10, 0] }) }] }}>
      <View class="min-w-0 flex-1 flex-row gap-2.5">
        <View class="w-[3px] rounded-full bg-foreground" />
        <View class="min-w-0 flex-1 py-0.5"><QuoteLines reply={props.reply} lines={1} /></View>
      </View>
      <Button testID="composer-quote-remove" accessibilityLabel="Remove the quote" onPress={props.onRemove} class="size-11 items-center justify-center active:opacity-60"><Icon name="close" size={16} tone="soft" /></Button>
    </View>
  );
}

/** In the person's bubble, over their words: what they answered. A tap goes there. */
export function BubbleQuote(props: { reply: () => MessageReply; onPress?: () => void }) {
  return (
    <Button testID="bubble-quote" accessibilityLabel={`In reply to ${whose(props.reply())}: ${props.reply().words}`} disabled={!props.onPress} onPress={() => props.onPress?.()} class="mb-1.5 flex-row gap-2 active:opacity-60">
      <View class="w-[2.5px] rounded-full bg-foreground/25" />
      <QuoteLines reply={props.reply} lines={2} />
    </Button>
  );
}
