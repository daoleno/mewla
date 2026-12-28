import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, framesOf, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";

/** A thing of three Works, one of them waiting, beside a thing of one. */
const list = {
  needs: [], fresh: [], stuck: [],
  progress: [
    { id: "w-shed", thing: "t-shed", title: "The garden shed", line: "The frame stands; the roof is next.", state: "Building", works: ["w-shed", "w-roof", "w-paint"], parts: [
      { id: "w-shed", title: "Raise the frame", state: "Building", line: "Two posts to go.", section: "progress" },
      { id: "w-roof", title: "Order the roof", state: "Comparing", section: "progress" },
      { id: "w-paint", title: "Paint it", line: "Waits for a dry week.", section: "waiting" },
    ] },
    { id: "w-boat", thing: "t-boat", title: "The boat trip", state: "Booking" },
  ],
  waiting: [],
};
const brain = (work_list: unknown, current_work: unknown[] = []) => ({ host_worker: { id: "host", name: "brain", status: "running" }, chat_thread_id: "t1", current_work, work_list });

async function page(work_list: unknown = list, current_work: unknown[] = []) {
  const app = await open(APP, { host: phoneHost({ brain: brain(work_list, current_work), replies: { brain_work_shown_set: { type: "brain_work_shown_set", work_id: "w-shed" } } }), storage: paired, platform: "android", network: expoTokenService });
  await app.waitFor("id:composer");
  await app.waitFor("label:Work, 2 in progress");
  await app.press("id:state-control");
  await app.waitFor("id:tray-progress");
  return app;
}

describe("a thing of several Works", () => {
  test("takes one row with how many it has; the row opens the thing, and a Work there its own page", async () => {
    const app = await page();
    expect(app.count("id:tray-row")).toBe(2);
    expect(app.texts()).toContain("3");
    await app.press("text:The garden shed");
    await app.waitFor("id:work-thing");
    expect(app.count("id:thing-progress >> id:tray-row")).toBe(2);
    expect(app.count("id:thing-waiting >> id:tray-row")).toBe(1);
    expect(app.texts()).toContain("The frame stands; the roof is next.");
    expect(app.texts()).toContain("Waits for a dry week");
    // Room for the sentence here; the few words only until there is one.
    expect(app.texts()).toContain("Two posts to go");
    expect(app.count("id:thing-progress >> text:Building")).toBe(0);
    expect(app.texts()).toContain("Comparing");
    await app.press("text:Order the roof");
    await app.waitFor("id:work-detail");
  }, 20_000);

  test("one Work is not a level: its row opens the Work", async () => {
    const app = await page();
    await app.press("text:The boat trip");
    await app.waitFor("id:work-detail");
    expect(app.shows("id:work-thing")).toBe(false);
  }, 20_000);

  test("⋯ › Rename names the thing, and Ask Brain takes it to Brain's chat", async () => {
    const app = await page();
    await app.press("text:The garden shed");
    await app.waitFor("id:work-thing");
    app.onDialog((dialog) => (dialog.buttons.includes("Rename") ? "Rename" : null));
    await app.press("id:work-menu");
    await app.waitFor("id:work-edit-input");
    await app.type("id:work-edit-input", " by June");
    await app.press("id:work-edit-save");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_shown_set").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_shown_set")[0]).toMatchObject({ id: "w-shed", name: "thing_name", text: "The garden shed by June" });
    await app.press("id:work-ask-brain");
    await app.waitFor("id:composer");
    await app.waitUntil(() => app.texts().some((text) => text.includes("The garden shed")));
  }, 20_000);

  test("a Work of it leads to all of them, and back to the list it was opened from; a cleared name is handed back", async () => {
    const app = await page(list, [{ work_id: "w-roof", revision: 1, title: "roof", status: "running", updated_at: "2026-05-04T10:00:00Z" }]);
    await app.press("text:The garden shed");
    await app.waitFor("id:work-thing");
    await app.press("text:Order the roof");
    await app.waitFor("id:work-detail");
    await app.press("id:work-thing-link");
    await app.waitUntil(() => !app.shows("id:work-detail"));
    expect(app.count("id:work-thing")).toBe(1);
    app.onDialog((dialog) => (dialog.buttons.includes("Rename") ? "Rename" : null));
    await app.press("id:work-menu");
    await app.waitFor("id:work-edit-input");
    await app.clear("id:work-edit-input");
    await app.press("id:work-edit-save");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_shown_set").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_shown_set")[0]).toMatchObject({ id: "w-shed", name: "thing_name", text: "" });
  }, 20_000);

  test("while one of them asks, its page is the way to the others", async () => {
    const asks = { ...list, progress: [list.progress[1]], needs: [{ ...list.progress[0], parts: list.progress[0]!.parts!.map((part) => (part.id === "w-shed" ? { ...part, section: "needs" } : part)) }] };
    const app = await open(APP, { host: phoneHost({ brain: brain(asks, [{ work_id: "w-shed", revision: 1, title: "frame", status: "running", question: "Oak or pine?", updated_at: "2026-05-04T10:00:00Z" }]) }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:composer");
    await app.host.send("links.open", { url: "mewla://brain/work/w-shed" });
    await app.waitFor("id:work-thing-link");
    await app.press("id:work-thing-link");
    await app.waitFor("id:work-thing");
    expect(app.count("id:thing-progress >> id:tray-row")).toBe(1);
    expect(app.count("id:thing-needs >> id:tray-row")).toBe(1);
  }, 20_000);

  test("the page stays with its name when its last Work comes back", async () => {
    const app = await page();
    await app.press("text:The garden shed");
    await app.waitFor("id:work-thing");
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: brain({ ...list, progress: [list.progress[1]] }) });
    await app.waitFor("text:Closed");
    expect(app.texts()).toContain("The garden shed");
    expect(app.count("id:thing-progress >> id:tray-row")).toBe(0);
  }, 20_000);

  /** The shed with two Works that came back: one that ended, one that goes on. */
  const NEWS = { ...list, told: { "w-roof": ["m1", "m2"], "w-paint": ["m3"] }, progress: [list.progress[1]], fresh: [{ ...list.progress[0], section: "progress", parts: [
    { id: "w-roof", title: "Order the roof", line: "It is ordered.", at: "2026-05-04T10:00:00Z", section: "fresh" },
    { id: "w-paint", title: "Paint it", line: "Two coats are on.", at: "2026-05-04T09:00:00Z", section: "fresh" },
    { id: "w-shed", title: "Raise the frame", line: "Two posts to go.", section: "progress" },
  ] }] };
  const WORKS = [{ work_id: "w-roof", revision: 1, title: "roof", status: "running", updated_at: "2026-05-04T10:00:00Z" }, { work_id: "w-shed", revision: 1, title: "frame", status: "running", updated_at: "2026-05-04T10:00:00Z" }];
  const told = (app: Awaited<ReturnType<typeof page>>) => framesOf(app.host.posts(), "brain_told_seen").map((frame) => (frame as unknown as { told: unknown }).told);
  const thingPage = async () => {
    const app = await open(APP, { host: phoneHost({ brain: brain(NEWS, WORKS) }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:composer");
    await app.press("id:state-control");
    await app.press("text:The garden shed");
    await app.waitFor("id:thing-fresh");
    return app;
  };

  test("what is new there stays while the page is open, and is seen when the person leaves it", async () => {
    const app = await thingPage();
    expect(app.count("id:thing-fresh >> id:tray-unread")).toBe(2);
    await app.wait(600);
    expect(told(app)).toEqual([]);
    // Seen on another device meanwhile: the row stays, its dot goes.
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: brain({ ...NEWS, told: { "w-roof": ["m1", "m2"] }, fresh: [{ ...NEWS.fresh[0], works: ["w-roof", "w-shed"], parts: [NEWS.fresh[0]!.parts[0], NEWS.fresh[0]!.parts[2]] }] }, WORKS) });
    await app.waitUntil(() => app.count("id:thing-fresh >> id:tray-unread") === 1);
    expect(app.count("id:thing-fresh >> id:tray-row")).toBe(2);
    await app.back();
    await app.waitUntil(() => told(app).length > 0);
    expect(told(app)[0]).toEqual({ "w-roof": ["m1", "m2"] });
  }, 20_000);

  test("under one Work's page it reads nothing: only that Work's news is seen", async () => {
    const app = await thingPage();
    await app.press("text:Raise the frame");
    await app.waitFor("id:work-detail");
    await app.wait(900);
    expect(told(app)).toEqual([]);
    // News of the Work whose page is open is seen there; of another it is not.
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: brain({ ...NEWS, told: { ...NEWS.told, "w-paint": ["m3", "m5"], "w-shed": ["m4"] } }, WORKS) });
    await app.waitUntil(() => told(app).length > 0);
    await app.wait(600);
    expect(told(app)).toEqual([{ "w-shed": ["m4"] }]);
    // Put away: the thing's page says what it showed before it was covered, not what came under the Work's page.
    await app.setLifecycle("background");
    await app.wait(300);
    expect(JSON.stringify(told(app))).not.toContain("m5");
  }, 20_000);
});
