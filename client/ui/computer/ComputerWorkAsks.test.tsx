import { describe, expect, open, test } from "nsh/test";

// REVIEW-b9c484632 2: the page's ask of which Work each Worker serves failed (a whole request, or one of several), and
// the rows it left unasked read as ordinary finished rows. Each such row says it could not be asked, with Try again;
// a folded group says how many; the rows answered keep what they were told; nothing is asked again by itself.
const HARNESS = "./testing/Harness.tsx";
const desk = { id: "s1", name: "Desk", url: "ws://desk.test:9877/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64), transportKind: "manual" };
const MINI = "1".repeat(64);
const now = Date.now();
const worker = (id: string, name: string, status: string, over: Record<string, unknown> = {}) => ({
  key: `s1:${id}`, id, serverId: "s1", serverName: "Desk", serverUrl: desk.url, name, status, summary: "", last_output_lines: [], delegated: true,
  computer: "Kiln-Mini", computer_id: MINI, updated_at: now - 60_000, ...over,
});
const computers = { type: "computers", open_requests: 0, remote_terminal: true, computers: [{ daemon_id: MINI, name: "Kiln-Mini", online: true }] };
const check = { session_id: "rw-k-check", work_id: "w-check", title: "Kiln check", status: "done" };
const three = [
  worker("rw-k-check", "kiln-check (rw-k-check)", "done"),
  worker("rw-k-none", "kiln-scratch (rw-k-none)", "done", { summary: "S-51 cleared two folders", updated_at: now - 120_000 }),
  worker("rw-k-bare", "kiln-bare (rw-k-bare)", "done", { updated_at: now - 180_000 }),
];
const COULD_NOT = "Couldn't ask Desk for its Work.";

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
const row = (id: string) => `id:computer-work-${id}`;
const toKiln = async (app: App) => {
  await app.waitFor(`id:peer-${MINI}`, { timeout: 10_000 });
  await app.press(`id:peer-${MINI}`);
  await app.waitFor("id:computer-detail-finished-toggle");
};
const unfold = async (app: App) => {
  if (!app.shows(row("rw-k-check"))) await app.press("id:computer-detail-finished-toggle");
  await app.waitFor(row("rw-k-check"));
};
/** The computer's answer for the three: rw-k-check serves Kiln check, the other two serve none. */
const answer = (ids: string[]) => ({ works: ids.includes("rw-k-check") ? [check] : [] });

describe("A failed ask of the Workers' Work", () => {
  test("the page's ask failed: each row says so with Try again, the folded group says how many; nothing is asked again by itself", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup(three, (body) => (asked.push(body.session_ids as string[]), asked.length === 1 ? { error: "link dropped" } : answer(body.session_ids as string[]))));
    await toKiln(app);
    await app.waitFor("text:Couldn't ask Desk about 3", { timeout: 5_000 });
    await unfold(app);
    for (const id of ["rw-k-check", "rw-k-none", "rw-k-bare"]) {
      expect(app.shows(`${row(id)}-note`)).toBe(true);
      expect(app.shows(`${row(id)}-retry`)).toBe(true);
      // Not taken as "no Work": no line that says it ended with none.
      expect(app.shows(`${row(id)}-where`)).toBe(false);
    }
    expect(app.texts().filter((t) => t === COULD_NOT).length).toBe(3);
    await app.wait(2_500);
    expect(asked.length).toBe(1);
  }, 30_000);

  test("Try again asks once for every row left unasked, opens only the pressed row's Work, and the others then say what they are", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup(three, (body) => (asked.push(body.session_ids as string[]), asked.length === 1 ? { error: "link dropped" } : answer(body.session_ids as string[]))));
    await toKiln(app);
    await unfold(app);
    await app.waitFor(`${row("rw-k-check")}-retry`, { timeout: 5_000 });
    await app.press(`${row("rw-k-check")}-retry`);
    await app.waitFor("id:stub-workDetail", { timeout: 5_000 });
    expect(app.texts()).toContain("workDetail:w-check");
    expect(asked.length).toBe(2);
    expect([...asked[1]!].sort()).toEqual(["rw-k-bare", "rw-k-check", "rw-k-none"]);
    await app.back();
    await app.waitFor(`${row("rw-k-none")}-where`, { timeout: 5_000 });
    // rw-k-none's Last summary, rw-k-bare's line: what they are, nothing about a failed ask.
    expect(app.texts()).toContain("S-51 cleared two folders");
    expect(app.shows(`${row("rw-k-bare")}-where`)).toBe(true);
    expect(app.texts()).not.toContain(COULD_NOT);
  }, 30_000);

  test("a tap on one row that opens its Work leaves the others' failure said", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup(three, (body) => (asked.push(body.session_ids as string[]), asked.length === 1 ? { error: "link dropped" } : answer(body.session_ids as string[]))));
    await toKiln(app);
    await unfold(app);
    await app.waitFor(`${row("rw-k-check")}-note`, { timeout: 5_000 });
    await app.press(row("rw-k-check"));
    await app.waitFor("id:stub-workDetail", { timeout: 5_000 });
    expect(asked[1]).toEqual(["rw-k-check"]);
    await app.back();
    await app.waitFor(row("rw-k-none"));
    expect(app.shows(`${row("rw-k-none")}-note`)).toBe(true);
    expect(app.shows(`${row("rw-k-bare")}-note`)).toBe(true);
    expect(app.shows(`${row("rw-k-check")}-note`)).toBe(false);
  }, 30_000);

  test("connected again, the rows are asked once more by themselves, and the failure goes", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup(three, (body) => (asked.push(body.session_ids as string[]), asked.length === 1 ? { error: "link dropped" } : answer(body.session_ids as string[]))));
    await toKiln(app);
    await unfold(app);
    await app.waitFor(`${row("rw-k-bare")}-note`, { timeout: 5_000 });
    await app.host.send("app.daemonState", "disconnected");
    await app.host.send("app.daemonState", "connected");
    await app.waitFor(`${row("rw-k-bare")}-where`, { timeout: 5_000 });
    expect(app.texts()).not.toContain(COULD_NOT);
    await app.wait(1_500);
    expect(asked.length).toBe(2);
  }, 30_000);

  test("a failure that comes after a newer ask answered changes nothing", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup(three, (body) => (asked.push(body.session_ids as string[]), asked.length === 1 ? { hold: "old" } : answer(body.session_ids as string[]))));
    await toKiln(app);
    await app.host.send("app.daemonState", "disconnected");
    await app.host.send("app.daemonState", "connected");
    await app.waitUntil(() => asked.length === 2, { timeout: 5_000 });
    await unfold(app);
    await app.waitFor(`${row("rw-k-bare")}-where`, { timeout: 5_000 });
    await app.host.send("app.release", { key: "old", answer: { error: "link dropped" } });
    await app.wait(500);
    expect(app.texts()).not.toContain(COULD_NOT);
    expect(app.texts()).not.toContain("Couldn't ask Desk about 3");
  }, 30_000);
});

describe("Several requests, one failed", () => {
  // 202 ended Workers: rw-000 … rw-201, asked 200 then 2; the second request fails.
  const many = Array.from({ length: 202 }, (_, i) => worker(`rw-${String(i).padStart(3, "0")}`, `probe ${i}`, "done", { updated_at: now - i * 1000 }));
  test("only that request's rows say so; the 200 answered keep their Work or their none; Try again asks for those two only", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup(many, (body) => {
      const ids = body.session_ids as string[];
      asked.push(ids);
      if (asked.length === 2) return { error: "brain_session_works timed out" };
      return { works: ids.filter((id) => id === "rw-000" || id === "rw-200").map((id) => ({ session_id: id, work_id: `w-${id}`, title: `Work of ${id}`, status: "done" })) };
    }));
    await toKiln(app);
    await app.waitUntil(() => asked.length === 2, { timeout: 5_000 });
    expect(asked.map((ids) => ids.length)).toEqual([200, 2]);
    await app.waitFor("text:Couldn't ask Desk about 2", { timeout: 5_000 });
    await app.press("id:computer-detail-finished-toggle");
    await app.waitFor("text:Work of rw-000");
    expect(app.shows(`${row("rw-001")}-where`)).toBe(true);
    expect(app.shows(`${row("rw-001")}-note`)).toBe(false);
    expect(app.texts().filter((t) => t === COULD_NOT).length).toBe(2);
    await app.press(`${row("rw-201")}-retry`);
    await app.waitUntil(() => asked.length >= 3, { timeout: 5_000 });
    await app.wait(500);
    expect(asked.length).toBe(3);
    expect([...asked[2]!].sort()).toEqual(["rw-200", "rw-201"]);
    await app.waitFor(`${row("rw-201")}-where`, { timeout: 5_000 });
    expect(app.texts()).not.toContain(COULD_NOT);
  }, 60_000);
});
