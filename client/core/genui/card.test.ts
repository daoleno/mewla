import { describe, expect, test } from "bun:test";
import {
  cardActionMessage,
  cardBlockClosed,
  cardErrorMessage,
  cardId,
  cardMessageWords,
  cardThread,
  cardTitle,
  isCardLanguage,
  readCardAction,
  readCardError,
  sameCardThread,
  withoutCardCode,
} from "./card";

const SOURCE = `// Split the bill
import { Text } from "nsh";
export default () => <Text>Hi</Text>;`;

describe("cards in replies", () => {
  test("a card's id is its source's, whatever space surrounds it", () => {
    expect(cardId(SOURCE)).toHaveLength(16);
    expect(cardId(`\n${SOURCE}\n\n`)).toBe(cardId(SOURCE));
    expect(cardId(SOURCE + " ")).toBe(cardId(SOURCE));
    expect(cardId(SOURCE.replace("Hi", "Ho"))).not.toBe(cardId(SOURCE));
  });

  test("title, language", () => {
    expect(cardTitle(SOURCE)).toBe("Split the bill");
    expect(cardTitle("import x")).toBe("");
    expect(isCardLanguage("mewla-ui")).toBe(true);
    expect(isCardLanguage(" Mewla-UI ")).toBe(true);
    expect(isCardLanguage("tsx")).toBe(false);
  });

  test("a press is the person's message: the label they see, the values the agent reads", () => {
    const body = cardActionMessage({ card: "abc", label: "Book 19:00", context: { time: "19:00" } });
    expect(body.startsWith("Book 19:00\n\n```mewla-ui-action\n")).toBe(true);
    expect(readCardAction(body)).toEqual({ card: "abc", label: "Book 19:00", context: { time: "19:00" } });
    expect(cardMessageWords(body)).toBe("Book 19:00");
    expect(readCardAction("Book 19:00")).toBeNull();
    expect(cardMessageWords("plain words")).toBe("plain words");
  });

  test("an error goes to the agent with the compiler's words and shows as a short note", () => {
    const body = cardErrorMessage({ card: "abc", title: "Split the bill", kind: "compile", message: "  x Unexpected token\n   ,----" });
    expect(body).toContain('The card "Split the bill" did not compile');
    expect(body).toContain("mewla ui check FILE");
    expect(body).toContain("x Unexpected token");
    expect(readCardError(body)).toEqual({ card: "abc", kind: "compile" });
    expect(cardMessageWords(body)).toBe("Sent the card's error to the agent");
  });

  test("the thread holds each card's last press and the cards whose error was reported", () => {
    const items = [
      { type: "message", role: "assistant", body: "```mewla-ui\n" + SOURCE + "\n```" },
      { type: "message", role: "user", body: cardActionMessage({ card: "a", label: "One", context: {} }) },
      { type: "message", role: "user", body: cardActionMessage({ card: "a", label: "Two", context: { n: 2 } }) },
      { type: "message", role: "user", body: cardErrorMessage({ card: "b", title: "", kind: "runtime", message: "boom" }) },
      { type: "message", role: "assistant", body: cardActionMessage({ card: "c", label: "Not the person's", context: {} }) },
    ];
    const thread = cardThread(items);
    expect(thread.answers.get("a")?.label).toBe("Two");
    expect(thread.answers.has("c")).toBe(false);
    expect([...thread.reported]).toEqual(["b"]);
    expect(sameCardThread(thread, cardThread(items))).toBe(true);
    expect(sameCardThread(thread, cardThread(items.slice(0, 2)))).toBe(false);
  });

  test("a block is whole once its closing fence arrives, though the reply streams on", () => {
    const open = "Here:\n\n```mewla-ui\n" + SOURCE;
    expect(cardBlockClosed(open, SOURCE)).toBe(false);
    expect(cardBlockClosed(open + "\n```", SOURCE)).toBe(true);
    expect(cardBlockClosed(open + "\n```\nMore words", SOURCE)).toBe(true);
  });

  test("where a card cannot be drawn, its title stands for it", () => {
    expect(withoutCardCode("Try this:\n\n```mewla-ui\n" + SOURCE + "\n```\nDone.")).toBe("Try this:\n\n[Card: Split the bill]\nDone.");
    expect(withoutCardCode("no cards")).toBe("no cards");
  });
});

describe("answers and their blocks while a reply streams", () => {
  test("an answer is named by its first heading; a module still by its comment", async () => {
    const { cardTitle, isCardAnswer } = await import("./card");
    expect(cardTitle("# Savings plan\nWords.\n<Slider />")).toBe("Savings plan");
    expect(isCardAnswer("# Plan\n<Chart />")).toBe(true);
    expect(isCardAnswer("import { Text } from \"nsh\";\nexport default () => null;")).toBe(false);
    expect(cardTitle("// Old\nimport { Text } from \"nsh\";")).toBe("Old");
    expect(cardTitle("import x from \"y\";\n# Not a title")).toBe("");
  });
  test("a reply's card blocks in order, the last open while it is written; a block found by its code", async () => {
    const { cardBlocks, cardOrdinal } = await import("./card");
    const text = "Hi\n```mewla-ui\n# One\n<A />\n```\nMiddle\n```js\nx\n```\n```mewla-ui\n# Two\n<B";
    expect(cardBlocks(text)).toEqual([{ code: "# One\n<A />", closed: true }, { code: "# Two\n<B", closed: false }]);
    expect(cardOrdinal(text, "# One\n<A />")).toBe(0);
    expect(cardOrdinal(text, "# Two")).toBe(1);
    expect(cardOrdinal(text, "# Two\n<B")).toBe(1);
    expect(cardOrdinal(text, "nothing")).toBe(-1);
  });
});
