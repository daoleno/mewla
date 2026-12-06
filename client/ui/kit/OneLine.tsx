import { computed, signal, Text, View } from "nsh";
import { wordCut } from "../../core/text/wordCut";

/** "…" at each text size, a little over its advance in the app's fonts. */
const ELLIPSIS_WIDTH = { body: 18, sub: 16, small: 14 } as const;

/**
 * One line of text that, cut, ends after a whole word: "Cache layer for the…", never "for the …" or "14-…" (NSH draws the
 * platform's cut, which lands where the width runs out; core/text/wordCut.ts). An unseen copy laid out without the cut
 * gives the first line's words. Screen readers read the whole text. Its box takes its width from the row (flex-1, a
 * width), never from its text: a box that shrank to the cut would be cut again.
 */
export function OneLine(props: { text: () => string; class: string; size: keyof typeof ELLIPSIS_WIDTH; testID?: string }) {
  const room = signal(0);
  const cut = signal<string | null>(null);
  const shown = computed(() => cut() ?? props.text());
  return (
    <View class="min-w-0" onLayout={(e) => room.set(e.bounds.size.width)}>
      <Text testID={props.testID} accessibilityLabel={props.text()} class={`${props.class} line-clamp-1`}>{shown()}</Text>
      <Text style={{ visibility: "hidden" }} class={`${props.class} absolute inset-x-0 top-0`}
        onTextLayout={(e) => cut.set(wordCut(e.lines.map((l) => ({ text: l.text, width: l.bounds.size.width })), room(), ELLIPSIS_WIDTH[props.size]))}>{props.text()}</Text>
    </View>
  );
}
