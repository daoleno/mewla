// Bug 586b93404: a failing Trigger's line read "exit status 1: gh: HTTP 502" (the daemon's exit status shown to the person).
// Property: for any daemon failure whose reason is an exit status, the line never shows the exit status; it leads
// with the check's own last stderr line, or says the check stopped without saying why.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { failureLine } from "./model";

const word = fc.stringMatching(/^[A-Za-z0-9:.,'()\/ -]{1,30}$/).filter((line) => line.trim() !== "" && !/exit status/i.test(line));

test("prop: an exit status is never the failure line's words", () => {
  fc.assert(
    fc.property(
      fc.integer({ min: -255, max: 255 }),
      fc.constantFrom("exit status", "Exit Status", "EXIT STATUS"),
      fc.array(word, { maxLength: 4 }),
      (code, said, stderr) => {
        const failure = [`${said} ${code}`, ...stderr].join("\n");
        const line = failureLine(failure);
        expect(line).not.toMatch(/exit status/i);
        const last = stderr.length ? stderr[stderr.length - 1]!.trim() : "";
        if (last) expect(line.startsWith(last.slice(0, 80))).toBe(true);
        else expect(line).toBe("it stopped without saying why");
      },
    ),
  );
});
