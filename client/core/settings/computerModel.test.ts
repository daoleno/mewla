import { describe, expect, test } from "bun:test";
import type { AgentUseStatus } from "./computer";
import { chromeAccess, chromeBusy, computerProblemsMayChange, computerStatusWord, computerUpdateProblem } from "./computerModel";

const macMissingExtension: AgentUseStatus = {
  enabled: true,
  browser: {
    state: "no_extension",
    summary: "Add the Playwright extension to Chrome so agents can use your logged-in sites.",
    fix: "install_extension",
  },
  computer: { state: "ready", summary: "Agents can use the screen." },
};

const headlessLinux: AgentUseStatus = {
  enabled: true,
  browser: { state: "no_desktop", summary: "Sign in to this computer's desktop so agents can open Chrome there." },
  computer: { state: "unsupported", summary: "Agents can use the screen on Macs for now." },
};

describe("computerStatusWord", () => {
  test("a computer not in use is online when it answers, not offline by default", () => {
    expect(computerStatusWord({ current: false, connection: undefined, issue: null, check: { state: "online" } })).toBe("Online");
    expect(computerStatusWord({ current: false, connection: undefined, issue: null, check: undefined })).toBe("");
    expect(computerStatusWord({ current: false, connection: undefined, issue: null, check: { state: "offline" } })).toBe("Offline");
    expect(computerStatusWord({ current: false, connection: undefined, issue: null, check: { state: "unpaired" } })).toBe("Pair again");
  });

  test("the computer in use says so, or what is wrong with it", () => {
    expect(computerStatusWord({ current: true, connection: "connected", issue: null, check: undefined })).toBe("In use");
    expect(computerStatusWord({ current: true, connection: "connecting", issue: null, check: undefined })).toBe("Connecting…");
    expect(computerStatusWord({ current: true, connection: "waiting", issue: "other", check: undefined })).toBe("Can't connect");
    expect(computerStatusWord({ current: true, connection: "waiting", issue: "device_not_paired", check: undefined })).toBe("Pair again");
    // Disconnected on this phone: answering a probe doesn't make it in use.
    expect(computerStatusWord({ current: true, connection: "waiting", issue: null, check: { state: "online" } })).toBe("Not connected");
  });
});

// What agents may use on a computer, and its fixes, are Settings › Permissions' (core/permissions/items.test.ts); here
// only whether the computer page keeps reading while it can change.
describe("computerProblemsMayChange", () => {
  test("a Mac without the extension can change while open; a headless Linux server is not polled", () => {
    expect(computerProblemsMayChange(macMissingExtension)).toBe(true);
    expect(computerProblemsMayChange(headlessLinux)).toBe(false);
  });

  test("agents off: nothing changes, unless an agent is on the screen", () => {
    const off: AgentUseStatus = { ...macMissingExtension, enabled: false };
    expect(computerProblemsMayChange(off)).toBe(false);
    expect(computerProblemsMayChange({ ...off, computer: { state: "ready", summary: "", active: { worker: "w1", name: "Codex", since: "" } } })).toBe(true);
  });
});

describe("computerUpdateProblem", () => {
  const min = "0.2.88";
  test("a computer too old to report a version says nothing", () => {
    expect(computerUpdateProblem(null, min)).toBeNull();
  });

  test("a newer release is one line and one Update button", () => {
    expect(computerUpdateProblem({ version: "0.2.88", supported: true, latest: "0.2.89" }, min)).toEqual({
      key: "update",
      text: "Update available · 0.2.89",
      action: { label: "Update", does: { kind: "update" } },
    });
  });

  test("an up to date computer shows nothing", () => {
    expect(computerUpdateProblem({ version: "0.2.89", supported: true }, min)).toBeNull();
  });

  test("an app and computer that no longer fit say so with the same button", () => {
    expect(computerUpdateProblem({ version: "0.2.88", supported: true, latest: "0.2.90" }, "0.2.90")).toEqual({
      key: "update",
      text: "This computer needs an update to work with this app.",
      action: { label: "Update", does: { kind: "update" } },
    });
    // It cannot update itself: the line stays, the button does not.
    expect(computerUpdateProblem({ version: "0.2.88", supported: false }, "0.2.90")?.action).toBeUndefined();
  });

  test("while updating, no button; a failed update keeps its reason", () => {
    expect(computerUpdateProblem({ version: "0.2.88", supported: true, latest: "0.2.89", updating: true }, min)).toEqual({
      key: "update",
      text: "Updating…",
    });
    expect(
      computerUpdateProblem({ version: "0.2.88", supported: true, error: "Mewla 0.2.89 did not start; still on 0.2.88" }, min)?.text,
    ).toBe("Mewla 0.2.89 did not start; still on 0.2.88");
  });
});

// Privacy & access on the Mac: the Chrome row always says something once the computer has answered.
describe("chromeAccess", () => {
  const browser = (state: AgentUseStatus["browser"]["state"], fix?: AgentUseStatus["browser"]["fix"]): AgentUseStatus => ({
    enabled: true,
    browser: { state, summary: "x", ...(fix ? { fix } : {}) },
  });

  test("nothing until the computer answered", () => {
    expect(chromeAccess(null)).toBeNull();
  });

  test("ready is the extension on", () => {
    expect(chromeAccess(browser("ready"))).toEqual({ kind: "on", label: "Extension on" });
  });

  test("a state with a fix is that fix as the row's one button", () => {
    expect(chromeAccess(browser("no_extension", "install_extension"))).toEqual({ kind: "action", label: "Add extension", fix: "install_extension" });
    expect(chromeAccess(browser("no_key", "open_extension"))).toEqual({ kind: "action", label: "Open it", fix: "open_extension" });
    expect(chromeAccess(browser("failed", "retry"))).toEqual({ kind: "action", label: "Try again", fix: "retry" });
  });

  // Owner's Mac, 11-26: Add extension failed and the row said "Getting ready…" for a minute, the reason only in a log.
  test("a failed Add extension shows its reason with the button to try again", () => {
    const failed: AgentUseStatus = { enabled: true, browser: { state: "no_extension", summary: "x", fix: "install_extension", error: "step 4 (a new window): Another agent is working in that app" } };
    expect(chromeAccess(failed)).toEqual({ kind: "action", label: "Try again", fix: "install_extension", reason: "step 4 (a new window): Another agent is working in that app" });
    expect(chromeBusy(browser("preparing"))).toBe(true);
    expect(chromeBusy(failed)).toBe(false);
  });

  test("a state nothing can fix from here says what it is", () => {
    expect(chromeAccess(browser("no_chrome"))).toEqual({ kind: "state", label: "Chrome isn't installed" });
    expect(chromeAccess(browser("no_desktop"))).toEqual({ kind: "state", label: "No desktop session" });
    expect(chromeAccess(browser("no_node"))).toEqual({ kind: "state", label: "Needs Node.js" });
    expect(chromeAccess(browser("preparing"))).toEqual({ kind: "state", label: "Getting ready…" });
    expect(chromeAccess(browser("failed"))).toEqual({ kind: "state", label: "Couldn't start" });
    expect(chromeAccess(browser("off"))).toEqual({ kind: "state", label: "Off" });
    expect(chromeAccess(browser("no_extension"))).toEqual({ kind: "state", label: "Not set up" });
  });

  test("agents switched off is said, whatever Chrome is", () => {
    expect(chromeAccess({ ...browser("ready"), enabled: false })).toEqual({ kind: "state", label: "Agents off" });
  });

});
