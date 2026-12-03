// Bug 2f34592f7: Phone use's setup walked toward pairing with notifications off, so the pairing code box (a
// notification, the one place to type the code while the pairing dialog is open) could not show. Property: for any
// phone state, setup never asks to allow the walk or walks Settings ("allow"/"setup") while pairing lies ahead and
// notifications are off; it asks for notifications first.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { phoneSetupPlan } from "./setup";
import type { PhoneStatus } from "./status";

const guide = fc.option(
  fc.record({
    step: fc.constantFrom<"developer" | "wireless" | "pair" | null>("developer", "wireless", "pair", null),
    needs: fc.constantFrom<"allow" | "lock" | null>("allow", "lock", null),
    stalled: fc.boolean(),
  }),
  { nil: null },
);

const status: fc.Arbitrary<PhoneStatus> = fc.record({
  developer_options: fc.boolean(),
  wireless_debugging: fc.boolean(),
  wifi: fc.boolean(),
  paired: fc.boolean(),
  helper: fc.boolean(),
  accessibility: fc.boolean(),
  restricted: fc.boolean(),
  self_healing: fc.boolean(),
  notifications: fc.boolean(),
  guide,
  problem: fc.option(fc.constant("helper failed"), { nil: null }),
}).map((parts) => ({
  supported: true, sdk: 34, enabled: true, link: true, link_state: "online", state: "setup", w: 0, h: 0, display_info: null,
  agent: null, handoff: null, drawn: false, opening: null, launch_failed: null, ...parts,
}));

test("prop: setup never walks toward pairing with notifications off", () => {
  fc.assert(
    fc.property(status, fc.boolean(), (phone, running) => {
      const plan = phoneSetupPlan(phone, running);
      if (!phone.notifications && !phone.paired) expect(["allow", "setup"]).not.toContain(plan.action);
    }),
  );
});
