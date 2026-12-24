import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";

const UI = join(import.meta.dir, "../ui");

/** Text the person typed is never lost to an update that starts the app again by itself (client/ui/shell/held.ts). */
describe("fields that hold the app", () => {
  test("every file with an Input says when it holds something", () => {
    const silent = [...new Bun.Glob("**/*.tsx").scanSync(UI)]
      .filter((path) => !/(^|\/)(testing|fixture|node_modules)\/|\.test\.tsx$/.test(path))
      .filter((path) => {
        const text = readFileSync(join(UI, path), "utf8");
        return /<Input\b/.test(text) && !/\bholds(App|Text)\(/.test(text);
      });
    expect(silent).toEqual([]);
  });
});
