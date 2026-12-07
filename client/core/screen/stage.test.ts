import { describe, expect, test } from "bun:test";
import type { AgentDisplay } from "./screen";
import { echoLine, echoNextChange, fitMessage, hostLabel, parseReflow, pickStageAgent, pushEcho, shapeMessage, shapeTurned, shouldFit, stageAgents, stageName, takesOverOnOpen } from "./stage";

const display = (id: string, more: Partial<AgentDisplay> = {}): AgentDisplay => ({ id, width: 1280, height: 800, control: "agent", apps: 0, browser: 1, ...more });

describe("stage agents", () => {
  test("a Worker's name never carries the daemon's Session id", () => {
    expect(stageName(display("mh-1", { name: "Sign in to Acme (mh-17b3337d43f38037916f0e5b)" }))).toBe("Sign in to Acme");
    expect(stageName(display("mh-1"), "Release notes (mh-aa)")).toBe("Release notes");
    expect(stageName(display("mh-1"))).toBe("An agent");
  });

  test("rows keep the computer's order and say who holds what", () => {
    const rows = stageAgents([display("a", { control: "person", idle_s: 0 }), display("b", { stopped: true, browser: 0, apps: 1 })], (id) => (id === "a" ? "Acme" : undefined));
    expect(rows.map((r) => r.id)).toEqual(["a", "b"]);
    expect(rows[0]).toMatchObject({ name: "Acme", held: true, acting: true, browser: true });
    expect(rows[1]).toMatchObject({ name: "An agent", stopped: true, browser: false });
  });

  test("a page left for the person is named by its page, never its ended Worker, with no agent to stop (12-03)", () => {
    const rows = stageAgents(
      [display("w1", { handoff: true, left: true, name: "Google sign-in · accounts.google.com", stopped: true, idle_s: 0, page: "accounts.google.com" }), display("w2", { handoff: true })],
      () => "claude (mh-cfd85db2)",
    );
    expect(rows[0]).toMatchObject({ id: "w1", name: "Google sign-in · accounts.google.com", handoff: true, stopped: false, acting: false });
    expect(rows[1]).toMatchObject({ name: "A page left for you", handoff: true });
    expect(stageAgents([display("w3", { left: true })], () => "Acme")[0]).toMatchObject({ name: "Acme", handoff: false });
  });

  test("the stage shows the agent asked for, else the one shown, else the first", () => {
    const list = [{ id: "a" }, { id: "b" }];
    expect(pickStageAgent(list, "b", "a")).toBe("b");
    expect(pickStageAgent(list, "gone", "b")).toBe("b");
    expect(pickStageAgent(list, undefined, "gone")).toBe("a");
    expect(pickStageAgent([], "a", "a")).toBeNull();
  });
});

describe("laying the page out for the phone", () => {
  const phone = { width: 412, height: 760, dpr: 2.625 };

  test("the first fit, a turn of the phone and a taller view lay it out again", () => {
    expect(shouldFit(null, phone)).toBe(true);
    expect(shouldFit(phone, { ...phone, width: 760, height: 412 })).toBe(true);
    expect(shouldFit({ ...phone, height: 500 }, phone)).toBe(true);
  });

  test("a phone turned on its side lays the page out again, though the stage leaves it only about 236 points (11-30)", () => {
    const side = { width: 915, height: 236, dpr: 2.625 };
    expect(shouldFit(phone, side)).toBe(true);
    expect(shouldFit(null, side)).toBe(true);
    // and turned back
    expect(shouldFit(side, phone)).toBe(true);
    // the keyboard on its side leaves less than a page
    expect(shouldFit(null, { ...side, height: 120 })).toBe(false);
  });

  test("the keyboard coming up never lays it out again", () => {
    expect(shouldFit(phone, { ...phone, height: 430 })).toBe(false);
    expect(shouldFit(phone, phone)).toBe(false);
  });

  test("a view too small for a page (a float) is never laid out for", () => {
    expect(shouldFit(null, { width: 168, height: 300, dpr: 3 })).toBe(false);
    expect(shouldFit(null, { width: 412, height: 760, dpr: 0 })).toBe(false);
  });

  test("a computer's own screen is asked again only when the phone turned between taller and wider", () => {
    expect(shapeTurned({ width: 412, height: 760 }, { width: 915, height: 411 })).toBe(true);
    expect(shapeTurned({ width: 915, height: 411 }, { width: 412, height: 760 })).toBe(true);
    // the keyboard, a status bar: the same side up
    expect(shapeTurned({ width: 412, height: 760 }, { width: 412, height: 430 })).toBe(false);
    expect(shapeTurned({ width: 915, height: 279 }, { width: 915, height: 411 })).toBe(false);
    // no shape asked for (an agent's display, watching, a desktop): never
    expect(shapeTurned(null, { width: 915, height: 411 })).toBe(false);
    expect(shapeTurned({ width: 412, height: 760 }, null)).toBe(false);
  });

  test("the shape message is whole points", () => {
    expect(shapeMessage({ width: 914.6, height: 411.2 })).toEqual({ type: "shape", width: 915, height: 411 });
  });

  test("the fit message is whole points", () => {
    expect(fitMessage({ width: 411.43, height: 759.6, dpr: 2.6251 })).toEqual({ type: "fit", width: 411, height: 760, dpr: 2.625 });
  });

  test("the daemon's reflow message", () => {
    expect(parseReflow({ type: "reflow", on: true, host: "github.com" })).toEqual({ on: true, host: "github.com" });
    expect(parseReflow({ type: "reflow", on: false, host: "github.com" })).toEqual({ on: false, host: "" });
    expect(parseReflow({ type: "reflow" })).toBeNull();
    expect(parseReflow({ type: "pong", on: true })).toBeNull();
    expect(hostLabel("www.github.com")).toBe("github.com");
  });
});

describe("the typing echo", () => {
  test("each character shows for a second, then a dot", () => {
    let echo = pushEcho([], { kind: "text", text: "pa" }, 1_000);
    echo = pushEcho(echo, { kind: "text", text: "ss" }, 1_600);
    expect(echoLine(echo, 1_700)).toBe("pass");
    expect(echoLine(echo, 2_100)).toBe("••ss");
    expect(echoLine(echo, 2_700)).toBe("••••");
    expect(echoNextChange(echo, 1_700)).toBe(2_000);
    expect(echoNextChange(echo, 2_700)).toBeNull();
  });

  test("a backspace takes a character away; Chinese stays whole characters", () => {
    let echo = pushEcho([], { kind: "text", text: "你好a" }, 0);
    echo = pushEcho(echo, { kind: "backspace", count: 1 }, 10);
    expect(echoLine(echo, 20)).toBe("你好");
  });
});

describe("takesOverOnOpen", () => {
  test("a page left for the person opens taken over; one held elsewhere or on the computer's own screen does not (12-07)", () => {
    expect(takesOverOnOpen({ left: true, held: false, front: false })).toBe(true);
    expect(takesOverOnOpen({ left: false, held: false, front: false })).toBe(false);
    expect(takesOverOnOpen({ left: true, held: true, front: false })).toBe(false);
    expect(takesOverOnOpen({ left: true, held: false, front: true })).toBe(false);
    expect(takesOverOnOpen(null)).toBe(false);
  });

  test("a hand-off counts as left, and front is read from the computer", () => {
    const [agent] = stageAgents([{ id: "w1", width: 800, height: 500, control: "agent", apps: 0, handoff: true, front: true }], () => undefined);
    expect(agent.left).toBe(true);
    expect(agent.front).toBe(true);
  });
});
