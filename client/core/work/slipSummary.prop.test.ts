// Bug b3a72490d: a running Work's slip read its Session's summary before the Session reported anything: the daemon
// reading its screen (a pasted command, the provider's footer). Property: whatever the Session's screen says, a slip
// whose Session has reported no phase never shows that summary; once a phase is reported, its summary leads.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { BrainWorkerRef } from "../brain";
import type { BrainCurrentWork } from "./types";
import { brainWorkSurface } from "./surface";

const words = fc.array(fc.stringMatching(/^[a-z]{2,8}$/), { minLength: 2, maxLength: 5 }).map((list) => list.join(" "));

test("prop: a slip takes its Session's summary only once the Session reported a phase", () => {
  fc.assert(
    fc.property(words, fc.option(words, { nil: undefined }), fc.constantFrom(undefined, "", "  ", "verifying", "working"), (screen, own, phase) => {
      const work: BrainCurrentWork = { work_id: "w1", revision: 1, title: "Ship the docs", status: "running", unread_result: false, attempt_session_id: "s1", summary: own };
      const worker: BrainWorkerRef = { id: "s1", name: "docs", status: "running", summary: `SCREEN ${screen}`, phase };
      const [slip] = brainWorkSurface([work], [worker]).slips;
      if (phase?.trim()) expect(slip!.summary).toBe(`SCREEN ${screen}`);
      else expect(slip!.summary ?? "").not.toContain("SCREEN");
    }),
  );
});
