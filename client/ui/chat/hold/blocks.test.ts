import { describe, expect, test } from "nsh/test";
import { createSelectBlocks } from "./blocks";

// What NSH's phones say of a selection (`onSelectionChange`), as Holdable passes it on.
const box = (y = 100) => ({ origin: { x: 10, y }, size: { width: 200, height: 20 } });
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

async function taken() {
  const blocks = createSelectBlocks(() => true);
  const node = { measure: async () => ({ pagePosition: { x: 0, y: 0 }, bounds: { origin: { x: 0, y: 0 }, size: { width: 200, height: 20 } } }) };
  blocks.add({ node: node as never });
  await blocks.take(node as never, { x: 5, y: 5 });
  blocks.heard({ text: "the block", dragging: false, pageBounds: box() });
  return blocks;
}

describe("the rest of a piece comes back once an end of its block's selection is drawn", () => {
  test("not as it is made, nor while an end is held still, nor as the thread scrolls under it", async () => {
    const blocks = await taken();
    await wait(20);
    expect(blocks.alone()).toBe(true);
    blocks.heard({ text: "the block", dragging: true, pageBounds: box() });
    const marks = new Set<string>();
    for (let i = 0; i < 6; i++) {
      await wait(40);
      marks.add(blocks.mark());
    }
    // The question is put again and again, and nothing said back.
    expect([...marks].sort()).toEqual([",", "."]);
    blocks.heard({ text: "the block", dragging: true, pageBounds: box(80) });
    await wait(20);
    expect(blocks.alone()).toBe(true);
    // Let go where it was: no more questions.
    blocks.heard({ text: "the block", dragging: false, pageBounds: box(80) });
    await wait(80);
    const mark = blocks.mark();
    await wait(120);
    expect(blocks.mark()).toBe(mark);
    expect(blocks.alone()).toBe(true);
  });

  test("an end drawn away from it: the same words, said again in the same place", async () => {
    const blocks = await taken();
    blocks.heard({ text: "the block", dragging: true, pageBounds: box() });
    blocks.heard({ text: "the block", dragging: true, pageBounds: box() });
    await wait(20);
    expect(blocks.alone()).toBe(false);
    expect(blocks.mark()).toBe("..");
  });

  test("an end drawn into it: other words", async () => {
    const blocks = await taken();
    blocks.heard({ text: "the bl", dragging: true, pageBounds: box() });
    await wait(20);
    expect(blocks.alone()).toBe(false);
  });
});
