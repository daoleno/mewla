import { describe, expect, test } from "bun:test";
import { stillAsked, stillLeaving, withHeld, type LeavingRequest } from "./leaving";
import type { TrayRequest } from "./model";

const ask = (key: string, title = key): TrayRequest => ({ key, kind: "ask", where: "brain", title, source: "Brain" });
const gone = (request: TrayRequest, over?: boolean): LeavingRequest => ({ request, mark: "done", answer: "Yes", over });
const keys = (rows: readonly TrayRequest[]) => rows.map((row) => row.key);

describe("an answered question says so where it stood, then leaves", () => {
  test("it no longer waits, though the computer still lists it", () => {
    expect(keys(stillAsked([ask("a"), ask("b")], [gone(ask("a"))]))).toEqual(["b"]);
  });

  test("its row keeps its place while the others come and go", () => {
    expect(keys(withHeld([ask("a"), ask("c")], [ask("b")], ["a", "b", "c"]))).toEqual(["a", "b", "c"]);
    expect(keys(withHeld([ask("c"), ask("d")], [ask("b")], ["a", "b", "c"]))).toEqual(["b", "c", "d"]);
    expect(keys(withHeld([], [ask("c"), ask("a")], ["a", "b", "c"]))).toEqual(["a", "c"]);
  });

  test("its moment over, it goes once the computer dropped it, not before (it would come back for a moment)", () => {
    const over = gone(ask("a"), true);
    expect(stillLeaving([over], [ask("a")])).toEqual([over]);
    expect(stillLeaving([over], [])).toEqual([]);
    expect(stillLeaving([gone(ask("a"))], [])).toHaveLength(1);
  });

  test("asked anew in other words under the same id, it is a new question at once", () => {
    const answered = gone(ask("a", "Post it?"));
    const anew = ask("a", "Post the other one?");
    expect(stillLeaving([answered], [anew])).toEqual([]);
    expect(stillAsked([anew], [answered])).toEqual([anew]);
  });
});
