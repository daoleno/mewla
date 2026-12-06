// For `nsh test` only (chat/StreamBudget.test.tsx): a 12 KB reply typed out 8 characters a frame through the parse a
// streaming reply uses (core/timeline/streamParse.ts), timed in NSH's own engine. It shows its numbers as texts.
import { mount, signal, Text, View } from "nsh";
import { TextView } from "nsh/base";
import type { MarkDocument } from "../../core/history/mark";
import { createStreamParser } from "../../core/timeline/streamParse";

const paragraph = (index: number) =>
  `Paragraph ${index} explains one more step of the change, with \`code\`, a [link](https://example.com/${index}) and some **bold** words to read through.`;
const reply = Array.from({ length: 105 }, (_, index) =>
  index % 10 === 9 ? "```ts\nconst answer = compute(" + index + ");\n\nexport default answer;\n```" : index % 7 === 6 ? `- item ${index}\n- item ${index + 1}` : paragraph(index),
).join("\n\n");

const parseWhole = (text: string) => TextView.parse(text, { streaming: true }) as unknown as MarkDocument;

const FRAMES_PER_CALL = 100;
// The app draws first, then measures a hundred frames per call: one long call would be cut off by NSH's 2 s budget, and
// `nsh test` waits only 5 s for a first draw (a hosted runner took longer for the whole measure).
const nextCall = () => new Promise<void>((resolve) => setTimeout(resolve, 0));
const ends = Array.from({ length: Math.floor(reply.length / 8) }, (_, index) => (index + 1) * 8);

async function measure(parse: (text: string) => MarkDocument): Promise<{ average: number; blocks: number }> {
  let total = 0;
  for (let at = 0; at < ends.length; at += FRAMES_PER_CALL) {
    for (const end of ends.slice(at, at + FRAMES_PER_CALL)) {
      const started = Date.now();
      parse(reply.slice(0, end));
      total += Date.now() - started;
    }
    await nextCall();
  }
  return { average: total / ends.length, blocks: parse(reply).blocks.length };
}

// The same blocks as a whole parse at every frame (a frame's tail may differ only in the block still arriving).
async function differing(): Promise<number> {
  let differ = 0;
  const check = createStreamParser(parseWhole);
  for (let at = 0; at < ends.length; at += FRAMES_PER_CALL) {
    for (const end of ends.slice(at, at + FRAMES_PER_CALL)) {
      const text = reply.slice(0, end);
      if (JSON.stringify(check(text).blocks) !== JSON.stringify(parseWhole(text).blocks)) differ++;
    }
    await nextCall();
  }
  return differ;
}

const result = signal<{ split: { average: number; blocks: number }; whole: { average: number; blocks: number }; differ: number } | null>(null);
void (async () => {
  const split = await measure(createStreamParser(parseWhole));
  const whole = await measure(parseWhole);
  result.set({ split, whole, differ: await differing() });
})();

mount(() => (
  <View>
    <Text testID="length">{`length ${reply.length}`}</Text>
    <If when={result()}>
      <Text testID="split">{`split ${result()!.split.average.toFixed(2)} ${result()!.split.blocks}`}</Text>
      <Text testID="whole">{`whole ${result()!.whole.average.toFixed(2)} ${result()!.whole.blocks}`}</Text>
      <Text testID="differ">{`differ ${result()!.differ}`}</Text>
    </If>
  </View>
));
