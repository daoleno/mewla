import { describe, expect, open, test } from "nsh/test";

// A computer's page asks the computer in use which Work each Worker serves, in the background and on a tap. An answer
// can come late: after the page was left, after the link dropped and came back, after the Worker went from the list.
// It must then open nothing; an older request must not end a newer one; and an ask of more than one request's
// worth (200 Sessions) must not take the ones it did not get to as "no Work".
const HARNESS = "./testing/Harness.tsx";
const desk = { id: "s1", name: "Desk", url: "ws://desk.test:9877/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64), transportKind: "manual" };
const MINI = "1".repeat(64);
const now = Date.now();
const worker = (id: string, name: string, status: string, over: Record<string, unknown> = {}) => ({
  key: `s1:${id}`, id, serverId: "s1", serverName: "Desk", serverUrl: desk.url, name, status, summary: "", last_output_lines: [], delegated: true,
  computer: "Lab-Mini", computer_id: MINI, updated_at: now - 60_000, ...over,
});
const computers = { type: "computers", open_requests: 0, remote_terminal: true, computers: [{ daemon_id: MINI, name: "Lab-Mini", online: true }] };
const looper = { session_id: "rw-done", work_id: "w-looper", title: "Harbor · 代理按需读取上下文", status: "done" };

function setup(workers: unknown[], works: (body: Record<string, unknown>) => Record<string, unknown>) {
  const secure = new Map<string, string>();
  return {
    host: {
      params: { servers: [], workers, brain: { current_work: [] } },
      handlers: {
        "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
        "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
        "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
        "app.daemon": ({ type, body }: { type: string; body: Record<string, unknown> }) => (type === "computers" ? computers : type === "brain_session_works" ? works(body) : { error: "unexpected" }),
      },
    },
    storage: { "mewla:v3:servers": JSON.stringify([desk]) },
    network: { "GET http://desk.test:9877/auth-check": { status: 200 } },
  };
}

type App = Awaited<ReturnType<typeof open>>;

async function miniFinished(app: App) {
  await app.waitFor(`id:peer-${MINI}`, { timeout: 10_000 });
  await app.press(`id:peer-${MINI}`);
  await app.waitFor("id:computer-detail-finished-toggle");
  if (!app.shows("id:computer-work-rw-done")) await app.press("id:computer-detail-finished-toggle");
  await app.waitFor("id:computer-work-rw-done");
}

const ended = [worker("rw-done", "Harbor (rw-done)", "done")];

describe("A late answer opens nothing that is no longer there", () => {
  test("a tap during the background ask waits on it, not a second one; the page left, its answer opens nothing", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup(ended, (body) => (asked.push(body.session_ids as string[]), { hold: `h${asked.length}` })));
    await miniFinished(app);
    await app.press("id:computer-work-rw-done");
    expect(asked.length).toBe(1);
    // Back to the computer page before the computer answers.
    await app.back();
    await app.waitFor(`id:peer-${MINI}`);
    await app.host.send("app.release", { key: "h1", answer: { works: [looper] } });
    await app.waitUntil(() => !app.shows("id:computer-detail"));
    expect(app.shows("id:stub-workDetail")).toBe(false);
    // The answer still counts for the computer it came from: the page shown again titles the row by its Work.
    await app.press(`id:peer-${MINI}`);
    await app.waitFor("text:Harbor · 代理按需读取上下文");
    expect(app.shows("id:stub-workDetail")).toBe(false);
  }, 30_000);

  test("the link drops and comes back mid-tap: the old answer opens nothing, does not end the new ask, and the next tap waits on that one", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup(ended, (body) => (asked.push(body.session_ids as string[]), { hold: `h${asked.length}` })));
    await miniFinished(app);
    await app.press("id:computer-work-rw-done");
    await app.host.send("app.daemonState", "disconnected");
    await app.host.send("app.daemonState", "connected");
    // Connected again: the page asks again (h2), its answers from before stale.
    await app.waitUntil(() => asked.length === 2);
    // The answer from before the drop names an old Work: nothing opens; the row says to try again.
    await app.host.send("app.release", { key: "h1", answer: { works: [{ ...looper, work_id: "w-old" }] } });
    await app.waitFor("id:computer-work-rw-done-note");
    expect(app.shows("id:stub-workDetail")).toBe(false);
    // The old request's end left the new one in flight: Try again waits on it, it does not send a third.
    await app.press("id:computer-work-rw-done-retry");
    expect(asked.length).toBe(2);
    await app.host.send("app.release", { key: "h2", answer: { works: [looper] } });
    await app.waitFor("id:stub-workDetail");
    expect(app.texts()).toContain("workDetail:w-looper");
  }, 30_000);

  test("the Worker leaves the computer's list (its access revoked) while the tap waits: nothing opens", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup(ended, (body) => (asked.push(body.session_ids as string[]), { hold: `h${asked.length}` })));
    await miniFinished(app);
    await app.press("id:computer-work-rw-done");
    await app.host.send("app.workers", []);
    await app.waitUntil(() => !app.shows("id:computer-work-rw-done"));
    await app.host.send("app.release", { key: "h1", answer: { works: [looper] } });
    await app.waitFor("id:computer-detail");
    expect(app.shows("id:stub-workDetail")).toBe(false);
  }, 30_000);
});

describe("Answers go stale", () => {
  test("when Brain's current Work changes, the page asks again, and a Worker said to have none is named once it has one", async () => {
    const asked: string[][] = [];
    let named = false;
    const app = await open(HARNESS, setup(ended, (body) => (asked.push(body.session_ids as string[]), { works: named ? [looper] : [] })));
    await miniFinished(app);
    await app.waitFor("text:Ended · no Work");
    expect(asked.length).toBe(1);
    named = true;
    // A Work came and went from Brain's current list (it took the Worker, then closed).
    await app.host.send("app.brain", { current_work: [{ work_id: "w-looper", revision: 1, title: "Harbor", status: "running", attempt_session_id: "rw-other", unread_result: false }] });
    await app.waitUntil(() => asked.length === 2);
    await app.waitFor("text:Harbor · 代理按需读取上下文");
    expect(app.texts()).not.toContain("Ended · no Work");
  }, 30_000);
});

describe("More Sessions than one request names", () => {
  // 201 ended Workers: rw-000 … rw-200. The computer names a Work for the even ones of the first 200.
  const many = Array.from({ length: 201 }, (_, i) => worker(`rw-${String(i).padStart(3, "0")}`, `probe ${i}`, "done", { updated_at: now - i * 1000 }));
  const workOf = (id: string) => ({ session_id: id, work_id: `w-${id}`, title: `Work of ${id}`, status: "done" });

  test("are asked in requests of 200; the 201st, whose request failed, is not taken as \"no Work\", and a tap asks for it again", async () => {
    const asked: string[][] = [];
    let second = 0;
    const app = await open(HARNESS, setup(many, (body) => {
      const ids = body.session_ids as string[];
      asked.push(ids);
      if (ids.includes("rw-200")) return ++second === 1 ? { error: "brain_session_works timed out" } : { works: [workOf("rw-200")] };
      return { works: ids.filter((id) => Number(id.slice(3)) % 2 === 0).map(workOf) };
    }));
    await app.waitFor(`id:peer-${MINI}`, { timeout: 10_000 });
    await app.press(`id:peer-${MINI}`);
    await app.waitUntil(() => asked.length === 2);
    expect(asked.map((ids) => ids.length)).toEqual([200, 1]);
    expect(asked[1]).toEqual(["rw-200"]);
    await app.waitFor("id:computer-detail-finished-toggle");
    await app.press("id:computer-detail-finished-toggle");
    // Answered in the first request: named, or said to have none.
    await app.waitFor("text:Work of rw-000");
    await app.waitFor("id:computer-work-rw-001-where");
    // Not answered: it says only what its agent did, and still leads somewhere.
    await app.waitFor("id:computer-work-rw-200");
    expect(app.shows("id:computer-work-rw-200-where")).toBe(false);
    expect(app.texts()).toContain("probe 200");
    await app.press("id:computer-work-rw-200");
    await app.waitFor("id:stub-workDetail");
    expect(app.texts()).toContain("workDetail:w-rw-200");
    // The tap asked again for the one it lacked, and nothing else.
    expect(asked.length).toBe(3);
    expect(asked[2]).toEqual(["rw-200"]);
  }, 60_000);
});
