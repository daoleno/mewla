// For `nsh test` only (chat/StreamBudget.test.tsx): a 12 KB reply typed out 8 characters a frame through the parse a
// streaming reply uses (core/timeline/streamParse.ts), timed in NSH's own engine. It shows its numbers as texts.
import { mount, Text, View } from "nsh";
import { TextView } from "nsh/base";
import type { MarkDocument } from "../../core/history/mark";
import { createStreamParser } from "../../core/timeline/streamParse";

const paragraph = (index: number) =>
  `Paragraph ${index} explains one more step of the change, with \`code\`, a [link](https://example.com/${index}) and some **bold** words to read through.`;
const reply = Array.from({ length: 105 }, (_, index) =>
  index % 10 === 9 ? "```ts\nconst answer = compute(" + index + ");\n\nexport default answer;\n```" : index % 7 === 6 ? `- item ${index}\n- item ${index + 1}` : paragraph(index),
).join("\n\n");

const parseWhole = (text: string) => TextView.parse(text, { streaming: true }) as unknown as MarkDocument;

function measure(parse: (text: string) => MarkDocument): { average: number; blocks: number } {
  let total = 0;
  let frames = 0;
  for (let end = 8; end <= reply.length; end += 8) {
    const started = Date.now();
    parse(reply.slice(0, end));
    total += Date.now() - started;
    frames++;
  }
  return { average: total / frames, blocks: parse(reply).blocks.length };
}

const split = measure(createStreamParser(parseWhole));
const whole = measure(parseWhole);

// The same blocks as a whole parse at every frame (a frame's tail may differ only in the block still arriving).
let differ = 0;
const check = createStreamParser(parseWhole);
for (let end = 8; end <= reply.length; end += 8) {
  const text = reply.slice(0, end);
  if (JSON.stringify(check(text).blocks) !== JSON.stringify(parseWhole(text).blocks)) differ++;
}

mount(() => (
  <View>
    <Text testID="length">{`length ${reply.length}`}</Text>
    <Text testID="split">{`split ${split.average.toFixed(2)} ${split.blocks}`}</Text>
    <Text testID="whole">{`whole ${whole.average.toFixed(2)} ${whole.blocks}`}</Text>
    <Text testID="differ">{`differ ${differ}`}</Text>
  </View>
));
