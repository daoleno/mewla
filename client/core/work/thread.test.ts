import { describe, expect, test } from "bun:test";
import { briefLine, deliverablePictures, deliverableType, parseWorkDeliverables, parseWorkThread, pullRequestState, workThreadRows } from "./thread";

describe("parseWorkThread", () => {
  test("keeps well-formed items and drops the rest", () => {
    const items = parseWorkThread([
      { id: "a", kind: "person", at: "2026-12-08T01:00:00Z", text: "Ship it" },
      { id: "b", kind: "mystery", at: "2026-12-08T01:01:00Z" },
      { id: "c", kind: "updates", at: "2026-12-08T01:02:00Z", lines: [] },
      { id: "d", kind: "updates", at: "2026-12-08T01:03:00Z", lines: [{ at: "2026-12-08T01:03:00Z", text: "Tests pass" }, { text: 3 }] },
      { kind: "brain", at: "2026-12-08T01:04:00Z" },
      { id: "e", kind: "question", at: "2026-12-08T01:05:00Z", text: "Which?", choices: ["A", 2, "B"], answer: "A" },
      null,
    ]);
    expect(items.map((i) => i.id)).toEqual(["a", "d", "e"]);
    expect(items[1].lines).toEqual([{ at: "2026-12-08T01:03:00Z", text: "Tests pass" }]);
    expect(items[2].choices).toEqual(["A", "B"]);
  });

  test("an older daemon's missing thread reads as none", () => {
    expect(parseWorkThread(undefined)).toEqual([]);
    expect(parseWorkDeliverables("x")).toEqual([]);
  });
});

describe("parseWorkDeliverables", () => {
  test("a link needs a web address, a file needs a path", () => {
    const out = parseWorkDeliverables([
      { key: "pr:1", kind: "pull_request", url: "https://github.com/o/r/pull/1", name: "#1", repo: "o/r", number: 1, state: "open", at: "t" },
      { key: "pr:2", kind: "pull_request", url: "javascript:alert(1)", name: "#2", at: "t" },
      { key: "f:1", kind: "image", name: "a.png", at: "t" },
      { key: "f:2", kind: "image", path: "/w/a.png", name: "a.png", at: "t" },
    ]);
    expect(out.map((d) => d.key)).toEqual(["pr:1", "f:2"]);
    expect(out[0].number).toBe(1);
  });
});

test("briefLine drops heading marks and blank lines", () => {
  expect(briefLine("\n# Mewla Work page\n\nMore")).toBe("Mewla Work page");
  expect(briefLine(undefined)).toBe("");
});

test("pullRequestState names known states only", () => {
  expect(pullRequestState("MERGED")).toBe("Merged");
  expect(pullRequestState("open")).toBe("Open");
  expect(pullRequestState("draft")).toBeUndefined();
  expect(pullRequestState(undefined)).toBeUndefined();
});

test("deliverableType says what a card is", () => {
  const base = { key: "k", at: "t" };
  expect(deliverableType({ ...base, kind: "document", name: "RESULT.md" })).toBe("Markdown");
  expect(deliverableType({ ...base, kind: "folder", name: "shots", count: 1 })).toBe("1 image");
  expect(deliverableType({ ...base, kind: "folder", name: "shots", count: 5 })).toBe("5 images");
  expect(deliverableType({ ...base, kind: "folder", name: "variants", index: true })).toBe("Page");
  expect(deliverableType({ ...base, kind: "pull_request", name: "#4", repo: "freeride-ai/perpetuo" })).toBe("perpetuo");
});

test("deliverablePictures steps through every image once, newest first", () => {
  const pictures = deliverablePictures([
    { key: "1", kind: "image", path: "/w/a.png", name: "a.png", at: "t" },
    { key: "2", kind: "folder", path: "/w/shots", name: "shots", images: ["/w/shots/b.png", "/w/a.png"], at: "t" },
    { key: "3", kind: "folder", path: "/w/site", name: "site", index: true, images: ["/w/site/c.png"], at: "t" },
    { key: "4", kind: "pull_request", url: "https://github.com/o/r/pull/1", name: "#1", at: "t" },
  ]);
  expect(pictures.map((p) => p.src)).toEqual(["/w/a.png", "/w/shots/b.png"]);
  expect(pictures[1].alt).toBe("b.png");
});

describe("workThreadRows", () => {
  const items = parseWorkThread([
    { id: "1", kind: "person", at: "2026-12-07T10:00:00Z", text: "a" },
    { id: "2", kind: "brain", at: "2026-12-07T11:00:00Z", text: "b" },
    { id: "3", kind: "worker", at: "2026-12-08T09:00:00Z", text: "c" },
    { id: "4", kind: "system", at: "2026-12-08T10:00:00Z", text: "done" },
  ]);
  const day = (at: string) => at.slice(0, 10);

  test("marks each day once", () => {
    const { earlier, rows } = workThreadRows(items, day);
    expect(earlier).toBe(0);
    expect(rows.map((r) => (r.type === "day" ? r.key : r.item.id))).toEqual(["2026-12-07", "1", "2", "2026-12-08", "3", "4"]);
  });

  test("folds the older items behind a count", () => {
    const { earlier, rows } = workThreadRows(items, day, 3);
    expect(earlier).toBe(1);
    expect(rows.map((r) => (r.type === "day" ? r.key : r.item.id))).toEqual(["2026-12-07", "2", "2026-12-08", "3", "4"]);
  });
});
