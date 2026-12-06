import { expect, test } from "bun:test";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";

/**
 * A UI test awaits `app.host.send(…)`: it resolves once the app is quiet (nsh/test `AppHost.send`), and one left
 * floating can be lost to the next step. Tray's "a count that goes to zero" failed about one run in five that way
 * (12-07): its second Brain snapshot never reached the app. The send is awaited, returned, or an arrow's body.
 */
const UI = join(import.meta.dir, "../ui");

function tests(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (name === "node_modules" || name.startsWith(".")) return [];
    if (statSync(path).isDirectory()) return tests(path);
    return /\.test\.tsx?$/.test(name) ? [path] : [];
  });
}

test("every host send in a UI test is awaited", () => {
  const floating: string[] = [];
  for (const file of tests(UI)) {
    readFileSync(file, "utf8").split("\n").forEach((line, index) => {
      for (const match of line.matchAll(/\b\w+\.host\.send\(/g)) {
        const before = line.slice(0, match.index).trimEnd();
        if (!/(\bawait|\breturn|=>)$/.test(before)) floating.push(`${relative(UI, file)}:${index + 1}`);
      }
    });
  }
  expect(floating).toEqual([]);
});
