import { describe, expect, test } from "bun:test";
import {
  filterHits,
  filtersOffered,
  findCounter,
  hitsByDay,
  hitTime,
  whoLabel,
  HISTORY_PAGE_SIDE,
  LiveHistorySearch,
  loadNewer,
  loadOlder,
  openWindow,
  reachesLive,
  rowIdOfHit,
  searchHistory,
  stepNewer,
  stepOlder,
  withMatches,
  type HistoryResult,
  type HistoryTransport,
} from "./history";

/** A thread of n alternating user/assistant rows ("m-0" oldest), served the way the daemon pages it. */
function daemon(n: number) {
  const rows = Array.from({ length: n }, (_, i) => ({
    id: `m-${i}`,
    seq: i,
    kind: i % 2 === 0 ? "user_message" : "assistant_message",
    role: i % 2 === 0 ? "user" : "assistant",
    body: i === 10 ? "直接做成 macOS 原生应用，不需要另起技术栈。" : `row ${i}`,
    timestamp: new Date(Date.UTC(2026, 10, 20, 4, i)).toISOString(),
  }));
  const asked: Array<Record<string, unknown>> = [];
  const transport: HistoryTransport = {
    async request<T>(type: string, body: Record<string, unknown>) {
      asked.push({ type, ...body });
      if (type === "brain_history_page") {
        const at = rows.findIndex((row) => row.id === body.id);
        if (at < 0) throw new Error("That message is not in this chat.");
        const from = Math.max(at - Number(body.before), 0);
        const to = Math.min(at + Number(body.after) + 1, rows.length);
        return { type, thread_id: body.thread_id, events: rows.slice(from, to), older: from > 0, newer: to < rows.length } as T;
      }
      return {
        type,
        total: 2,
        hits: [
          { id: "m-20", conversation_id: "thread-old", at: "2026-11-20T04:20:00Z", who: "user", segments: [{ text: "…不需要另起" }, { text: "技术栈", hit: true }, { text: "。" }] },
          { id: "w-1", conversation_id: "thread-now", at: "2026-12-03T08:23:00Z", who: "work", work_id: "work-379", segments: [{ text: "gpt-6.2-" }, { text: "astra", hit: true }] },
          { id: "", conversation_id: "x", at: "2026-12-03T08:23:00Z", who: "user" },
          { id: "bad-who", conversation_id: "x", at: "2026-12-03T08:23:00Z", who: "context" },
        ],
      } as T;
    },
  };
  return { rows, transport, asked };
}

describe("history search", () => {
  test("reads hits with their thread, time and marked segments; drops malformed ones", async () => {
    const { transport, asked } = daemon(10);
    const result = await searchHistory(transport, { query: "  技术栈 ", threadId: "thread-old" });
    expect(asked[0]).toEqual({ type: "brain_history_search", query: "技术栈", thread_id: "thread-old" });
    expect(result.total).toBe(2);
    expect(result.hits.map((hit) => hit.id)).toEqual(["m-20", "w-1"]);
    expect(result.hits[0]).toEqual({
      id: "m-20",
      threadId: "thread-old",
      at: Date.parse("2026-11-20T04:20:00Z"),
      who: "user",
      segments: [{ text: "…不需要另起", hit: false }, { text: "技术栈", hit: true }, { text: "。", hit: false }],
    });
    // A Work's result is its card's row.
    expect(rowIdOfHit(result.hits[1])).toBe("brain-work:work-379");
    expect(rowIdOfHit(result.hits[0])).toBe("m-20");
  });

  test("an empty query asks nothing", async () => {
    const { transport, asked } = daemon(10);
    expect(await searchHistory(transport, { query: "   " })).toEqual({ query: "", hits: [], total: 0 });
    expect(asked).toEqual([]);
  });
});

describe("open at a message and page around it", () => {
  test("a hit older than the live 240 opens in its own window, pages to the start and back to live", async () => {
    const { transport } = daemon(300);
    const live = new Set(Array.from({ length: 240 }, (_, i) => `m-${60 + i}`));
    expect(live.has("m-10")).toBe(false);

    let window = await openWindow(transport, "thread-old", "m-10");
    expect(window.events[0].id).toBe("m-0");
    expect(window.events.at(-1)?.id).toBe(`m-${10 + HISTORY_PAGE_SIDE}`);
    expect(window.events.find((event) => event.id === "m-10")?.body).toContain("技术栈");
    expect(window.older).toBe(false);
    expect(window.newer).toBe(true);
    expect(reachesLive(window, live)).toBe(false);

    // Nothing older: no request, the window as it was.
    expect(await loadOlder(transport, window)).toBe(window);

    window = await loadNewer(transport, window);
    expect(window.events.at(-1)?.id).toBe("m-90");
    // Each id once, in order.
    expect(window.events.map((event) => event.id)).toEqual(Array.from({ length: 91 }, (_, i) => `m-${i}`));
    expect(reachesLive(window, live)).toBe(true);
  });

  test("paging older prepends without repeating the row it starts from", async () => {
    const { transport } = daemon(300);
    let window = await openWindow(transport, "t", "m-150");
    expect(window.events.map((event) => event.id)[0]).toBe("m-110");
    window = await loadOlder(transport, window);
    const ids = window.events.map((event) => event.id);
    expect(ids[0]).toBe("m-70");
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids.indexOf("m-110")).toBe(40);
    expect(window.older).toBe(true);
  });

  test("the newest end of the thread is live", async () => {
    const { transport } = daemon(50);
    const window = await openWindow(transport, "t", "m-45");
    expect(window.newer).toBe(false);
    expect(reachesLive(window, new Set())).toBe(true);
  });

  test("a message the thread does not hold is refused", async () => {
    const { transport } = daemon(5);
    await expect(openWindow(transport, "t", "nope")).rejects.toThrow("not in this chat");
  });
});

describe("stepping through hits", () => {
  const hit = (id: string) => ({ id, threadId: "t", at: 0, who: "brain" as const, segments: [] });
  test("counts from the newest, stops at both ends", () => {
    let place = { hits: [hit("a"), hit("b"), hit("c")], total: 25, index: 0 };
    expect(findCounter(place)).toBe("1 of 25");
    expect(stepNewer(place)).toBe(place);
    place = stepOlder(stepOlder(place));
    expect(findCounter(place)).toBe("3 of 25");
    expect(stepOlder(place)).toBe(place);
    expect(findCounter(stepNewer(place))).toBe("2 of 25");
    expect(findCounter({ hits: [], total: 0, index: 0 })).toBe("No results");
  });
});

describe("live search while typing", () => {
  const result = (query: string): HistoryResult => ({ query, hits: [], total: query.length });

  test("only the last query is asked and answered", async () => {
    const asked: string[] = [];
    const answers: Array<HistoryResult | null> = [];
    const search = new LiveHistorySearch(
      async (query) => {
        asked.push(query);
        return result(query);
      },
      (answer) => answers.push(answer),
      10,
    );
    search.set("技");
    search.set("技术");
    search.set("技术栈");
    await new Promise((resolve) => setTimeout(resolve, 40));
    expect(asked).toEqual(["技术栈"]);
    expect(answers.map((answer) => answer?.query)).toEqual(["技术栈"]);
  });

  test("an answer that comes after the field changed is dropped; clearing answers null at once", async () => {
    const answers: Array<HistoryResult | null> = [];
    let release: (value: HistoryResult) => void = () => {};
    const search = new LiveHistorySearch(
      (query) => (query === "slow" ? new Promise<HistoryResult>((resolve) => (release = resolve)) : Promise.resolve(result(query))),
      (answer) => answers.push(answer),
      1,
    );
    search.set("slow");
    await new Promise((resolve) => setTimeout(resolve, 10));
    search.set("");
    release(result("slow"));
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(answers).toEqual([null]);
    search.stop();
  });
});

describe("the hit list", () => {
  const hit = (id: string, at: string, who: "user" | "brain" | "work") => ({ id, threadId: "t", at: new Date(at).getTime(), who, segments: [] });
  const hits = [hit("a", "2026-12-03T16:55:00", "brain"), hit("b", "2026-12-03T16:24:00", "user"), hit("c", "2026-11-20T12:55:00", "brain")];

  test("runs of one day, newest first, each hit keeping its place", () => {
    const days = hitsByDay(hits);
    expect(days.map((day) => day.hits.map((entry) => `${entry.hit.id}@${entry.index}`))).toEqual([["a@0", "b@1"], ["c@2"]]);
    expect(days[1].label).toContain("November 20");
    expect(hitTime(hits[0])).toBe("16:55");
  });

  test("From me / Brain only when both sides have hits; Work counts as Brain's side", () => {
    expect(filtersOffered(hits)).toBe(true);
    expect(filtersOffered([hits[0], hits[2]])).toBe(false);
    expect(filterHits(hits, "user").map((h) => h.id)).toEqual(["b"]);
    expect(filterHits([...hits, hit("w", "2026-12-01T10:00:00", "work")], "brain").map((h) => h.id)).toEqual(["a", "c", "w"]);
    expect(filterHits(hits, "all")).toBe(hits);
    expect([whoLabel("user"), whoLabel("brain"), whoLabel("work")]).toEqual(["You", "Brain", "Work"]);
  });
});

test("a match the chat leaves out is among the page's rows, and a Work still has one card", () => {
  const card = (id: string, work: string, aside = false) => ({ id, source: "work_result", work_id: work, aside });
  const page = [card("news", "w1"), { id: "words", aside: false }, card("quiet", "w1", true), card("other", "w2"), { id: "progress", aside: true }];
  const shown = (...found: string[]) => withMatches(page, new Set(found)).filter((row) => !row.aside).map((row) => row.id);
  expect(shown()).toEqual(["news", "words", "other"]);
  expect(shown("quiet")).toEqual(["words", "quiet", "other"]);
  expect(shown("progress")).toEqual(["news", "words", "other", "progress"]);
});
