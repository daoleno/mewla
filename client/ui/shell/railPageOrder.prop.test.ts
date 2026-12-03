// Bug 4fa4dc6d0: on the iPhone Duo's rail a Stop appearing above Brain's ⋯ moved the menu under the finger, and a tap
// meant for the menu stopped a live turn. Property: a page's steady controls keep their places in the rail whether or
// not its transient controls (Stop, a changed file's Refresh) are there, and every control shows exactly once.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { railPageOrder } from "../../core/shell/rail";

type Control = { id: string; transient?: boolean };

const page = fc
  .array(fc.boolean(), { minLength: 1, maxLength: 8 })
  .map((flags) => flags.map((transient, index): Control => ({ id: `c${index}`, ...(transient ? { transient } : {}) })));

describe("the rail's order of a page's controls", () => {
  test("prop: a transient control never moves a steady one", () => {
    fc.assert(
      fc.property(page, fc.boolean(), (actions, hasBack) => {
        const back: Control[] = hasBack ? [{ id: "back" }] : [];
        const all = railPageOrder(back, actions).map((control) => control.id);
        const steadyOnly = railPageOrder(back, actions.filter((action) => !action.transient)).map((control) => control.id);
        expect(all.slice(0, steadyOnly.length)).toEqual(steadyOnly);
        expect([...all].sort()).toEqual([...back, ...actions].map((control) => control.id).sort());
        if (hasBack) expect(all[0]).toBe("back");
      }),
    );
  });
});
