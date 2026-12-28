import { describe, expect, test } from "bun:test";
import { foldProcess, processRows, reportOf } from "./process";
import type { WorkDeliverable, WorkThreadItem } from "./thread";

const pr = (number: number, at: string): WorkDeliverable => ({ key: `pr${number}`, kind: "pull_request", name: `#${number}`, number, url: `https://github.com/o/r/pull/${number}`, at });
const base = { thread: [] as WorkThreadItem[], deliverables: [] as WorkDeliverable[], live: [] };

describe("processRows", () => {
  test("steps are rounds: the deliverables made between two steps are the later one's chips, and a running Worker closes them", () => {
    const { mode, rows } = processRows({
      ...base, created: "2026-12-08T05:48:00Z",
      shown: { line: "运维层与 SDK 验证进行中", steps: [
        { at: "2026-12-08T11:00:00Z", kind: "delivered", text: "#74 合并，#103 #104 等审", session_id: "mh-1" },
        { at: "2026-12-08T15:49:00Z", kind: "sent_back", text: "四个 PR 合并", note: "报价返回 503", session_id: "mh-1" },
      ] },
      deliverables: [pr(74, "2026-12-08T10:00:00Z"), pr(125, "2026-12-08T15:00:00Z"), pr(127, "2026-12-08T15:30:00Z"), pr(1, "2026-12-08T04:00:00Z")],
      live: [{ session: "mh-1", since: Date.parse("2026-12-09T01:19:00Z"), name: "Auditor" }],
    });
    expect(mode).toBe("steps");
    expect(rows.map((r) => r.type)).toEqual(["round", "round", "live"]);
    const [first, second, live] = rows;
    if (first!.type !== "round" || second!.type !== "round" || live!.type !== "live") throw new Error("shape");
    expect(first.chips.map((c) => c.key)).toEqual(["pr74"]);
    expect(second.chips.map((c) => c.key)).toEqual(["pr125", "pr127"]);
    expect(second.from).toBe(first.at);
    expect(second.note).toBe("报价返回 503");
    // One Worker on it: its row says where the Work stands, as the judge wrote it.
    expect(live.text).toBe("运维层与 SDK 验证进行中");
  });

  test("several Workers on it: each running row names its Worker, not the one line", () => {
    const { rows } = processRows({ ...base, shown: { line: "x y z w", steps: [{ at: "2026-12-08T11:00:00Z", kind: "delivered", text: "第一轮完成" }] }, live: [{ session: "a", name: "A" }, { session: "b", name: "B" }] });
    expect(rows.filter((r) => r.type === "live").map((r) => (r.type === "live" ? r.text : ""))).toEqual(["A", "B"]);
  });

  test("a step with an unknown kind or no text is no round", () => {
    const { mode, rows } = processRows({ ...base, shown: { steps: [{ at: "2026-12-08T11:00:00Z", kind: "chatting", text: "随便" }, { at: "2026-12-08T11:05:00Z", kind: "delivered", text: "" }] } });
    expect(mode).toBe("lines");
    expect(rows).toEqual([]);
  });

  test("a Work judged before steps falls back to its thread: what you said, each delivery with its files, the judge's lines without the repeats, how it ended", () => {
    const thread: WorkThreadItem[] = [
      { id: "p1", kind: "person", at: "2026-12-08T05:46:00Z", text: "全方位补齐" },
      { id: "j1", kind: "dispatch", at: "2026-12-08T05:48:00Z", session_id: "mh-1", name: "W" },
      { id: "j2", kind: "dispatch", at: "2026-12-08T06:00:00Z", session_id: "mh-1", name: "W" },
      { id: "w1", kind: "worker", at: "2026-12-08T09:00:00Z", session_id: "mh-1", state: "done", text: "S8 done: #90 merged", files: ["pr90"] },
      { id: "u1", kind: "updates", at: "2026-12-08T09:30:00Z", lines: [
        { at: "2026-12-08T09:10:00Z", text: "9条路由已跑通，浏览器验证等 CI" },
        { at: "2026-12-08T09:20:00Z", text: "九条路由已在 fork 跑通；浏览器验证已合并" },
        { at: "2026-12-08T09:30:00Z", text: "S1 套件未翻绿" },
      ] },
      { id: "q1", kind: "question", at: "2026-12-08T10:00:00Z", text: "A 还是 B？", answer: "A" },
      { id: "s1", kind: "system", at: "2026-12-08T11:00:00Z", state: "done" },
      { id: "b1", kind: "brain", at: "2026-12-08T11:01:00Z", text: "Brain's words are not in the process" },
    ];
    const { mode, rows } = processRows({ ...base, thread, deliverables: [pr(90, "2026-12-08T08:59:00Z")] });
    expect(mode).toBe("lines");
    // The three judge lines are a run: only the newest stands.
    expect(rows.map((r) => (r.type === "line" ? r.what : r.type))).toEqual(["you", "started", "delivered", "status", "answer", "closed"]);
    expect(rows.find((r) => r.type === "line" && r.what === "status")).toMatchObject({ text: "S1 套件未翻绿" });
    expect(rows.find((r) => r.type === "line" && r.what === "delivered")).toMatchObject({ chips: [{ key: "pr90" }] });
  });

  test("with its Worker running, the judge's newest line is the running row's text and not also a line above it (owner 12-17)", () => {
    const now = "网页端已完成；手机端标题代码已写，正在跑检查和测试。";
    const thread: WorkThreadItem[] = [
      { id: "j1", kind: "dispatch", at: "2026-12-17T04:35:00Z", session_id: "mh-1", name: "W" },
      { id: "u1", kind: "updates", at: "2026-12-17T04:47:00Z", lines: [{ at: "2026-12-17T04:47:00Z", text: now }] },
    ];
    const { rows } = processRows({ ...base, thread, shown: { line: now }, live: [{ session: "mh-1", name: "W" }] });
    expect(rows.map((r) => (r.type === "line" ? r.what : r.type))).toEqual(["started", "live"]);
    expect(rows.filter((r) => r.type !== "round" && r.text === now)).toHaveLength(1);
    // A line the running row does not repeat stays.
    const other = processRows({ ...base, thread, shown: { line: "已转去跑测试" }, live: [{ session: "mh-1", name: "W" }] });
    expect(other.rows.map((r) => (r.type === "line" ? r.what : r.type))).toEqual(["started", "status", "live"]);
  });
});

describe("foldProcess", () => {
  test("what Brain wrote on where the Work stands is among the rounds and the lines; its messages to the person are not", () => {
    const at = (minute: number) => `2026-12-28T09:${String(minute).padStart(2, "0")}:00.000Z`;
    const thread: WorkThreadItem[] = [
      { id: "b1", kind: "brain", at: at(5), text: "Sent back for the missing test.", state: "progress" },
      { id: "b2", kind: "brain", at: at(8), text: "The upload limit is live." },
      { id: "b3", kind: "brain", at: at(20), text: "The reviewer has it.", state: "progress" },
    ];
    const read = (steps?: { at: string; kind: "sent_back"; text: string }[]) =>
      processRows({ shown: steps ? ({ steps } as never) : undefined, thread, deliverables: [], live: [] }).rows.map((row) => `${row.type}:${row.type === "live" ? "" : row.text}`);
    expect(read()).toEqual(["line:Sent back for the missing test.", "line:The reviewer has it."]);
    expect(read([{ at: at(10), kind: "sent_back", text: "First version" }])).toEqual(["line:Sent back for the missing test.", "round:First version", "line:The reviewer has it."]);
  });

  test("a short Process shows whole; a long one keeps the newest two rounds (four lines) and folds the rest under Earlier", () => {
    const rows = (n: number) => Array.from({ length: n }, (_, i) => i);
    expect(foldProcess(rows(4), "steps")).toEqual({ earlier: [], recent: [0, 1, 2, 3] });
    expect(foldProcess(rows(17), "steps")).toEqual({ earlier: rows(15), recent: [15, 16] });
    expect(foldProcess(rows(8), "lines").earlier).toEqual([]);
    expect(foldProcess(rows(16), "lines").recent).toEqual([12, 13, 14, 15]);
  });
});

describe("reportOf", () => {
  const thread: WorkThreadItem[] = [
    { id: "w1", kind: "worker", at: "2026-12-08T09:00:00Z", session_id: "mh-1", state: "done", text: "first report" },
    { id: "w2", kind: "worker", at: "2026-12-08T11:00:00Z", session_id: "mh-1", state: "done", text: "second report" },
    { id: "w3", kind: "worker", at: "2026-12-08T11:01:00Z", session_id: "mh-2", state: "done", text: "other Worker's" },
  ];
  test("a round shows the last report of its Worker made inside it; a delivery line its own", () => {
    const round = (at: string, from?: string) => ({ type: "round" as const, id: "s", at: Date.parse(at), from: from ? Date.parse(from) : undefined, kind: "delivered" as const, text: "x", session: "mh-1", chips: [] });
    expect(reportOf(round("2026-12-08T11:02:00Z", "2026-12-08T09:30:00Z"), thread)?.id).toBe("w2");
    expect(reportOf(round("2026-12-08T09:05:00Z"), thread)?.id).toBe("w1");
    expect(reportOf(round("2026-12-08T08:00:00Z"), thread)).toBeUndefined();
    expect(reportOf({ type: "line", id: "w2", at: 0, what: "delivered", chips: [] }, thread)?.id).toBe("w2");
    expect(reportOf({ type: "line", id: "x", at: 0, what: "status", text: "t", chips: [] }, thread)).toBeUndefined();
  });
});
