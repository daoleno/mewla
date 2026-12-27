import { describe, expect, test } from "bun:test";
import { brainRowLine, paneSelection, paneStateLine, requestPaneKey, rowKey } from "./pane";
import type { StateControlModel, TrayRequest, TrayRow } from "./model";

const row = (key: string, quiet?: boolean): TrayRow => ({ key, title: key, line: "", end: "", tile: { kind: "brain" }, target: { open: "work", workId: key }, quiet });
const request = (key: string): TrayRequest => ({ key, kind: "prompt", where: "session", title: key, source: "s" });

describe("the left pane's header (SPEC §14.1)", () => {
  test("the state line says what goes on, the connection when it is not there, and Brain's own trouble", () => {
    const on = (state: Pick<StateControlModel, "kind" | "words" | "dot"> & Partial<StateControlModel>) => paneStateLine({ kind: state.kind, state: { ink: false, chevron: true, ...state } });
    expect(on({ kind: "quiet", words: "All quiet", dot: null })).toEqual({ words: "Online", dot: "ok", ink: false });
    expect(on({ kind: "working", words: "Working", dot: "ink" })).toEqual({ words: "Working", dot: "ink", ink: false });
    expect(on({ kind: "running", words: "3 in progress", dot: "ink", count: 3 })).toEqual({ words: "3 in progress", dot: "ink", ink: false });
    expect(on({ kind: "needs", words: "1 needs you", dot: "seal", count: 1, running: 3 })).toEqual({ words: "3 in progress · 1 needs you", dot: "seal", ink: false });
    expect(on({ kind: "needs", words: "1 needs you", dot: "seal", count: 1, running: 0 }).words).toBe("1 needs you");
    expect(paneStateLine({ kind: "connecting" })).toEqual({ words: "Connecting…", dot: "ring", ink: false });
    expect(paneStateLine({ kind: "offline", diagnosis: "Relay unreachable" })).toEqual({ words: "Offline · Relay unreachable", dot: "ring", ink: false });
    expect(paneStateLine({ kind: "offline" }).words).toBe("Offline");
    expect(paneStateLine({ kind: "offline", since: "06:47", diagnosis: "Relay unreachable" }).words).toBe("Offline since 06:47 · Relay unreachable");
    expect(paneStateLine({ kind: "pair" })).toEqual({ words: "Pair again", dot: "seal", ink: true });
    expect(paneStateLine({ kind: "starting" })).toEqual({ words: "Brain is starting", dot: null, ink: false });
    expect(paneStateLine({ kind: "cant_start" })).toEqual({ words: "Brain can't start", dot: "seal", ink: false });
  });
});

describe("Brain's row", () => {
  test("the last thing Brain said to the person, not where a Worker stands", () => {
    const say = (seq: number, body: string, aside?: boolean) => ({ kind: "assistant_message", seq, body, aside });
    expect(brainRowLine([say(1, "The upload limit is **live**."), say(2, "Sent back to the Worker.", true)])).toBe("The upload limit is live.");
  });
});

describe("the selected row", () => {
  test("Brain with nothing above it; else the page right above Brain, whatever it pushed", () => {
    expect(paneSelection([{ name: "home" }])).toBe("brain");
    expect(paneSelection([{ name: "home" }, { name: "session", workerId: "w1" }])).toBe("session:w1");
    expect(paneSelection([{ name: "home" }, { name: "session", workerId: "w1" }, { name: "git" }])).toBe("session:w1");
    expect(paneSelection([{ name: "home" }, { name: "workDetail", workId: "k1" }])).toBe("work:k1");
    expect(paneSelection([{ name: "home" }, { name: "trigger", id: "t1" }])).toBe("trigger:t1");
    expect(paneSelection([{ name: "home" }, { name: "item", id: "c1" }])).toBe("item:c1");
    expect(paneSelection([{ name: "home" }, { name: "calendar" }, { name: "item", id: "c1" }])).toBe("calendar");
    expect(paneSelection([{ name: "home" }, { name: "allSessions" }])).toBe("all");
    expect(paneSelection([{ name: "home" }, { name: "computer" }, { name: "settings" }])).toBe("computer");
    expect(paneSelection([{ name: "home" }, { name: "files-workspace" }])).toBeNull();
  });

  test("a row's key is the page it opens", () => {
    expect(rowKey({ target: { open: "session", workerId: "w1" } })).toBe("session:w1");
    expect(rowKey({ target: { open: "work", workId: "k1" } })).toBe("work:k1");
    expect(rowKey({ target: { open: "thing", thing: "t1" } })).toBe("thing:t1");
    expect(paneSelection([{ name: "home" }, { name: "workThing", thing: "t1" }, { name: "workDetail", workId: "k1" }])).toBe("thing:t1");
    expect(rowKey({ target: { open: "item", itemId: "c1" } })).toBe("item:c1");
  });
});

describe("the Brain row", () => {
  test("the last thing Brain said, on one line, without markdown", () => {
    expect(brainRowLine(null)).toBe("");
    expect(brainRowLine([{ kind: "user_message", seq: 1, body: "hi" }])).toBe("");
    expect(brainRowLine([
      { kind: "assistant_message", seq: 3, body: "## Done\n- shipped **v2** to [staging](http://x)\n" },
      { kind: "assistant_message", seq: 2, body: "older" },
      { kind: "user_message", seq: 4, body: "thanks" },
    ])).toBe("Done shipped v2 to staging");
  });
});

describe("a Needs you row's page", () => {
  test("a Session's or a Work's ask and a Calendar alert own the page they open; Brain's card and a new device own none", () => {
    expect(requestPaneKey({ where: "session", workerId: "w1" })).toBe("session:w1");
    expect(requestPaneKey({ where: "work", workId: "k1" })).toBe("work:k1");
    expect(requestPaneKey({ where: "alert", itemId: "c1" })).toBe("item:c1");
    expect(requestPaneKey({ where: "brain", itemId: "c1" })).toBeNull();
    expect(requestPaneKey({ where: "device" })).toBeNull();
    // The same keys paneSelection gives the pages they open.
    expect(paneSelection([{ name: "home" }, { name: "session", workerId: "w1" }])).toBe(requestPaneKey({ where: "session", workerId: "w1" }));
  });
});
