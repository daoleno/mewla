import { describe, expect, test } from "bun:test";
import { CLIPBOARD_MAX, clipboardHello, clipboardPieces, ClipboardReader, type ClipboardContent } from "./clipboardWire";

const through = (content: ClipboardContent) => {
  const reader = new ClipboardReader();
  const got = clipboardPieces(content).map((piece) => reader.take(piece));
  expect(got.slice(0, -1).every((g) => g === null)).toBe(true);
  return got.at(-1);
};

describe("a clipboard on the input channel", () => {
  test("text arrives whole in any language (2026-12-23: 你好 was dropped)", () => {
    expect(through({ text: "你好 hi 👋\nline" })).toEqual({ text: "你好 hi 👋\nline" });
  });
  test("a picture goes in pieces every WebRTC stack takes", () => {
    const png = new Uint8Array(100_000).map((_, i) => i % 251);
    const pieces = clipboardPieces({ png });
    expect(pieces.length).toBe(7);
    expect(Math.max(...pieces.map((p) => p.length))).toBeLessThanOrEqual(16 * 1024 + 8);
    expect(through({ png })).toEqual({ png });
  });
  test("the bytes the computer reads: 248, first and last, kind, length", () => {
    expect([...clipboardPieces({ text: "hi" })[0]]).toEqual([248, 3, 1, 0, 0, 0, 0, 2, 104, 105]);
    expect([...clipboardHello()]).toEqual([248, 3, 0, 0, 0, 0, 0, 0]);
  });
  test("nothing, or more than a clipboard may hold, is not sent", () => {
    expect(clipboardPieces({ text: "" })).toEqual([]);
    expect(clipboardPieces({ png: new Uint8Array(CLIPBOARD_MAX + 1) })).toEqual([]);
  });
  test("a piece out of place, cut short or of another message leaves nothing half done", () => {
    const reader = new ClipboardReader();
    const [first, second] = clipboardPieces({ text: "x".repeat(20_000) });
    expect(reader.take(second)).toBeNull();
    expect(reader.take(first.subarray(0, 100))).toBeNull();
    expect(reader.take(new Uint8Array([4, 1, 0, 0, 0, 0, 0, 97]))).toBeNull();
    reader.take(first);
    expect(reader.take(second)).toEqual({ text: "x".repeat(20_000) });
  });
});
