import { describe, expect, test } from "bun:test";
import type { JudgedOutcome } from "./judgedProgress";
import { closedWord, exchangeSince, outcomeLanguage, outcomeProofs, outcomeSections, workPageState, workSentence } from "./outcomes";
import type { WorkDeliverable, WorkThreadItem } from "./thread";

const zh = (states: JudgedOutcome["state"][]): JudgedOutcome[] => states.map((state, index) => ({ id: `o${index}`, text: `第 ${index} 项结局已写好`, weight: 1, state }));
const en = (states: JudgedOutcome["state"][]): JudgedOutcome[] => states.map((state, index) => ({ id: `o${index}`, text: `Outcome ${index} written`, weight: 1, state }));

describe("the Work page's sentence", () => {
  test("the five Works of the V3 mock read as it does", () => {
    expect(workSentence(zh(["todo", "done", "done", "done", "done"]), "done")).toBe("5 项里还有 1 项没做完。");
    expect(workSentence(zh(["done", "done", "todo", "todo", "todo"]), "reviewing")).toBe("5 项做完 2 项，Brain 在看结果。");
    expect(workSentence(zh(["done", "done", "done", "done", "done", "done", "doing"]), "needs")).toBe("7 项做完 6 项，剩下的等你。");
    expect(workSentence(zh(["done", "done", "done", "done", "done", "done"]), "done")).toBe("6 项全部做完。");
    expect(workSentence(zh([...Array(8).fill("done"), "doing", "doing", "todo"]), "running")).toBe("11 项做完 8 项，Worker 在做。");
  });

  test("every state says what happens now, in the outcomes' language", () => {
    const some = en(["done", "todo", "doing"]);
    expect(workSentence(some, "running")).toBe("1 of 3 done, a Worker is on it.");
    expect(workSentence(some, "with_brain")).toBe("1 of 3 done, Brain is reading your reply.");
    expect(workSentence(some, "waiting")).toBe("1 of 3 done, on hold.");
    expect(workSentence(some, "queued")).toBe("1 of 3 done, not started yet.");
    expect(workSentence(some, "snoozed")).toBe("1 of 3 done, snoozed.");
    expect(workSentence(some, "failed")).toBe("1 of 3 done, a Worker failed; Brain is on it.");
    expect(workSentence(some, "cancelled")).toBe("Cancelled with 1 of 3 done.");
    expect(workSentence(some, "done")).toBe("2 of 3 not done.");
    expect(workSentence(en(["todo", "todo"]), "running")).toBe("None of 2 done yet, a Worker is on it.");
    expect(workSentence(zh(["todo", "todo"]), "queued")).toBe("2 项都还没做完，还没开始做。");
  });

  test("all done but a question still out asks once, not for the rest", () => {
    expect(workSentence(zh(["done", "done"]), "needs")).toBe("2 项全部做完，有件事等你。");
    expect(workSentence(en(["done", "done"]), "needs")).toBe("All 2 done, one thing waits on you.");
    expect(workSentence(zh(["done", "done"]), "running")).toBe("2 项全部做完，Worker 在收尾。");
  });

  test("no outcomes, no sentence", () => {
    expect(workSentence([], "running")).toBe("");
    expect(workSentence([{ id: "a", text: " ", weight: 1, state: "done" }], "done")).toBe("");
  });

  test("the language follows the outcomes' script", () => {
    expect(outcomeLanguage(["发版说明已合入"])).toBe("zh");
    expect(outcomeLanguage(["リリースノートを書く"])).toBe("ja");
    expect(outcomeLanguage(["릴리스 노트 작성"])).toBe("ko");
    expect(outcomeLanguage(["Release notes merged, PR #12"])).toBe("en");
  });
});

describe("the Work's state from its slip", () => {
  test("each slip word and group maps to one state", () => {
    expect(workPageState({ closed: "done" })).toBe("done");
    expect(workPageState({ closed: "cancelled", label: "Needs you" })).toBe("cancelled");
    expect(workPageState({ group: "needs", label: "Needs you" })).toBe("needs");
    expect(workPageState({ group: "waiting", label: "Snoozed" })).toBe("snoozed");
    expect(workPageState({ group: "running", label: "With Brain" })).toBe("with_brain");
    expect(workPageState({ group: "running", label: "Reviewing" })).toBe("reviewing");
    expect(workPageState({ group: "back", label: "Ready" })).toBe("reviewing");
    expect(workPageState({ group: "running", label: "Failed" })).toBe("failed");
    expect(workPageState({ group: "running", label: "Running" })).toBe("running");
    expect(workPageState({ group: "queued", label: "Queued" })).toBe("queued");
    expect(workPageState({ group: "waiting", label: "Waiting" })).toBe("waiting");
  });

  test("a closed Work with an outcome unmet is Closed, not Done", () => {
    expect(closedWord(zh(["done", "todo"]))).toBe("Closed");
    expect(closedWord(zh(["done", "done"]))).toBe("Done");
    expect(closedWord([])).toBe("Done");
  });
});

describe("the outcomes list", () => {
  test("not done first, under way before not started; done folded only when many and something is open", () => {
    const list: JudgedOutcome[] = [
      { id: "a", text: "a", weight: 1, state: "todo" },
      { id: "b", text: "b", weight: 1, state: "done" },
      { id: "c", text: "c", weight: 1, state: "doing" },
    ];
    expect(outcomeSections(list)).toEqual({ open: [list[2]!, list[0]!], done: [list[1]!], fold: false });
    expect(outcomeSections(zh(["doing", "done", "done", "done", "done", "done"])).fold).toBe(true);
    expect(outcomeSections(zh(["todo", "done", "done", "done", "done"])).fold).toBe(false);
    expect(outcomeSections(zh(["done", "done", "done", "done", "done", "done"])).fold).toBe(false);
  });

  test("an outcome's proofs are the deliverables it names that the page has", () => {
    const pr: WorkDeliverable = { key: "https://github.com/a/b/pull/12", kind: "pull_request", name: "#12", number: 12, at: "2026-12-09T00:00:00Z" };
    const file: WorkDeliverable = { key: "/w/RESULT.md", kind: "document", name: "RESULT.md", path: "/w/RESULT.md", at: "2026-12-09T00:00:00Z" };
    const outcome: JudgedOutcome = { id: "a", text: "a", weight: 1, state: "done", proof: [file.key, "gone", pr.key, file.key] };
    expect(outcomeProofs(outcome, [pr, file])).toEqual([file, pr]);
    expect(outcomeProofs({ id: "b", text: "b", weight: 1, state: "done" }, [pr])).toEqual([]);
  });
});

test("what was said on the page shows by id, not by time", () => {
  const item = (id: string, kind: WorkThreadItem["kind"], extra: Partial<WorkThreadItem> = {}): WorkThreadItem => ({ id, kind, at: "2026-12-09T00:00:00Z", text: id, ...extra });
  const before = new Set(["old-person", "old-brain"]);
  const thread = [item("old-person", "person"), item("old-brain", "brain"), item("new-person", "person"), item("new-worker", "worker"), item("q", "question"), item("q2", "question", { answer: "已登录" }), item("new-brain", "brain")];
  expect(exchangeSince(thread, before).map((i) => i.id)).toEqual(["new-person", "q2", "new-brain"]);
});
