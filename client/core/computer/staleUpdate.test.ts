import { describe, expect, test } from "bun:test";
import { needsFixing } from "./needsFixing";
import { computerUpdateProblem, staleUpdateFailure } from "../settings/computerModel";
import type { DaemonUpdateStatus } from "../settings/computer";

const base = { connection: "connected" as const, problem: "", issue: null, check: undefined, relay: false, relayDiagnosis: null, agentUse: null, minVersion: "0.4.0" };
const titles = (update: DaemonUpdateStatus) => needsFixing({ ...base, update }).map((row) => row.title);

// The owner's Mac, 12-13: 0.4.75 running, its record of 0.4.74 failing to start still reported by a computer
// before daemon a623e2890. The page said "Mewla 0.4.74 did not start; still on 0.4.75" under Needs fixing.
describe("A failed update the computer is already past", () => {
  const old: DaemonUpdateStatus = { version: "0.4.75", supported: true, error: "Mewla 0.4.74 did not start; still on 0.4.75", failed_version: "0.4.74", failed_to_start: true };

  test("is no row and no problem, from its failed_version (never its words)", () => {
    expect(staleUpdateFailure(old)).toBe(true);
    expect(titles(old)).toEqual([]);
    expect(computerUpdateProblem(old, "0.4.0")).toBeNull();
    // The same version that failed and is running now (a retry that took) says nothing either.
    expect(staleUpdateFailure({ version: "0.4.75", failed_version: "0.4.75" })).toBe(true);
  });

  test("a newer version that failed still shows, with its retry", () => {
    const newer: DaemonUpdateStatus = { version: "0.4.75", supported: true, latest: "0.4.76", error: "Mewla 0.4.76 did not start; still on 0.4.75", failed_version: "0.4.76", failed_to_start: true };
    expect(staleUpdateFailure(newer)).toBe(false);
    expect(needsFixing({ ...base, update: newer }).find((row) => row.key === "update")).toMatchObject({ title: "Mewla 0.4.76 did not start; still on 0.4.75" });
  });

  test("an error with no version named is kept as the computer says it", () => {
    const unnamed: DaemonUpdateStatus = { version: "0.4.75", supported: true, error: "Download failed" };
    expect(titles(unnamed)).toEqual(["Download failed"]);
  });
});
