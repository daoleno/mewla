import { describe, expect, test } from "bun:test";
import { entryKey, poppedPage, reuseRoutes, WebHistory } from "./history";

const at = (history: WebHistory<string>, key: string, serverId: string | null = "s1") =>
  history.visit({ key, path: `/${key}`, title: `${key} · Mewla`, serverId, snapshot: key });

describe("web history", () => {
  test("going back in the app steps the browser back, so Forward still works", () => {
    const history = new WebHistory<string>();
    at(history, "list");
    at(history, "session");
    expect(at(history, "list").mode).toBe("back");
    expect(history.position()).toBe(0);
    expect(at(history, "session").mode).toBe("forward");
    expect(history.position()).toBe(1);
  });

  test("somewhere new after going back drops the entries ahead", () => {
    const history = new WebHistory<string>();
    at(history, "a");
    at(history, "b");
    at(history, "c");
    at(history, "b");
    expect(at(history, "d").mode).toBe("push");
    // `c` is gone: coming back to it is new again, not a Forward.
    at(history, "b");
    expect(at(history, "c").mode).toBe("push");
  });

  test("the browser's Back and Forward move the mirror; the page they show is then a rewrite", () => {
    const history = new WebHistory<string>();
    at(history, "a");
    const b = at(history, "b");
    at(history, "c");
    expect(history.popped(b.state)).toEqual(b.state);
    expect(history.position()).toBe(1);
    expect(at(history, "b").mode).toBe("replace");
    expect(history.popped({ nsh: 0 })).toBeNull();
    expect(history.popped(null)).toBeNull();
  });

  test("a reload starts on the entry it kept", () => {
    const history = new WebHistory<string>();
    history.start({ index: 4, key: "calendar", serverId: "s1", snapshot: "calendar" });
    const first = at(history, "calendar");
    expect(first.mode).toBe("replace");
    expect(first.state.index).toBe(4);
    expect(at(history, "stats").state.index).toBe(5);
  });
});

describe("an entry the browser hands back with its fields in another order", () => {
  // computers round 4, on three isolated daemons: Home › Computer › Lab-Mini › Work, then the browser's Back twice.
  // The page host gave the Lab-Mini entry back as {"key","name"}; keyed by its JSON as written it was a new page.
  type Routes = { routes: Record<string, string>[] };
  const visit = (history: WebHistory<Routes>, snapshot: Routes) =>
    history.visit({ key: entryKey(snapshot), path: "/", title: "Mewla", serverId: "s1", snapshot });
  const page = (...routes: Record<string, string>[]): Routes => ({ routes: [{ name: "home" }, { name: "computer" }, ...routes] });
  const peer = { name: "peer", key: "0e5d67" };
  const work = { name: "workDetail", workId: "df5198" };

  test("is the same page: Back from the Work lands on the computer's page and Back again goes on", () => {
    const history = new WebHistory<Routes>();
    visit(history, page());
    const atPeer = visit(history, page(peer));
    visit(history, page(work));
    expect(history.position()).toBe(2);
    // The browser's Back: the computer's page, its route's fields in name order.
    const handedBack = JSON.parse(JSON.stringify({ ...atPeer.state, snapshot: page({ key: peer.key, name: peer.name }) }));
    history.popped(handedBack);
    const shown = visit(history, handedBack.snapshot);
    expect({ mode: shown.mode, at: history.position() }).toEqual({ mode: "replace", at: 1 });
    // Forward still leads to the Work: nothing ahead was dropped.
    expect(visit(history, page(work)).mode).toBe("forward");
  });

  test("its routes keep the pages already shown", () => {
    const shown = [{ name: "home" }, { name: "peer", key: "k" }];
    const next = reuseRoutes(shown, [{ name: "home" }, { key: "k", name: "peer" }]);
    expect(next[1]).toBe(shown[1]);
    expect(entryKey({ b: 1, a: [{ d: 1, c: 2 }] })).toBe(entryKey({ a: [{ c: 2, d: 1 }], b: 1 }));
  });
});

describe("restoring an entry's routes", () => {
  test("a route already shown at its place stays the same value; the rest are the entry's", () => {
    const list = { name: "sessions" };
    const session = { name: "session", workerId: "w1" };
    const restored = reuseRoutes([list, session], [{ name: "sessions" }, { name: "session", workerId: "w2" }, { name: "git" }]);
    expect(restored[0]).toBe(list);
    expect(restored[1]).not.toBe(session);
    expect(restored).toEqual([{ name: "sessions" }, { name: "session", workerId: "w2" }, { name: "git" }]);
    expect(reuseRoutes([list, session], [{ name: "sessions" }])[0]).toBe(list);
  });
});

describe("the page an entry reopens", () => {
  const entry = (serverId: string | null) => ({ index: 1, key: "k", serverId, snapshot: { tab: 1 } });

  test("an entry of this computer reopens what it showed", () => {
    expect(poppedPage({ path: "/sessions/w1", state: entry("s1") }, "s1")).toEqual({ kind: "snapshot", snapshot: { tab: 1 } });
  });

  test("another computer's Session opens Sessions, never its id", () => {
    expect(poppedPage({ path: "/sessions/w1", state: entry("s2") }, "s1")).toEqual({ kind: "place", place: { key: "sessions" } });
    expect(poppedPage({ path: "/calendar", state: entry("s2") }, "s1")).toEqual({ kind: "place", place: { key: "calendar" } });
  });

  test("without the app's state the path decides; an unknown one opens Brain", () => {
    expect(poppedPage({ path: "/sessions/w1", state: null }, "s1")).toEqual({ kind: "place", place: { key: "session", workerId: "w1" } });
    expect(poppedPage({ path: "/nowhere", state: { nsh: 2 } }, "s1")).toEqual({ kind: "place", place: { key: "brain" } });
  });
});
