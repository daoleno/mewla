import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, framesOf, paired, pairedTwo, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const link = (id: string, title: string) => `[${title}](mewla://brain/work/${id})`;
const reply = (id: string, seq: number, body: string) => ({ id, seq, timestamp: `2026-12-04T07:00:0${seq}.000Z`, kind: "assistant_message", role: "assistant", body });
const fresh = (id: string, title: string, more: Record<string, unknown> = {}) => ({ id, title, line: `${title}: it is done.`, at: "2026-12-04T07:00:00Z", section: "progress", ...more });
const LISTS = { needs: [], fresh: [], progress: [], stuck: [], waiting: [], done: [] };
/** A Work as the computer has it, so its page has something to show. */
const work = (work_id: string, title: string) => ({ work_id, revision: 1, title, status: "running", updated_at: "2026-12-04T07:00:00Z" });
const WORKS = [work("w1", "Fix the lamp"), work("w2", "Paint the door")];
const brain = (work_list: Record<string, unknown>, more: Record<string, unknown> = {}) => ({ host_worker: { id: "brain-host", name: "Brain", status: "running", cwd: "/home/me", command: "claude" }, chat_thread_id: "t1", current_work: WORKS, work_list: { ...LISTS, ...work_list }, ...more });
const seen = (app: { host: { posts(): unknown[] } }) => framesOf(app.host.posts() as never, "brain_told_seen").map((frame) => (frame as unknown as { told: Record<string, string[]> }).told);
/** Long enough for a row at rest on screen to count as looked at. */
const LOOK = 600;

async function app(work_list: Record<string, unknown>, more: Record<string, unknown> = {}) {
  const out = await open(APP, { host: phoneHost({ brain: brain(work_list), ...more }), storage: paired, platform: "android", width: 390, height: 844, network: expoTokenService });
  await out.waitFor("id:composer");
  return out;
}
const push = (out: Awaited<ReturnType<typeof app>>, work_list: Record<string, unknown>) => out.host.send("app.daemonPush", { type: "brain_snapshot", brain: brain(work_list) });

const at = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const list = {
  progress: [{ id: "w1", title: "Fix the lamp", project: "Lights", running_session: "s", created_at: at(35) }],
  waiting: [{ id: "w2", title: "Paint the door", project: "Doors", condition: "Primer", until: at(-120), created_at: at(31) }],
  stuck: [{ id: "w3", title: "Replace the lock", project: "Doors", condition: "Worker failed", at: at(5) }],
  done: [{ id: "d1", title: "Buy hinges", project: "Doors", at: at(15) }, { id: "d2", title: "Test bulbs", project: "Lights", at: at(45) }],
  told: { w1: ["m1"], w2: ["m2"], w3: ["m3"] },
};

describe("Work and Changes", () => {
  test("a filter and a project scope the visit, unread groups stay marked until Back, and no chat message is cleared", async () => {
    const out = await app(list);
    await out.press("id:state-control");
    await out.waitFor("label:Changes · 5 unread");
    await out.press("label:Doors");
    await out.waitFor("label:Changes · 3 unread");
    out.onDialog((dialog) => dialog.buttons.includes("Blocked") ? "Blocked" : null);
    await out.press("id:tray-menu");
    await out.waitFor("label:Clear filter · Blocked");
    await out.press("id:tray-history");
    await out.waitFor("id:work-changes");
    await out.wait(LOOK);
    expect(out.shows("id:changes-unread")).toBe(true);
    expect(out.shows("text:Buy hinges")).toBe(false);
    await out.back();
    await out.waitFor("label:Changes · 0 unread");
    expect(out.shows("id:tray-stuck >> text:Replace the lock")).toBe(true);
    await out.press("id:tray-menu");
    await out.waitFor("label:Changes · 2 unread");
    await out.press("label:All");
    await out.waitFor("label:Changes · 4 unread");
    expect(seen(out)).toEqual([]);
    await out.press("id:tray-history");
    await out.waitFor("text:Earlier");
    expect(out.texts().indexOf("Earlier")).toBeLessThan(out.texts().indexOf("Replace the lock"));
    await out.press("id:changes-New");
    expect(out.shows("text:Replace the lock")).toBe(false);
    expect(out.shows("text:Paint the door")).toBe(true);
    expect(out.shows("text:Primer")).toBe(false);
    const when = new Date(list.waiting[0]!.created_at);
    const minute = String(when.getMinutes()).padStart(2, "0");
    expect(out.texts("id:work-changes >> id:work-action").some((value) => value.includes(`:${minute}`))).toBe(true);
    expect(seen(out)).toEqual([]);
    await out.press("text:Fix the lamp");
    await out.waitFor("id:work-detail");
    await out.back();
    await out.waitFor("id:work-changes");
    expect(out.shows("id:changes-unread")).toBe(true);
    expect(out.shows("text:Replace the lock")).toBe(false);
    expect(seen(out).every((entry) => !entry.w2 && !entry.w3)).toBe(true);
  }, 30_000);

  test("on iOS a Waiting filter is direct, Done always opens the project count, search and Today go back", async () => {
    const out = await open(APP, { host: phoneHost({ brain: brain(list) }), storage: paired, platform: "ios", width: 390, height: 844, network: expoTokenService });
    await out.waitFor("text:1 in progress");
    await out.press("id:state-control");
    await out.waitFor("id:tray-waiting-toggle");
    await out.press("label:Doors");
    out.onDialog((dialog) => dialog.buttons.includes("Waiting") ? "Waiting" : null);
    await out.press("id:tray-menu");
    await out.waitFor("label:Clear filter · Waiting");
    expect(out.shows("id:tray-waiting-toggle")).toBe(false);
    expect(out.shows("id:tray-waiting >> text:Primer")).toBe(true);
    expect(out.shows("id:tray-done >> text:1")).toBe(true);
    await out.press("id:tray-done-toggle");
    await out.waitFor("text:Buy hinges");
    expect(out.count("id:tray-done-list >> id:tray-row")).toBe(1);
    await out.press("label:All");
    await out.waitUntil(() => out.count("id:tray-done-list >> id:tray-row") === 2);
    await out.press("id:tray-back");
    await out.waitFor("label:Clear filter · Waiting");
    await out.press("id:tray-menu");
    await out.waitFor("id:tray-stuck");
    await out.press("id:tray-search");
    await out.type("id:work-search", "Primer");
    await out.waitUntil(() => out.count("id:tray-row") === 1);
    expect(out.shows("text:Paint the door")).toBe(true);
    await out.press("id:tray-back");
    await out.press("id:tray-today-link");
    await out.waitFor("id:tray-calendar");
    await out.press("id:tray-back");
    expect(out.shows("id:tray-all-sessions")).toBe(true);
  }, 30_000);

  test("changing server drops the open history and filter, even when both computers use the same row IDs", async () => {
    const out = await open(APP, { host: phoneHost({ brain: brain(list) }), storage: pairedTwo, platform: "android", width: 390, height: 844, network: expoTokenService });
    await out.waitFor("text:1 in progress");
    await out.press("id:state-control");
    await out.press("label:Doors");
    await out.press("id:tray-history");
    await out.waitFor("id:work-changes");
    await out.wait(LOOK);
    await out.host.send("links.open", { url: "mewla://sessions?serverId=s2" });
    await out.waitUntil(() => out.storage()["mewla:v1:current_server_id"] === "s2");
    await out.waitFor("label:Changes · 5 unread");
    expect(out.shows("id:work-changes")).toBe(false);
    expect(seen(out)).toEqual([]);
  }, 30_000);

  test("a row below the fold or arriving under detail is unread on the next visit", async () => {
    const many = { ...list, done: Array.from({ length: 30 }, (_, i) => ({ id: "d" + i, title: "D" + i, at: at(i + 1) })) };
    const out = await app(many);
    await out.press("id:state-control");
    await out.press("id:tray-history");
    await out.waitFor("id:work-changes");
    await out.wait(LOOK);
    await out.press("text:Fix the lamp");
    await out.waitFor("id:work-detail");
    await push(out, { ...many, stuck: [...many.stuck, { id: "after", title: "Another job", at: at(1) }] });
    await out.wait(LOOK);
    await out.back();
    await out.waitFor("id:tray-back");
    await out.press("id:tray-back");
    await out.waitFor("id:changes-dot");
    await out.press("id:tray-history");
    await out.waitFor("id:work-changes");
    expect(out.shows("text:Earlier")).toBe(true);
    expect(out.texts().indexOf("Another job")).toBeLessThan(out.texts().indexOf("Earlier"));
  }, 30_000);

  test("the reply that told it, on screen in Chat, is seen there: only the Works it told of", async () => {
    const body = `${link("w1", "Fix the lamp")}\nIt shines.\n\n${link("w2", "Paint the door")}\nIt is blue.`;
    const out = await app({ fresh: [fresh("w1", "Fix the lamp"), fresh("w2", "Paint the door"), fresh("w3", "Oil the hinge")], told: { w1: ["a0", "a1"], w2: ["a1"], w3: ["a0"] } }, { conversations: { "brain-host": [reply("a1", 1, body)] } });
    await out.waitFor("id:work-header");
    await out.waitUntil(() => seen(out).length > 0);
    // The reply before it about the lamp is not on screen: that one stays new.
    expect(seen(out)).toEqual([{ w1: ["a1"], w2: ["a1"] }]);
    await out.wait(1_500);
    expect(seen(out)).toHaveLength(1);
  }, 30_000);

  test("a reply behind the open tray is not seen", async () => {
    const out = await app({ fresh: [], told: {} }, { conversations: { "brain-host": [reply("a1", 1, `${link("w1", "Fix the lamp")}\nIt shines.`)] } });
    await out.press("id:state-control");
    await out.waitFor("id:tray");
    await push(out, { fresh: [fresh("w1", "Fix the lamp")], told: { w1: ["a1"] } });
    await out.waitFor("id:tray-new");
    await out.wait(800);
    expect(seen(out)).toEqual([]);
  }, 30_000);

});
