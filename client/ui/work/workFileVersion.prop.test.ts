// Bug 7f9f74982: a Work file's own autosave came back as "Newer version on the server" (the computer's echo of the save
// came before its answer), and the page then refused every later save. Property: whatever the order of a save's echo
// and answer, and edits made while it is out, the page's own saves never read as a newer version; a later version from
// someone else, arriving while the text is unsaved, always does and never replaces the text.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { arrivedVersion, type WorkFileSaveState } from "./workFileVersion";

/** The page's version handling as WorkFilePage wires it: its effect runs after every change it reads. */
class Page {
  item: string | null = null;
  base: string | null = null;
  state: WorkFileSaveState = "saved";
  newer = false;
  out = false;
  private effect() {
    if (!this.item) return;
    if (!this.base) {
      this.base = this.item;
      return;
    }
    const arrived = arrivedVersion(this.out, this.state, this.item, this.base);
    if (arrived === "take") this.base = this.item;
    else if (arrived === "newer") this.newer = true;
  }
  receive(mtime: string) {
    this.item = mtime;
    this.effect();
  }
  edit() {
    this.state = "unsaved";
    this.effect();
  }
  /** False when the page refuses to save (a newer version waits for the person). */
  startSave(): boolean {
    if (this.newer) return false;
    this.state = "saving";
    this.out = true;
    this.effect();
    return true;
  }
  answer(saved: string, editedSince: boolean) {
    this.out = false;
    this.base = saved;
    this.effect();
    this.state = editedSince ? "unsaved" : "saved";
    this.effect();
  }
}

const cycle = fc.record({ gap: fc.integer({ min: 1, max: 5_000 }), editDuring: fc.boolean(), echo: fc.constantFrom("before", "after", "never") });
const at = (ms: number) => new Date(ms).toISOString();

describe("a Work file's versions", () => {
  test("prop: the page's own saves never read as a newer version", () => {
    fc.assert(
      fc.property(fc.array(cycle, { minLength: 1, maxLength: 8 }), (cycles) => {
        const page = new Page();
        let clock = Date.UTC(2026, 10, 11, 9, 0, 0);
        page.receive(at(clock));
        for (const c of cycles) {
          page.edit();
          expect(page.startSave()).toBe(true);
          if (c.editDuring) page.edit();
          clock += c.gap;
          const saved = at(clock);
          if (c.echo === "before") page.receive(saved);
          page.answer(saved, c.editDuring);
          if (c.echo === "after") page.receive(saved);
          expect(page.newer).toBe(false);
        }
      }),
    );
  });

  test("prop: someone else's later version while the text is unsaved is newer, never taken", () => {
    fc.assert(
      fc.property(fc.integer({ min: 1, max: 5_000 }), fc.boolean(), (gap, duringSave) => {
        const page = new Page();
        const start = Date.UTC(2026, 10, 11, 9, 0, 0);
        page.receive(at(start));
        page.edit();
        if (duringSave) page.startSave();
        page.receive(at(start + 10_000 + gap));
        if (duringSave) page.answer(at(start + gap), true);
        expect(page.newer).toBe(true);
        expect(page.base).not.toBe(at(start + 10_000 + gap));
      }),
    );
  });
});
