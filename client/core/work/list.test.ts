import { describe, expect, test } from "bun:test";
import { holdNew, newsOf, type WorkList, type WorkListRow, type WorkSection } from "./list";

const row = (id: string, more: Partial<WorkListRow> = {}) => ({ id, title: id, ...more }) as WorkListRow;
const part = (section: WorkSection, ...rows: WorkListRow[]) => ({ section, rows });
const held = (...rows: WorkListRow[]) => new Map(rows.map((r) => [r.id, r]));
const ids = (sections: ReturnType<typeof holdNew>) => Object.fromEntries(sections.map(({ section, rows }) => [section, rows.map((r) => `${r.id}${r.read ? " read" : ""}`)]));

describe("the news of Works", () => {
  test("every reply not seen, of the Works named and no other", () => {
    const list = { told: { a: ["m1", "m2"], b: ["m3"], c: [] } } as unknown as WorkList;
    expect(newsOf(list, ["a", "c", "gone"])).toEqual({ a: ["m1", "m2"] });
    expect(newsOf({} as WorkList, ["a"])).toEqual({});
  });
});

describe("a thing's New while its page is open", () => {
  test("a Work seen stays there, read, with no second row; news since comes above it", () => {
    expect(ids(holdNew([part("fresh", row("b")), part("progress", row("x"), row("a"))], held(row("a"))))).toEqual({ fresh: ["b", "a read"], progress: ["x"] });
  });

  test("one still new keeps its place and its mark", () => {
    expect(ids(holdNew([part("fresh", row("b"), row("a"))], held(row("a"), row("b"))))).toEqual({ fresh: ["a", "b"] });
  });

  test("one that asks the person now is where it asks", () => {
    expect(ids(holdNew([part("needs", row("a")), part("waiting", row("w"))], held(row("a"))))).toEqual({ needs: ["a"], waiting: ["w"] });
  });
});
