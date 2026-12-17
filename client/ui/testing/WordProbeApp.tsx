import { host, mount, Text, View } from "nsh";

// Each word at its own size and weight on a line of its own, as wide as the word alone: a test reads how wide the word
// needs to be (more/settings/SettingsWrap.test.tsx), the least a row's label may be given before it breaks inside it.
const { words } = host.params as { words: Array<{ text: string; size: number; weight: number; spacing: number }> };
mount(() => (
  <View class="flex-1 items-start bg-background p-4">
    {words.map((word, i) => <Text testID={`word-${i}`} class={word.weight >= 700 ? "font-bold" : word.weight >= 500 ? "font-semibold" : "font-normal"} style={{ fontSize: word.size, letterSpacing: word.spacing, numberOfLines: 1, textOverflow: "clip" }}>{word.text}</Text>)}
  </View>
));
