import { describe, expect, test } from "bun:test";
import type { JudgedOutcome } from "./judgedProgress";
import { closedWord, outcomeProofs, outcomeSections, unclaimedDeliverables } from "./outcomes";
import type { WorkDeliverable, WorkThreadItem } from "./thread";

const zh = (states: JudgedOutcome["state"][]): JudgedOutcome[] => states.map((state, index) => ({ id: `o${index}`, text: `第 ${index} 项结局已写好`, weight: 1, state }));
const en = (states: JudgedOutcome["state"][]): JudgedOutcome[] => states.map((state, index) => ({ id: `o${index}`, text: `Outcome ${index} written`, weight: 1, state }));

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


describe("a closed Work's word", () => {
  test("Done only when every outcome is; Closed when one is unmet", () => {
    expect(closedWord(en(["done", "done"]))).toBe("Done");
    expect(closedWord(en(["done", "todo"]))).toBe("Closed");
    expect(closedWord([])).toBe("Done");
  });
});

describe("the files no outcome names", () => {
  test("are what is left after every proof, in the page's order", () => {
    const d = (key: string): WorkDeliverable => ({ key, kind: "document", path: key, name: key, at: "" });
    const outcomes: JudgedOutcome[] = [
      { id: "a", text: "one", weight: 1, state: "done", proof: ["/p/a.md"] },
      { id: "b", text: "two", weight: 1, state: "done" },
    ];
    expect(unclaimedDeliverables(outcomes, [d("/p/a.md"), d("/p/report.md"), d("/p/b.png")]).map((x) => x.key)).toEqual(["/p/report.md", "/p/b.png"]);
  });
});
