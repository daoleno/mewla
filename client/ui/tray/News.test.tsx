import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, framesOf, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const link = (id: string, title: string) => `[${title}](mewla://brain/work/${id})`;
const reply = (id: string, seq: number, body: string) => ({ id, seq, timestamp: `2026-12-04T07:00:0${seq}.000Z`, kind: "assistant_message", role: "assistant", body });
const fresh = (id: string, title: string, more: Record<string, unknown> = {}) => ({ id, title, line: `${title}: it is done.`, at: "2026-12-04T07:00:00Z", section: "progress", ...more });
const LISTS = { needs: [], fresh: [], progress: [], stuck: [], waiting: [], done: [] };
const brain = (work_list: Record<string, unknown>) => ({ host_worker: { id: "brain-host", name: "Brain", status: "running", cwd: "/home/me", command: "claude" }, chat_thread_id: "t1", current_work: [], work_list: { ...LISTS, ...work_list } });
const seen = (app: { host: { posts(): unknown[] } }) => framesOf(app.host.posts() as never, "brain_told_seen").map((frame) => { const { work_ids, message_id } = frame as { work_ids: string[]; message_id?: string }; return message_id ? { work_ids, message_id } : { work_ids }; });

async function app(work_list: Record<string, unknown>, more: Record<string, unknown> = {}) {
  const out = await open(APP, { host: phoneHost({ brain: brain(work_list), ...more }), storage: paired, platform: "android", width: 390, height: 844, network: expoTokenService });
  await out.waitFor("id:composer");
  return out;
}
const push = (out: Awaited<ReturnType<typeof app>>, work_list: Record<string, unknown>) => out.host.send("app.daemonPush", { type: "brain_snapshot", brain: brain(work_list) });

describe("New", () => {
  test("stays while the person looks, a row opened from it too; leaving the page says it was seen", async () => {
    const list = { fresh: [fresh("w1", "Fix the lamp"), fresh("w2", "Paint the door", { section: undefined })], progress: [{ id: "w3", title: "Oil the hinge", state: "Oiling" }], told: { w1: "m1", w2: "m2" } };
    const out = await app(list);
    await out.press("id:state-control");
    await out.waitFor("id:tray-new");
    expect(out.count("id:tray-new >> id:tray-unread")).toBe(2);
    await out.press("text:Fix the lamp");
    await out.waitFor("id:work-detail");
    await out.waitUntil(() => seen(out).length === 1);
    expect(seen(out)).toEqual([{ work_ids: ["w1"] }]);
    // The computer moves it on; the page the person comes back to has not moved.
    await push(out, { ...list, fresh: [list.fresh[1]], progress: [...list.progress, { id: "w1", title: "Fix the lamp", state: "Fixing" }], told: { w2: "m2" } });
    await out.wait(300);
    await out.back();
    await out.waitFor("id:tray-new >> text:Fix the lamp");
    expect(out.count("id:tray-new >> id:tray-row")).toBe(2);
    expect(out.count("id:tray-new >> id:tray-unread")).toBe(1);
    expect(out.count("id:tray-progress >> id:tray-row")).toBe(1);
    // The page closes: what it showed is seen, and next time each row is where it belongs.
    await out.back();
    await out.waitUntil(() => seen(out).length === 2);
    expect(seen(out)[1]).toEqual({ work_ids: ["w2"] });
    await push(out, { progress: [...list.progress, { id: "w1", title: "Fix the lamp", state: "Fixing" }], done: [{ id: "w2", title: "Paint the door", at: "2026-12-04T07:00:00Z" }] });
    await out.waitUntil(() => out.count("id:tray") === 0);
    await out.press("id:state-control");
    await out.waitFor("id:tray-progress");
    expect(out.count("id:tray-new >> id:tray-row")).toBe(0);
    expect(out.count("id:tray-progress >> id:tray-row")).toBe(2);
    await out.press("id:tray-done-toggle");
    await out.waitFor("id:tray-done >> text:Paint the door");
  }, 30_000);

  test("lists five; the rest is one row that opens in place, and only what was shown is seen", async () => {
    const seven = Array.from({ length: 7 }, (_, i) => fresh(`w${i}`, `Thing ${i}`));
    const out = await app({ fresh: seven, told: Object.fromEntries(seven.map((row) => [row.id, `m-${row.id}`])) });
    await out.press("id:state-control");
    await out.waitFor("id:tray-new-more");
    expect(out.count("id:tray-new >> id:tray-row")).toBe(5);
    expect(out.texts()).toContain("2 more");
    await out.back();
    await out.waitUntil(() => seen(out).length === 1);
    expect(seen(out)[0]!.work_ids).toEqual(["w0", "w1", "w2", "w3", "w4"]);
    await out.waitUntil(() => out.count("id:tray") === 0);
    await out.press("id:state-control");
    await out.press("id:tray-new-more");
    await out.waitUntil(() => out.count("id:tray-new >> id:tray-row") === 7);
  }, 30_000);

  test("the reply that told it, on screen in Chat, is seen there: only the Works it told of", async () => {
    const body = `${link("w1", "Fix the lamp")}\nIt shines.\n\n${link("w2", "Paint the door")}\nIt is blue.`;
    const out = await app({ fresh: [fresh("w1", "Fix the lamp"), fresh("w2", "Paint the door"), fresh("w3", "Oil the hinge")], told: { w1: "a1", w2: "a1", w3: "a0" } }, { conversations: { "brain-host": [reply("a1", 1, body)] } });
    await out.waitFor("id:work-header");
    await out.waitUntil(() => seen(out).length > 0);
    expect(seen(out)).toEqual([{ work_ids: ["w1", "w2"], message_id: "a1" }]);
    await out.wait(1_500);
    expect(seen(out)).toHaveLength(1);
  }, 30_000);

  test("beside Chat on a wide window, what is new is there from the first frame; what comes later waits for Chat to show it", async () => {
    const out = await open(APP, { host: phoneHost({ brain: brain({ fresh: [fresh("w1", "Fix the lamp")], told: { w1: "a0" } }) }), storage: paired, platform: "web", width: 1280, height: 800, network: expoTokenService });
    await out.waitFor("text:Fix the lamp");
    expect(out.shows("id:tray-new >> text:Fix the lamp")).toBe(true);
    await push(out, { fresh: [fresh("w2", "Paint the door"), fresh("w1", "Fix the lamp")], told: { w1: "a0", w2: "a1" } });
    await out.wait(300);
    expect(out.count("id:tray-new >> id:tray-row")).toBe(1);
    await out.waitUntil(() => out.count("id:tray-new >> id:tray-row") === 2, { timeout: 5_000 });
  }, 30_000);

  test("a reply behind the open tray is not seen", async () => {
    const out = await app({ fresh: [], told: {} }, { conversations: { "brain-host": [reply("a1", 1, `${link("w1", "Fix the lamp")}\nIt shines.`)] } });
    await out.press("id:state-control");
    await out.waitFor("id:tray");
    await push(out, { fresh: [fresh("w1", "Fix the lamp")], told: { w1: "a1" } });
    await out.waitFor("id:tray-new");
    await out.wait(800);
    expect(seen(out)).toEqual([]);
  }, 30_000);
});
