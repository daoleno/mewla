import { describe, expect, test } from "bun:test";
import { newsOf, type WorkList } from "./list";

describe("the news of Works", () => {
  test("every reply not seen, of the Works named and no other", () => {
    const list = { told: { a: ["m1", "m2"], b: ["m3"], c: [] } } as unknown as WorkList;
    expect(newsOf(list, ["a", "c", "gone"])).toEqual({ a: ["m1", "m2"] });
    expect(newsOf({} as WorkList, ["a"])).toEqual({});
  });
});
