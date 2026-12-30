import { host, mount, signal, Text, View, type JSX } from "nsh";
import { Button, TextView, type TextViewDocument } from "nsh/base";
import { holdBlocks, HOLD_BLOCK } from "../../core/timeline/holdBlocks";
import type { MarkDocument } from "../../core/history/mark";
import { HeldBlocks, SelectBlock } from "../chat/hold/blocks";
import { Holdable, TextSelects } from "../chat/hold/Holdable";
import { createHoldLayer } from "../chat/hold/layer";
import { LinkedText } from "../chat/LinkedText";
import { createReplyLinks } from "../chat/chatFileLinks";

// One held piece alone, drawn as a reply is (chat/Timeline.tsx): what the system's selection holds is read back through
// its menu's words, which no headless key press reaches on a phone (chat/SelectText.test.tsx).
const { markdown } = host.params as { markdown: string };
const layer = createHoldLayer();
// An `ask` fence stands for a card in the reply: its words are a text of its own, as an ask's question is.
const linkify = createReplyLinks(() => null);
const read = signal("");
let words = () => "";

function Piece() {
  const blocks = HeldBlocks();
  const selects = TextSelects();
  const drawn = (document: () => TextViewDocument, selectable: () => boolean): JSX.Element => (
    <TextView document={document()} selectable={selectable()}
      renderCodeBlock={(block) => <If when={block.language === "ask"} else={<Text>{block.code}</Text>}><LinkedText text={block.code} links={{ linkify: (text) => linkify(text, false), openLink: () => {} }} /></If>}
      renderCustom={(node) => node.name === HOLD_BLOCK ? <SelectBlock>{drawn(() => ({ blocks: node.children ?? [] }), () => false)}</SelectBlock> : <View />} />
  );
  const document = () => {
    const parsed = TextView.parse(markdown, null) as unknown as MarkDocument;
    return (blocks?.choosing() ? holdBlocks(parsed) : parsed) as unknown as TextViewDocument;
  };
  return drawn(document, () => selects() && !blocks?.choosing());
}

mount(() => (
  <View class="flex-1 bg-background p-4">
    <Button testID="read" onPress={() => read.set(words())}><Text>Read</Text></Button>
    <Text testID="read-words">{read()}</Text>
    <Holdable layer={layer} id={() => "piece"} side="start" bare rows={() => [{ id: "select", label: "Select text", icon: "text", onPress: () => layer.select("piece") }]}
      selectionMenu={(picked) => {
        words = picked;
        return [];
      }} render={() => <Piece />} />
    <layer.Layer />
  </View>
));
