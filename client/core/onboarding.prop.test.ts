// Bug 533b032e1: "Can't reach your computer" showed the transport's own word for the end ("error", "closed (1006)")
// as the reason. Property: for any connection that is not up, the lede is never a transport word; it is the
// computer's own reason when there is one, else the advice naming the computer.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { connectedCopy } from "./onboarding";

const pad = fc.constantFrom("", " ", "  ", "\n");
const transportWord = fc.oneof(
  fc.constantFrom("error", "silent"),
  fc.integer({ min: 1000, max: 4999 }).map((code) => `closed (${code})`),
);
const down = fc.constantFrom("offline", "failed", "error", "disconnected", "waiting");
const name = fc.stringMatching(/^[A-Za-z][A-Za-z0-9 -]{0,20}$/);
const reason = fc.stringMatching(/^[A-Za-z][a-z]{2,10}( [a-z]{2,10}){1,4}$/);

test("prop: Can't reach never shows the transport's word, only the computer's reason", () => {
  fc.assert(
    fc.property(down, name, fc.oneof(fc.tuple(pad, transportWord, pad).map(([a, w, b]) => ({ text: `${a}${w}${b}`, transport: true })), reason.map((text) => ({ text, transport: false }))), (connection, computer, problem) => {
      const copy = connectedCopy(connection, computer, problem.text);
      expect(copy.title).toBe("Can't reach your computer");
      if (problem.transport) expect(copy.lede).toBe(`Check that mewla is running on ${computer}.`);
      else expect(copy.lede).toBe(problem.text);
    }),
  );
});
