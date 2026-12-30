import { expect, test } from "bun:test";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

/**
 * Design says it, not a sentence (client/DESIGN.md; owner 12-30). A text that never changes under a section, a row or an
 * empty page says how something works, which its name, value, glyph or button should. What changes (a reason, a name, a
 * time) is said with a value in it, and so is not a fixed text.
 */
const UI = join(import.meta.dir, "../ui");
const FIXED = /<(?:Row|EmptyState|Section)\b(?:[^<>]|=>|<[^<>]*>)*?\b(?:subtitle|detail|footer)=(?:"([^"]+)"|\{(?:"([^"]+)"|`([^`$]+)`)\})/g;

/** Every fixed line under a part, in `source`. */
const fixedLines = (source: string) => [...source.matchAll(FIXED)].map((match) => match[1] ?? match[2] ?? match[3]);

test("no page explains itself in a fixed line under a section, a row or an empty page", () => {
  const files = (readdirSync(UI, { recursive: true }) as string[]).filter((file) => file.endsWith(".tsx") && !/\.(test|gen)\.tsx$/.test(file) && !/(^|\/)(fixture|testing|whatsnew|node_modules)\//.test(file));
  expect(files.length).toBeGreaterThan(100);
  expect(files.flatMap((file) => fixedLines(readFileSync(join(UI, file), "utf8")).map((line) => `${file}: ${line}`))).toEqual([]);
});

test("the check sees one, on a part with handlers and children, and passes a changing one", () => {
  expect(fixedLines('<Row title="A" onPress={() => go()} subtitle="How it works" />')).toEqual(["How it works"]);
  expect(fixedLines('<EmptyState icon="bell" title="Nothing yet" detail={"It shows up here."} />')).toEqual(["It shows up here."]);
  expect(fixedLines("<Section footer={notes().address} title=\"Address\"><Row title=\"B\" subtitle={`by ${name()}`} />")).toEqual([]);
});
