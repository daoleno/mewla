import { describe, expect, open, test } from "nsh/test";

// A Mini's Workers opened their terminal (or nothing), never their Work; finished Works lost their title to the
// Worker's name with its "(rw-…)" tail. Each row now opens the Work the computer names for it.
const HARNESS = "./testing/Harness.tsx";
const desk = { id: "s1", name: "Desk", url: "ws://desk.test:9877/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64), transportKind: "manual" };
const MINI = "1".repeat(64);
const now = Date.now();
const worker = (id: string, name: string, status: string, over: Record<string, unknown> = {}) => ({
  key: `s1:${id}`, id, serverId: "s1", serverName: "Desk", serverUrl: desk.url, name, status, summary: "", last_output_lines: [], delegated: true,
  computer: "Lab-Mini", computer_id: MINI, updated_at: now - 60_000, ...over,
});
const workers = [
  worker("rw-run", "atlas-release", "running", { summary: "Writing the replay test", updated_at: now }),
  worker("rw-ask", "audio proof", "running", { approvals: [{ id: "ap", tool: "Bash", options: [{ id: "y", label: "Allow" }] }] }),
  worker("rw-done", "Harbor · 代理按需读取上下文 (rw-done)", "done", { summary: "a1b2c3d pushed. Proof tests fail 9/10 on the old head" }),
  worker("rw-review", "atlas gate (rw-review)", "done"),
  worker("rw-nowork", "scratch shell (rw-nowork)", "done"),
  worker("rw-said", "scratch tidy (rw-said)", "done", { summary: "S-7Q cleared two scratch folders", updated_at: now - 30_000 }),
];
const brain = { current_work: [{ work_id: "w-run", revision: 1, title: "Atlas · 发布切换时保住运行中的任务", status: "running", attempt_session_id: "rw-run", unread_result: false }] };
const named = [
  { session_id: "rw-done", work_id: "w-looper", title: "Harbor · 代理按需读取上下文", status: "done", updated_at: new Date(now - 120_000).toISOString() },
  { session_id: "rw-review", work_id: "w-gate", title: "Atlas gate on the Mini", status: "waiting", reviewing: true },
];
const computers = { type: "computers", open_requests: 0, remote_terminal: true, computers: [{ daemon_id: MINI, name: "Lab-Mini", online: true }] };

function setup(works: (body: Record<string, unknown>) => Record<string, unknown>) {
  const secure = new Map<string, string>();
  return {
    host: {
      params: { servers: [], workers, brain },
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

async function miniPage(app: Awaited<ReturnType<typeof open>>) {
  await app.waitFor(`id:peer-${MINI}`, { timeout: 10_000 });
  await app.press(`id:peer-${MINI}`);
  await app.waitFor("id:computer-detail");
}

/** Finished is folded until opened, and stays as it was left while the app runs (so across these tests too). */
async function openFinished(app: Awaited<ReturnType<typeof open>>) {
  await app.waitFor("id:computer-detail-finished-toggle");
  if (!app.shows("id:computer-work-rw-done")) await app.press("id:computer-detail-finished-toggle");
  await app.waitFor("id:computer-work-rw-done");
}

/** A row the page draws without a press: pressing it must fail. */
async function notPressable(app: Awaited<ReturnType<typeof open>>, target: string) {
  let pressed = true;
  try {
    await app.press(target);
  } catch {
    pressed = false;
  }
  expect(pressed).toBe(false);
}

describe("A computer's Workers open their Work", () => {
  test("what asks you, what runs, what came back, then what ended (folded), each titled by its Work and opening it", async () => {
    const asked: string[][] = [];
    const app = await open(HARNESS, setup((body) => (asked.push(body.session_ids as string[]), { works: named.filter((w) => (body.session_ids as string[]).includes(w.session_id)) })));
    // The computer page's row already says what runs there.
    await app.waitFor("text:Through Desk · Online · 1 needs you · 1 working", { timeout: 10_000 });
    await miniPage(app);
    expect(app.shows("id:computer-detail-needs >> id:computer-work-rw-ask")).toBe(true);
    expect(app.shows("id:computer-detail-working >> id:computer-work-rw-run")).toBe(true);
    expect(app.texts()).toContain("Atlas · 发布切换时保住运行中的任务");
    expect(app.texts()).toContain("Working · Writing the replay test");
    // Back from its Worker and waiting on a decision: shown, not folded with what ended.
    await app.waitFor("id:computer-detail-back >> id:computer-work-rw-review");
    expect(app.texts()).toContain("Atlas gate on the Mini");
    expect(app.texts()).toContain("Reviewing · agent finished");
    await app.waitFor("text:Finished · 3");
    expect(app.shows("id:computer-work-rw-done")).toBe(false);
    await app.press("id:computer-detail-finished-toggle");
    await app.waitFor("id:computer-work-rw-done");
    // The Work's title, never the "(rw-…)" tail; the Work's word, never one read out of the summary.
    expect(app.texts()).toContain("Harbor · 代理按需读取上下文");
    expect(app.texts().some((t) => t.includes("rw-"))).toBe(false);
    expect(app.texts()).toContain("Done");
    expect(app.texts()).toContain("Ended · no Work");
    expect(app.texts().some((t) => t.includes("9/10"))).toBe(false);
    expect([...asked[0]!].sort()).toEqual(["rw-ask", "rw-done", "rw-nowork", "rw-review", "rw-run", "rw-said"]);

    // A finished Work no longer current opens its own page.
    await app.press("id:computer-work-rw-done");
    await app.waitFor("id:stub-workDetail");
    expect(app.texts()).toContain("workDetail:w-looper");
    // Back: the Mini's page as it was, Finished still open.
    await app.back();
    await app.waitFor("id:computer-work-rw-done");
    // The running one opens its current Work.
    await app.press("id:computer-work-rw-run");
    await app.waitFor("id:stub-workDetail");
    expect(app.texts()).toContain("workDetail:w-run");
    await app.back();
    // Its agent asks in its terminal: the row opens the terminal, where the answer goes.
    await app.waitFor("id:computer-work-rw-ask");
    await app.press("id:computer-work-rw-ask");
    await app.waitFor("id:stub-session");
    expect(app.texts()).toContain("session:rw-ask");
    await app.back();
    // A finished Worker of the Mini that no Work of this Brain prompted: its terminal ended there. The row leads
    // nowhere (no chevron, no press) and says where its conversation is; this app is not paired with the Mini.
    await app.waitFor("id:computer-work-rw-nowork-where");
    expect(app.texts()).toContain("Desk has nothing it wrote. Pair Lab-Mini with this app to read its conversation there, if it was kept.");
    expect(app.shows("id:computer-work-rw-nowork-there")).toBe(false);
    expect(app.shows("id:computer-work-rw-nowork-summary")).toBe(false);
    await notPressable(app, "id:computer-work-rw-nowork");
    expect(app.shows("id:stub-session")).toBe(false);
    // One that said something of itself: that, read here and called its summary (not a report), then where more may be.
    await app.waitFor("id:computer-work-rw-said-summary");
    {
      const t = app.texts();
      expect(t[t.indexOf("S-7Q cleared two scratch folders") - 1]).toBe("Last summary");
    }
    expect(app.texts()).toContain("Pair Lab-Mini with this app to read its conversation there, if it was kept.");
    expect(app.texts().some((t) => t.startsWith("Desk has nothing") && t.includes("Pair"))).toBe(true);
    await notPressable(app, "id:computer-work-rw-said");
    expect(app.shows("id:stub-session")).toBe(false);
  }, 30_000);

  test("a computer too old to name a Session's Work: rows keep their names, a finished one leads nowhere and says why", async () => {
    const app = await open(HARNESS, setup(() => ({ error: "Unknown message type: brain_session_works", code: "unknown_message_type" })));
    await miniPage(app);
    // Brain's current Work still names the running one.
    expect(app.texts()).toContain("Atlas · 发布切换时保住运行中的任务");
    await openFinished(app);
    expect(app.texts()).toContain("Harbor · 代理按需读取上下文");
    await app.waitFor("id:computer-work-rw-done-where");
    expect(app.texts()).toContain("Update Desk to open the Work of Workers on Lab-Mini.");
    await notPressable(app, "id:computer-work-rw-done");
    expect(app.shows("id:stub-session")).toBe(false);
  }, 30_000);

  test("a failed ask says only what the agent did, never \"no Work\"; a tap says it failed, Try again opens the Work", async () => {
    let fail = true;
    const app = await open(HARNESS, setup((body) => (fail ? { error: "brain_session_works timed out" } : { works: named.filter((w) => (body.session_ids as string[]).includes(w.session_id)) })));
    await miniPage(app);
    await openFinished(app);
    expect(app.texts()).not.toContain("Ended · no Work");
    expect(app.texts()).toContain("Agent finished");
    await app.press("id:computer-work-rw-done");
    await app.waitFor("id:computer-work-rw-done-note");
    expect(app.texts()).toContain("Couldn't ask Desk for its Work.");
    expect(app.shows("id:stub-workDetail")).toBe(false);
    expect(app.shows("id:stub-session")).toBe(false);
    fail = false;
    await app.press("id:computer-work-rw-done-retry");
    await app.waitFor("id:stub-workDetail");
    expect(app.texts()).toContain("workDetail:w-looper");
  }, 30_000);

  test("paired with the Mini too: a finished Worker with no Work offers its conversation there, by the computer it opens", async () => {
    const mini = { id: "s2", name: "Lab-Mini", url: "ws://mini.test:9877/ws", daemonId: MINI, daemonPublicKey: "c".repeat(64), transportKind: "manual" };
    const options = setup(() => ({ works: [] }));
    const app = await open(HARNESS, { ...options, host: { ...options.host, params: { ...options.host.params, servers: [mini] } }, network: { ...options.network, "GET http://mini.test:9877/auth-check": { status: 200 } } });
    await app.waitFor("id:computer-s2", { timeout: 10_000 });
    await app.press("id:computer-s2");
    await app.waitFor("id:computer-detail");
    // Paired and used by Desk: both said, and Use switches.
    expect(app.shows("id:computer-detail-switch")).toBe(true);
    expect(app.shows("id:computer-detail-via")).toBe(true);
    await openFinished(app);
    await app.waitFor("id:computer-work-rw-nowork-there");
    expect(app.texts()).toContain("Desk has nothing it wrote. Its conversation is on Lab-Mini if it was kept there.");
    expect(app.texts()).toContain("Switch to Lab-Mini");
    await notPressable(app, "id:computer-work-rw-nowork");
    expect(app.shows("id:stub-session")).toBe(false);
  }, 30_000);
});
