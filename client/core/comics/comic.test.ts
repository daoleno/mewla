import { describe, expect, test } from "bun:test";
import type { CodexConversationEvent } from "../conversation/conversation";
import { buildTimeline } from "../timeline/model";
import { comicAlt, comicAsksMore, comicOf, comicPages, comicTimelineItem } from "./comic";

const ready = { state: "ready", title: "The box", captions: ["Mine.", "Not yours.", "Hm.", "Fine."], picture: "/c/1.jpg", marked: "/c/1-cat.jpg" };
const comic = (over: Record<string, unknown> = {}) => JSON.stringify({ id: "mc-1", pet: "p13", state: "ready", takes: [ready], more: true, ...over });
const event = (json: string | undefined, over: Partial<CodexConversationEvent> = {}) => ({ id: "comic:mc-1", seq: 3, kind: "status", source: "comic", title: "Comic", body: "Mine.", comic_json: json, ...over }) as CodexConversationEvent;

describe("a comic's row", () => {
  test("is read from the event that carries it", () => {
    const item = comicTimelineItem(event(comic({ crossed: ["The box is a door"], left: ["Sam"] })))!;
    expect(item.comic).toMatchObject({ id: "mc-1", pet: "p13", state: "ready", crossed: ["The box is a door"], left: ["Sam"], more: true });
    expect(item.comic.takes[0]).toMatchObject({ picture: "/c/1.jpg", marked: "/c/1-cat.jpg", undo: false, asked: "" });
    expect(comicAlt(item.comic.takes[0]!)).toBe("Comic. The box. Mine.. Not yours.. Hm.. Fine.");
  });

  test("a change that did not come can be tried again when the computer says so", () => {
    const take = (over: Record<string, unknown>) => comicOf(comic({ takes: [{ ...ready, ...over }] }))!.takes[0]!;
    expect(take({ note: "The change didn’t come.", again: true })).toMatchObject({ note: "The change didn’t come.", again: true });
    expect(take({ note: "I can change the words under one panel." }).again).toBe(false);
  });

  test("is none for another event or one this app cannot read", () => {
    expect(comicTimelineItem(event(comic(), { source: "grant_request" }))).toBeNull();
    for (const json of [undefined, "", "null", "[]", "{", "{}", comic({ state: "sold" }), comic({ takes: [] }), comic({ takes: [{ state: "ready" }] }), comic({ takes: [{ state: "?" }] })]) expect(comicOf(json)).toBeNull();
  });

  test("ends in an empty page while another ending can be asked for", () => {
    const pages = (over: Record<string, unknown>) => { const c = comicOf(comic(over))!; return [comicPages(c), comicAsksMore(c)]; };
    expect(pages({})).toEqual([2, true]);
    expect(pages({ more: false })).toEqual([1, false]);
    expect(pages({ takes: [ready, { state: "drawing" }] })).toEqual([2, false]);
    expect(pages({ takes: [ready, { state: "broke" }] })).toEqual([3, true]);
    expect(pages({ state: "thinking", takes: [], more: false })).toEqual([1, false]);
  });

  test("takes its place in the thread, and changes there", () => {
    const [before] = buildTimeline([event(comic({ takes: [{ state: "drawing" }] }))]);
    const [after] = buildTimeline([event(comic())]);
    expect(before).toMatchObject({ type: "comic", id: "comic:mc-1" });
    expect(after).toMatchObject({ type: "comic", id: "comic:mc-1" });
  });
});
