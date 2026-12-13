import { describe, expect, test } from "bun:test";
import type { AgentUseStatus } from "../settings/computer";
import type { GrantState } from "../settings/macGrants";
import { needsFixing, type NeedsFixingInput } from "./needsFixing";

// REVIEW-8b48a13f0 2, on its own so it can be picked onto another branch: the computer page's row for the missing
// permission reads the same grant the daemon reports, whoever gave it.
const input = (state: GrantState, restartFor?: "grant" | "update"): NeedsFixingInput => {
  const agentUse: AgentUseStatus = {
    enabled: true,
    browser: { state: "ready", summary: "" },
    computer: {
      state: "permission", summary: "", fix: "open_settings", permission: "screen_recording",
      permissions: [
        { id: "screen_recording", name: "Screen Recording", state, ...(restartFor ? { restart_for: restartFor } : {}) },
        { id: "accessibility", name: "Accessibility", state: "granted" },
      ],
    },
  };
  return { connection: "connected", problem: "", issue: null, check: undefined, relay: false, hostProblem: undefined, agentUse, update: null, minVersion: "0.3.0" };
};
const row = (state: GrantState, restartFor?: "grant" | "update") => needsFixing(input(state, restartFor)).map(({ key, title, button, action }) => ({ key, title, button, action }));

describe("the computer page's permission row, by the grant's state", () => {
  test("off or missing: not allowed, and Allow (what the tap does; integration with computers-page-redesign)", () => {
    for (const state of ["off", "missing"] as const) {
      expect(row(state)).toEqual([{ key: "screen", title: "Screen recording not allowed", button: "Allow", action: { kind: "agent_use", fix: "open_settings" } }]);
    }
  });

  test("not allowed or waiting for a restart, the row says what the permission stops", () => {
    for (const state of ["off", "restart"] as const) {
      expect(needsFixing(input(state, state === "restart" ? "grant" : undefined))[0]!.detail).toBe("Agents can't see this computer's screen");
    }
  });

  test("given, waiting for Mewla to start again: allowed, and Restart Mewla (never Fix, never by itself)", () => {
    expect(row("restart", "grant")).toEqual([{ key: "screen", title: "Screen recording allowed · restart Mewla to use it", button: "Restart Mewla", action: { kind: "restart_mewla" } }]);
  });

  test("an update replaced the app: Restart Mewla, without saying it is allowed", () => {
    const [only] = row("restart", "update");
    expect(only).toEqual({ key: "screen", title: "Mewla was updated · restart it to use Screen recording", button: "Restart Mewla", action: { kind: "restart_mewla" } });
    expect(only!.title).not.toMatch(/allowed/);
  });

  test("an older computer saying restart without why: Restart Mewla, not allowed", () => {
    const [only] = row("restart");
    expect(only!.title).toBe("Restart Mewla to use Screen recording");
    expect(only!.action).toEqual({ kind: "restart_mewla" });
  });
});
