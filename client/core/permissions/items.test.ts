import { describe, expect, test } from "bun:test";
import type { AgentUseStatus } from "../settings/computer";
import { grantViews, itemDone, itemNames, offCount, offItems, permissionTitle, screenState, workerSwitches } from "./items";

const status = (over: Partial<AgentUseStatus> = {}, grants: Record<string, string> = { screen_recording: "off", accessibility: "missing" }): AgentUseStatus => ({
  enabled: true,
  browser: { state: "ready", summary: "" },
  computer: {
    state: "permission", summary: "", fix: "open_settings", permission: Object.keys(grants).find((id) => grants[id] !== "granted"),
    permissions: Object.entries(grants).map(([id, state]) => ({ id, name: id, state: state as never, ...(state === "restart" ? { restart_for: "grant" as const } : {}) })),
  },
  ...over,
});

describe("permissions items", () => {
  test("every grant the computer reports is a row, in its order, by macOS's name", () => {
    expect(grantViews(status()).map((g) => [g.title, g.row])).toEqual([["Screen recording", "allow"], ["Accessibility", "allow"]]);
    expect(grantViews(status({}, { screen_recording: "restart", accessibility: "granted" })).map((g) => g.row)).toEqual(["restart", "allowed"]);
  });

  test("an older computer names only the first grant missing: that one row", () => {
    const old: AgentUseStatus = { enabled: true, browser: { state: "ready", summary: "" }, computer: { state: "permission", summary: "", fix: "open_settings", permission: "accessibility" } };
    expect(grantViews(old).map((g) => [g.id, g.row])).toEqual([["accessibility", "allow"]]);
  });

  test("off a Mac there is no grant row", () => {
    expect(grantViews({ enabled: true, browser: { state: "ready", summary: "" }, computer: { state: "ready", summary: "" } })).toEqual([]);
    expect(grantViews(null)).toEqual([]);
  });

  test("what is off, counted for Settings and named for a line elsewhere", () => {
    const s = status({ browser: { state: "no_extension", summary: "", fix: "install_extension" } });
    expect(offItems(s)).toEqual(["screen_recording", "accessibility", "chrome"]);
    expect(offCount(s)).toBe("3 off");
    expect(itemNames(offItems(s))).toBe("Screen recording, Accessibility and Chrome");
    expect(offCount(status({}, { screen_recording: "granted", accessibility: "granted" }))).toBeUndefined();
    expect(offCount(status({ enabled: false }))).toBe("Off");
    // Waiting for a restart is not in effect: still off.
    expect(offItems(status({}, { screen_recording: "restart", accessibility: "granted" }))).toEqual(["screen_recording"]);
  });

  test("a jump's row is done only once in effect", () => {
    expect(itemDone("screen_recording", { status: status({}, { screen_recording: "restart", accessibility: "off" }) })).toBe(false);
    expect(itemDone("screen_recording", { status: status({}, { screen_recording: "granted", accessibility: "off" }) })).toBe(true);
    expect(itemDone("chrome", { status: status() })).toBe(true);
    expect(itemDone("chrome", { status: status({ browser: { state: "no_extension", summary: "" } }) })).toBe(false);
    expect(itemDone("see_screen", { seeScreen: true })).toBe(true);
    expect(itemDone("computer:aa", { workers: [{ daemonId: "aa", name: "Desk", allowed: true }] })).toBe(true);
    expect(itemDone("computer:AA", { workers: [{ daemonId: "aa", name: "Desk", allowed: false }] })).toBe(false);
  });

  test("one switch per other computer, by daemon id: both directions are one row, paired-here ones it doesn't know yet are off", () => {
    const desk = "d".repeat(64), mini = "e".repeat(64), lab = "f".repeat(64), me = "a".repeat(64);
    const rows = workerSwitches(
      [
        { name: "Desk", daemon_id: desk, direction: "outbound", online: true, allowed: true },
        { name: "Desk", daemon_id: desk, direction: "inbound", online: true, allowed: true },
        // An inbound one that knows only the start of the id, from its device id.
        { name: "mini-old-name", device_id: `computer-${mini.slice(0, 20)}`, direction: "inbound", online: false },
      ],
      [{ id: "s1", name: "Studio", daemonId: me }, { id: "s2", name: "Mini", daemonId: mini }, { id: "s3", name: "Lab", daemonId: lab }],
      me,
    );
    expect(rows).toEqual([
      { daemonId: desk, name: "Desk", allowed: true },
      { daemonId: lab, name: "Lab", allowed: false, serverId: "s3" },
      { daemonId: mini, name: "Mini", allowed: false, serverId: "s2" },
    ]);
  });

  test("a yes a Session said is kept with which Session and when; the person's says nothing", () => {
    const desk = "d".repeat(64), lab = "f".repeat(64), me = "a".repeat(64);
    const by = { session: "mh-1", name: "codex" };
    const rows = workerSwitches(
      [
        { name: "Desk", daemon_id: desk, direction: "outbound", online: true, allowed: true, allowed_by: by, allowed_at: "2026-12-17T10:00:00Z" },
        { name: "Desk", daemon_id: desk, direction: "inbound", online: true, allowed: true, allowed_by: by, allowed_at: "2026-12-17T10:00:00Z" },
        { name: "Lab", daemon_id: lab, direction: "outbound", online: true, allowed: true },
      ],
      [],
      me,
    );
    expect(rows).toEqual([
      { daemonId: desk, name: "Desk", allowed: true, allowedBy: by, allowedAt: "2026-12-17T10:00:00Z" },
      { daemonId: lab, name: "Lab", allowed: true },
    ]);
  });

  test("names and states", () => {
    expect(permissionTitle("screen_recording")).toBe("Screen recording");
    expect(permissionTitle("input_monitoring")).toBe("Input monitoring");
    expect(screenState({ enabled: true, browser: { state: "ready", summary: "" }, computer: { state: "screen_off", summary: "" } }, "Desk")).toBe("Turned off on Desk");
    expect(screenState(status(), "Desk")).toBeNull();
  });
});
