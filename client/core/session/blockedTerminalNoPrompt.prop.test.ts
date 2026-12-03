// Bug 1a9f880f0: a Session blocked with no prompt on its terminal (a Worker's own report, a question in its reply) was
// forced onto its terminal instead of its chat. Property: with no terminal prompt, whatever the status, liveness,
// identity or what was dismissed, the terminal is never forced and no block is kept.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { WorkerStatus } from "../sessions/workers";
import { resolveBlockedTerminal } from "./blockedTerminalSurface";

test("prop: a Session with no terminal prompt is never forced onto its terminal", () => {
  fc.assert(
    fc.property(
      fc.constantFrom<WorkerStatus | undefined>("blocked", "blocked", "blocked", "running", "done", "failed", "unknown", undefined),
      fc.boolean(),
      fc.stringMatching(/^[a-z0-9|:-]{0,20}$/),
      fc.option(fc.stringMatching(/^[a-z0-9|:-]{0,20}$/), { nil: null }),
      (status, live, identity, dismissedKey) => {
        const decision = resolveBlockedTerminal({ status, live, identity, dismissedKey });
        expect(decision.forceTerminal).toBe(false);
        expect(decision.blockKey).toBeNull();
      },
    ),
  );
});
