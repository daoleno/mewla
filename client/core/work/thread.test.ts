import { describe, expect, test } from "bun:test";
import {
  briefLine, deliverableName, deliverablePictures, deliverableType, lastWorkerResult, parseWorkDeliverables, parseWorkThread, pullRequestChip, pullRequestRepo,
  pullRequestState, splitDeliverables, workThreadRows, type WorkDeliverable, type WorkThreadRow,
} from "./thread";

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

  test("another computer's file has only its path there; nothing it carries is ever a path here", () => {
    const out = parseWorkDeliverables([
      { key: "computer:m1:/w/R.md", kind: "document", remote_path: "/w/R.md", name: "R.md", at: "t", computer: "m1", computer_name: "Lab-Mini" },
      { key: "computer:name:Old:/w/a.png", kind: "image", remote_path: "/w/a.png", name: "a.png", at: "t", computer_name: "Old" },
      // A path beside a computer (no path there): left out, never opened here.
      { key: "computer:m1:/w/odd.md", kind: "document", path: "/w/odd.md", name: "odd.md", at: "t", computer: "m1" },
      { key: "computer:m1:/w/b.png", kind: "image", path: "/w/b.png", remote_path: "/w/b.png", images: ["/w/c.png"], workspace_path: "b.png", name: "b.png", at: "t", computer: "m1" },
      { key: "/w/here.png", kind: "image", path: "/w/here.png", name: "here.png", at: "t" },
    ]);
    expect(out.map((d) => d.key)).toEqual(["computer:m1:/w/R.md", "computer:name:Old:/w/a.png", "computer:m1:/w/b.png", "/w/here.png"]);
    expect(out.slice(0, 3).every((d) => d.path === undefined && d.images === undefined && d.workspace_path === undefined && d.remote_path)).toBe(true);
    expect(deliverablePictures(out).map((p) => p.src)).toEqual(["/w/here.png"]);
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

const ids = (rows: WorkThreadRow[]) => rows.map((r) => (r.type === "day" ? r.key : r.type === "quiet" ? `${r.id}=${r.count}` : `${r.item.id}${r.follows ? "+" : ""}`));

describe("workThreadRows", () => {
  const items = parseWorkThread([
    { id: "1", kind: "person", at: "2026-12-07T10:00:00Z", text: "a" },
    { id: "2", kind: "brain", at: "2026-12-07T11:00:00Z", text: "b" },
    { id: "3", kind: "worker", at: "2026-12-08T09:00:00Z", text: "c" },
    { id: "4", kind: "system", at: "2026-12-08T10:00:00Z", text: "done" },
  ]);
  const day = (at: string) => at.slice(0, 10);

  test("marks each day once when the thread spans days", () => {
    const { earlier, rows } = workThreadRows(items, day);
    expect(earlier).toBe(0);
    expect(ids(rows)).toEqual(["2026-12-07", "1", "2", "2026-12-08", "3", "4"]);
  });

  test("one day has no day marker", () => {
    const { rows } = workThreadRows(items.slice(2), day);
    expect(ids(rows)).toEqual(["3", "4"]);
  });

  test("folds the older items behind a count", () => {
    const { earlier, rows } = workThreadRows(items, day, { shown: 3 });
    expect(earlier).toBe(1);
    expect(ids(rows)).toEqual(["2026-12-07", "2", "2026-12-08", "3", "4"]);
  });

  test("consecutive quiet items are one line counting every update; a lone one stays itself", () => {
    const at = "2026-12-08T09:00:00Z";
    const thread = parseWorkThread([
      { id: "d", kind: "dispatch", at, text: "# Brief" },
      { id: "u", kind: "updates", at, lines: [{ at, text: "x" }, { at, text: "y" }] },
      { id: "b1", kind: "brain", at, text: "one" },
      { id: "b2", kind: "brain", at, text: "two" },
      { id: "s", kind: "system", at, state: "stopped" },
      { id: "w", kind: "worker", at, text: "result" },
      { id: "u2", kind: "updates", at, lines: [{ at, text: "z" }] },
      { id: "s2", kind: "system", at, state: "done" },
    ]);
    const { rows } = workThreadRows(thread, day);
    expect(ids(rows)).toEqual(["quiet:d=3", "b1", "b2+", "s", "w", "quiet:u2=2"]);
    // The page's top shows the result: the thread leaves it out, and what was around it joins up.
    expect(ids(workThreadRows(thread, day, { hide: "w" }).rows)).toEqual(["quiet:d=3", "b1", "b2+", "quiet:s=3"]);
    // The window counts lines drawn; what it folds counts items.
    const shown = workThreadRows(thread, day, { shown: 2 });
    expect(ids(shown.rows)).toEqual(["w", "quiet:u2=2"]);
    expect(shown.earlier).toBe(5);
  });
});

test("lastWorkerResult is the newest Worker report with words", () => {
  const at = "t";
  const thread = parseWorkThread([
    { id: "w1", kind: "worker", at, text: "first" },
    { id: "w2", kind: "worker", at, text: "second" },
    { id: "w3", kind: "worker", at, text: " " },
    { id: "b", kind: "brain", at, text: "ok" },
  ]);
  expect(lastWorkerResult(thread)?.id).toBe("w2");
  expect(lastWorkerResult([])).toBeUndefined();
});

describe("pull requests in the row", () => {
  const pr = (number: number, state?: string, repo = "o/0g-pay-settlement"): WorkDeliverable => ({ key: `pr${number}`, kind: "pull_request", url: `https://github.com/${repo}/pull/${number}`, name: `#${number}`, number, repo, state, at: "t" });

  test("are one chip that says how many and their state", () => {
    expect(pullRequestChip([pr(12, "merged")])).toBe("PR #12 · merged");
    expect(pullRequestChip([pr(1, "merged"), pr(2, "MERGED"), pr(3, "merged")])).toBe("3 PRs · merged");
    expect(pullRequestChip([pr(1, "merged"), pr(2, "open"), pr(3, "merged")])).toBe("3 PRs · 2 merged, 1 open");
    expect(pullRequestChip([pr(1), pr(2)])).toBe("2 PRs");
    expect(pullRequestChip([pr(1, "merged"), pr(2)])).toBe("2 PRs · 1 merged");
  });

  test("name their repository only when the list spans several and it is not the Work's project", () => {
    const mixed = [pr(1), pr(2, "open", "o/perpetuo")];
    expect(pullRequestRepo(mixed[0]!, mixed, "0G-Pay-Settlement")).toBeUndefined();
    expect(pullRequestRepo(mixed[1]!, mixed, "0g-pay-settlement")).toBe("perpetuo");
    expect(pullRequestRepo(mixed[0]!, mixed, undefined)).toBe("0g-pay-settlement");
    // One repository for all: no row repeats it.
    expect(pullRequestRepo(pr(1), [pr(1), pr(2)], undefined)).toBeUndefined();
  });

  test("leave the files apart, in their order", () => {
    const file: WorkDeliverable = { key: "f", kind: "document", path: "/w/RESULT.md", name: "RESULT.md", title: "Shipped", at: "t" };
    expect(splitDeliverables([pr(1), file, pr(2)])).toEqual({ prs: [pr(1), pr(2)], files: [file] });
    expect(deliverableName(file)).toBe("Shipped");
    expect(deliverableName({ key: "p", kind: "page", url: "https://example.com/a/", name: "x", at: "t" })).toBe("example.com/a");
  });
});
