import { describe, expect, test } from "bun:test";
import { GuideTurns, guideAnswer, guideDone, guideLine, guidedHere, remoteGuideLine } from "./permissionGuide";

describe("the Mac permission guide's answer", () => {
  test("reads the host's step and where Mewla stood; anything else is no answer", () => {
    expect(guideAnswer({ step: "asked", listed: "off" })).toEqual({ step: "asked", listed: "off" });
    expect(guideAnswer({ step: "add", listed: "missing" })).toEqual({ step: "add", listed: "missing" });
    expect(guideAnswer({ step: "turn_on" })).toEqual({ step: "turn_on", listed: null });
    // An older host answered null; a garbled answer is none.
    expect(guideAnswer(null)).toBeNull();
    expect(guideAnswer({ step: "opened" })).toBeNull();
    expect(guideAnswer("asked")).toBeNull();
  });

  test("the line under the row is the one thing left, never that it worked", () => {
    expect(guideLine({ step: "asked", listed: "off" })).toBe("Choose Open System Settings in macOS's prompt, then turn on Mewla. No prompt? Press again.");
    expect(guideLine({ step: "turn_on", listed: "off" })).toBe("Turn on Mewla in System Settings.");
    expect(guideLine({ step: "add", listed: "missing" })).toBe("Drag Mewla from the panel into the list in System Settings.");
    expect(guideLine({ step: "granted", listed: "granted" })).toBe("");
    expect(guideLine(null)).toBe("Turn on Mewla in System Settings.");
    for (const line of [guideLine(null), remoteGuideLine("Desk")]) expect(line).not.toMatch(/opened|allowed|done/i);
    expect(remoteGuideLine("Desk")).toBe("On Desk, allow Mewla in macOS's prompt or turn it on in System Settings.");
  });

  test("only Screen Recording and Accessibility are this Mac's host's; done is granted or the daemon's own restart", () => {
    expect(guidedHere("screen_recording")).toBe(true);
    expect(guidedHere("accessibility")).toBe(true);
    expect(guidedHere("chrome")).toBe(false);
    expect(guidedHere(undefined)).toBe(false);
    expect(guideDone("granted")).toBe(true);
    expect(guideDone("restart")).toBe(true);
    expect(guideDone("off")).toBe(false);
    expect(guideDone("missing")).toBe(false);
    expect(guideDone(undefined)).toBe(false);
  });
});

describe("one guide at a time", () => {
  test("a later Allow or Fix supersedes an earlier one's late answers", () => {
    const turns = new GuideTurns();
    const first = turns.start("mac");
    const second = turns.start("mac");
    expect(turns.current(first, "mac")).toBe(false);
    expect(turns.current(second, "mac")).toBe(true);
  });

  test("a switch to another computer ends the guide; so does its own end", () => {
    const turns = new GuideTurns();
    const turn = turns.start("mac");
    expect(turns.current(turn, "other")).toBe(false);
    expect(turns.current(turn, null)).toBe(false);
    expect(turns.current(turn, "mac")).toBe(true);
    turns.end(turn);
    expect(turns.current(turn, "mac")).toBe(false);
    // Ending an old turn leaves the new one alone.
    const next = turns.start("mac");
    turns.end(turn);
    expect(turns.current(next, "mac")).toBe(true);
  });
});
