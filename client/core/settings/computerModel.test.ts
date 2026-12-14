import { describe, expect, test } from "bun:test";
import type { AgentUseStatus } from "./computer";
import { chromeAccess, chromeBusy, computerProblems, computerProblemsMayChange, computerStatusWord, computerUpdateProblem } from "./computerModel";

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

describe("computerProblems", () => {
  test("a Mac without the extension shows one neutral row that starts setup, not a problem", () => {
    const problems = computerProblems(macMissingExtension);
    expect(problems).toHaveLength(1);
    expect(problems[0].text).toBe("Let agents use Chrome");
    expect(problems[0].text).not.toMatch(/needs|Playwright/);
    expect(problems[0].action?.label).toBe("Set up");
    expect(problems[0].action?.does).toEqual({ kind: "fix", fix: "install_extension", target: "browser" });
    expect(computerProblemsMayChange(macMissingExtension)).toBe(true);
  });

  test("a headless Linux server shows nothing and is not polled", () => {
    expect(computerProblems(headlessLinux)).toEqual([]);
    expect(computerProblemsMayChange(headlessLinux)).toBe(false);
  });

  test("a computer agents can't use shows nothing to fix, and an agent on the screen is stopped from Screen, not here", () => {
    const off: AgentUseStatus = { ...macMissingExtension, enabled: false };
    expect(computerProblems(off)).toEqual([]);
    const busy: AgentUseStatus = {
      ...off,
      computer: { state: "ready", summary: "", active: { worker: "w1", name: "Codex", since: "" } },
    };
    expect(computerProblems(busy)).toEqual([]);
  });

  test("a missing screen permission: its name, not allowed, and Allow (the computer page's words, on any computer)", () => {
    const problems = computerProblems({
      enabled: true,
      browser: { state: "ready", summary: "" },
      computer: { state: "permission", summary: "", fix: "open_settings", permission: "screen_recording" },
    });
    expect(problems.map((problem) => [problem.text, problem.action?.label])).toEqual([
      ["Screen recording not allowed.", "Allow"],
    ]);
  });

  // REVIEW-8b48a13f0 2: Settings › Computer read a grant waiting for Mewla to start again as missing ("Allow …", Open
  // Settings). It says what it waits for, as the computer page does, and offers Restart Mewla; after an update, not given.
  test("a permission waiting for Mewla to start again offers Restart Mewla, never Allow", () => {
    const at = (state: "restart" | "off" | "missing", restart_for?: "grant" | "update") => computerProblems({
      enabled: true,
      browser: { state: "ready", summary: "" },
      computer: { state: "permission", summary: "", fix: "open_settings", permission: "screen_recording",
        permissions: [{ id: "screen_recording", name: "Screen Recording", state, ...(restart_for ? { restart_for } : {}) }] },
    }).map((problem) => [problem.text, problem.action?.label, problem.action?.does.kind]);
    expect(at("restart", "grant")).toEqual([["Screen recording allowed · restart Mewla to use it.", "Restart Mewla", "restart_mewla"]]);
    expect(at("restart", "update")).toEqual([["Mewla was updated · restart it to use Screen recording.", "Restart Mewla", "restart_mewla"]]);
    expect(at("restart")).toEqual([["Restart Mewla to use Screen recording.", "Restart Mewla", "restart_mewla"]]);
    // Really missing, or off: as before.
    expect(at("off")[0]?.[1]).toBe("Allow");
    expect(at("missing")[0]?.[1]).toBe("Allow");
  });

  test("a missing extension key is opened in Chrome, then pasted", () => {
    const problems = computerProblems({ enabled: true, browser: { state: "no_key", summary: "", fix: "open_extension" } });
    expect(problems.map((problem) => problem.action?.does)).toEqual([
      { kind: "fix", fix: "open_extension", target: "browser" },
      { kind: "paste_key" },
    ]);
    const mewla = computerProblems({ enabled: true, browser: { state: "no_key", summary: "", fix: "install_extension" } });
    expect(mewla.map((problem) => problem.action?.does)).toEqual([
      { kind: "fix", fix: "install_extension", target: "browser" },
      { kind: "paste_key" },
    ]);
    const headless = computerProblems({ enabled: true, browser: { state: "no_key", summary: "" } });
    expect(headless.map((problem) => problem.action?.does)).toEqual([{ kind: "paste_key" }]);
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
    expect(computerProblems(failed)).toEqual([{ key: "browser", text: "Couldn't add the extension: step 4 (a new window): Another agent is working in that app", action: { label: "Try again", does: { kind: "fix", fix: "install_extension", target: "browser" } } }]);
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
