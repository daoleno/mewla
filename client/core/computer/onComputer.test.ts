import { describe, expect, test } from "bun:test";
import { sameComputerSince, settleOnComputer, type OnComputer } from "./onComputer";

/** A request held until the test lets it answer (or fail). */
function held<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}

describe("an answer for the computer the person asked", () => {
  test("counts only on that computer with no switch since", () => {
    const at = { id: "studio", switches: 4 };
    expect(sameComputerSince(at, { id: "studio", switches: 4 })).toBe(true);
    expect(sameComputerSince(at, { id: "mac", switches: 5 })).toBe(false);
    // Away and back: a switch all the same.
    expect(sameComputerSince(at, { id: "studio", switches: 6 })).toBe(false);
    expect(sameComputerSince(at, null)).toBe(false);
  });

  // REVIEW-8b48a13f0 3: another computer's Fix, slow; the person switches to this Mac before it answers.
  for (const outcome of ["answers", "fails"] as const) {
    test(`a remote Fix that ${outcome} after a switch to this Mac writes nothing there`, async () => {
      let now: OnComputer = { id: "studio", switches: 1 };
      const request = held<string>();
      const applied: string[] = [];
      const said: string[] = [];
      const settled = settleOnComputer({ ...now }, () => now, () => request.promise, (v) => applied.push(v), (e) => said.push(String(e)));
      now = { id: "mac", switches: 2 };
      if (outcome === "answers") request.resolve("studio's status");
      else request.reject(new Error("Studio didn't answer"));
      expect(await settled).toBe("dropped");
      expect(applied).toEqual([]);
      expect(said).toEqual([]);
    });

    test(`A, B, then A again: a Fix of A's first visit that ${outcome} late is dropped`, async () => {
      let now: OnComputer = { id: "studio", switches: 1 };
      const request = held<string>();
      const applied: string[] = [];
      const said: string[] = [];
      const settled = settleOnComputer({ ...now }, () => now, () => request.promise, (v) => applied.push(v), (e) => said.push(String(e)));
      now = { id: "mac", switches: 2 };
      now = { id: "studio", switches: 3 };
      if (outcome === "answers") request.resolve("studio's status, from before");
      else request.reject(new Error("Studio didn't answer"));
      expect(await settled).toBe("dropped");
      expect([applied, said]).toEqual([[], []]);
    });

    test(`no switch: a Fix that ${outcome} is applied or said, once`, async () => {
      const now: OnComputer = { id: "studio", switches: 1 };
      const request = held<string>();
      const applied: string[] = [];
      const said: string[] = [];
      const settled = settleOnComputer({ ...now }, () => now, () => request.promise, (v) => applied.push(v), (e) => said.push(e instanceof Error ? e.message : String(e)));
      if (outcome === "answers") request.resolve("studio's status");
      else request.reject(new Error("Studio didn't answer"));
      expect(await settled).toBe(outcome === "answers" ? "applied" : "failed");
      expect(outcome === "answers" ? applied : said).toEqual([outcome === "answers" ? "studio's status" : "Studio didn't answer"]);
      expect(outcome === "answers" ? said : applied).toEqual([]);
    });
  }
});
