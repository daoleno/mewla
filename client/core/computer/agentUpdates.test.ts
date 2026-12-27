import { describe, expect, test } from "bun:test";
import { agentKindOf, behindNote, couldNotUpdate, waitNote } from "./agentUpdates";

describe("an agent that stays behind", () => {
  test("one that is current, or on its way, says nothing", () => {
    expect(behindNote({ id: "codex", version: "0.180.0" })).toBeNull();
    expect(behindNote({ id: "codex", version: "0.177.4", waiting: true, updating: true })).toBeNull();
  });

  test("the reason and the one action", () => {
    const codex = { id: "codex", version: "0.177.4", latest: "0.180.0", command: "codex update" };
    expect(behindNote({ ...codex, reason: "failed" })).toEqual({ text: "Couldn't update to 0.180.0", action: "retry" });
    expect(behindNote({ ...codex, reason: "failed", cause: "No network" })).toEqual({ text: "Couldn't update to 0.180.0 · No network", action: "retry" });
    expect(behindNote({ ...codex, reason: "skipped" })).toEqual({ text: "It stays here · 0.180.0 doesn't work with Mewla", action: "retry" });
    expect(behindNote({ id: "codex", reason: "broken", cause: "cannot find its program" })).toEqual({ text: "It doesn't start · cannot find its program", action: "retry" });
    expect(behindNote({ ...codex, reason: "pinned" })).toEqual({ text: "It is pinned · 0.180.0 is out", action: "copy" });
    expect(behindNote({ ...codex, reason: "not_writable" })).toEqual({ text: "It needs an administrator to update to 0.180.0", action: "copy" });
    expect(behindNote({ ...codex, command: undefined, reason: "in_app", app: "ChatGPT" })).toEqual({ text: "0.180.0 comes with an update of ChatGPT" });
    expect(behindNote({ ...codex, service: true, reason: "turned_off" })).toEqual({ text: "Its background service has updates turned off · 0.180.0 is out", action: "copy" });
    expect(behindNote({ ...codex, reason: "notify" })).toEqual({ text: "0.180.0 is out", action: "copy" });
    // A reason this app does not know still says what is so.
    expect(behindNote({ ...codex, command: undefined, reason: "new_one" })).toEqual({ text: "0.180.0 is out · Update it the way it was installed", action: undefined });
  });

  test("one that waits says what for", () => {
    const pi = { id: "pi", version: "1.8.0" };
    expect(waitNote(pi)).toBeNull();
    expect(waitNote({ ...pi, waiting: true })).toBe("Updates once its turn ends");
    expect(waitNote({ ...pi, waiting: true, open: true })).toBe("Updates once it is closed");
  });

  test("Antigravity's command is agy", () => {
    expect(agentKindOf("agy")).toBe("antigravity");
    expect(agentKindOf("codex")).toBe("codex");
  });
});

describe("an update that did not happen", () => {
  test("is one that failed, an agent that does not start, or one that takes an administrator; a version the person holds is not", () => {
    const codex = { id: "codex", version: "0.177.4", latest: "0.180.0" };
    for (const reason of ["failed", "broken", "not_writable"]) expect(couldNotUpdate({ ...codex, reason })).toBe(true);
    for (const reason of [undefined, "skipped", "in_app", "pinned", "turned_off", "notify"]) expect(couldNotUpdate({ ...codex, reason })).toBe(false);
  });
});
