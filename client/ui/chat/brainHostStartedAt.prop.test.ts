// Bug 058d5ac79: Brain's host reports started_at as RFC 3339 (nanoseconds, any offset); the file routes take milliseconds,
// and the string went through as is, so every Brain file preview got HTTP 400.
// Property: Brain's file identity carries startedAt as an integer number of ms, the time's own instant cut (not rounded)
// to the millisecond, for any fraction length and offset.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { brainHostIdentity } from "./links";
import { brain } from "../session";

const pad = (n: number, width = 2) => String(n).padStart(width, "0");

describe("Brain's host file identity", () => {
  test("prop: startedAt is the RFC 3339 time in whole milliseconds", () => {
    fc.assert(
      fc.property(
        fc.integer({ min: Date.UTC(2020, 0, 1) / 1000, max: Date.UTC(2035, 0, 1) / 1000 }),
        fc.stringMatching(/^[0-9]{0,9}$/),
        fc.integer({ min: -12 * 60, max: 14 * 60 }).map((m) => m - (m % 15)),
        fc.boolean(),
        (seconds, fraction, offsetMinutes, zulu) => {
          const offset = zulu ? 0 : offsetMinutes;
          const local = new Date((seconds + offset * 60) * 1000);
          const zone = zulu ? "Z" : `${offset < 0 ? "-" : "+"}${pad(Math.floor(Math.abs(offset) / 60))}:${pad(Math.abs(offset) % 60)}`;
          const text = `${local.getUTCFullYear()}-${pad(local.getUTCMonth() + 1)}-${pad(local.getUTCDate())}T${pad(local.getUTCHours())}:${pad(local.getUTCMinutes())}:${pad(local.getUTCSeconds())}${fraction ? `.${fraction}` : ""}${zone}`;
          const ms = seconds * 1000 + Number((fraction + "000").slice(0, 3));
          brain.set({ host_worker: { id: "brain-host", process_id: 4242, started_at: text } } as never);
          const identity = brainHostIdentity();
          expect(typeof identity?.startedAt).toBe("number");
          expect(Number.isInteger(identity!.startedAt)).toBe(true);
          expect(identity!.startedAt).toBe(ms);
        },
      ),
    );
    brain.set(null);
  });
});
