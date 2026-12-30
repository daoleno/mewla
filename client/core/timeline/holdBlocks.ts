/**
 * A held piece's document cut into the blocks Select text takes one of (owner 12-30: the block the finger is on, not
 * the whole piece): a paragraph, a list line, a heading, a code block, a table, a formula. Each becomes a custom node
 * around itself, which the app draws as a view of its own, the lists and quotes around it as they were.
 */
import type { MarkBlock, MarkDocument } from "../history/mark";
import { WORK_HEADER } from "./workHeaders";

export const HOLD_BLOCK = "hold-block";

// NSH's text view's own numbers (0.11.1, text_view/view.rs): a heading's room above it is its margin, less the gap
// between two blocks, and none as the first. Alone in its view it is the first, so the room is given back to it.
const BODY = 15;
const GAP = BODY * 0.75;
const HEADINGS = [{ size: 27, above: 1.1 }, { size: 20, above: 1.6 }, { size: 17, above: 1.4 }, { size: BODY, above: 1.4 }] as const;
const AFTER_HEADING = 0.6;

/** The room above heading `level` after `before`, in points. */
export function headingRoom(level: number, before: MarkBlock | undefined): number {
  if (!before) return 0;
  const heading = HEADINGS[Math.min(level, HEADINGS.length) - 1]!;
  return Math.max(heading.size * (before.type === "heading" ? AFTER_HEADING : heading.above) - GAP, 0);
}

/** Whether a paragraph holds words, and not pictures alone. */
function hasWords(block: MarkBlock): boolean {
  return (block.content ?? []).some((node) => node.type !== "image" && node.type !== "break" && (node.type !== "text" || Boolean(node.text?.trim())));
}

function cut(blocks: MarkBlock[]): MarkBlock[] {
  return blocks.map((block, index): MarkBlock => {
    const around = (room = 0): MarkBlock => ({ type: "custom", name: HOLD_BLOCK, ...(room ? { attributes: { room: String(room) } } : {}), children: [block] });
    switch (block.type) {
      case "paragraph":
        return hasWords(block) ? around() : block;
      case "heading":
        return around(headingRoom(Number(block.level), blocks[index - 1]));
      case "codeBlock":
      case "table":
      case "math":
        return around();
      case "custom":
        return block.name === WORK_HEADER ? around() : block;
      case "list":
        return { ...block, items: (block.items ?? []).map((item) => ({ ...item, children: cut(item.children) })) };
      case "blockquote":
      case "details":
        return { ...block, children: cut(block.children ?? []) };
      default:
        return block;
    }
  });
}

export function holdBlocks<T extends MarkDocument>(document: T): T {
  return { ...document, blocks: cut(document.blocks) };
}
