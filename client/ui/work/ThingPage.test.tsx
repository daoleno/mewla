import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, framesOf, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";

/** A thing of three Works, one of them waiting, beside a thing of one. */
const list = {
  needs: [], fresh: [], stuck: [],
  progress: [
    { id: "w-shed", thing: "t-shed", title: "The garden shed", line: "The frame stands; the roof is next.", state: "Building", running_session: "s", works: ["w-shed", "w-roof", "w-paint"], parts: [
      { id: "w-shed", title: "Raise the frame", state: "Building", line: "Two posts to go.", section: "progress", running_session: "s" },
      { id: "w-roof", title: "Order the roof", state: "Comparing", section: "progress", running_session: "s" },
      { id: "w-paint", title: "Paint it", line: "Waits for a dry week.", section: "waiting" },
    ] },
    { id: "w-boat", thing: "t-boat", title: "The boat trip", state: "Booking", running_session: "b" },
  ],
  waiting: [],
};
const brain = (work_list: unknown, current_work: unknown[] = []) => ({ host_worker: { id: "host", name: "brain", status: "running" }, chat_thread_id: "t1", current_work, work_list });

async function page(work_list: unknown = list, current_work: unknown[] = []) {
  const app = await open(APP, { host: phoneHost({ brain: brain(work_list, current_work), replies: { brain_work_shown_set: { type: "brain_work_shown_set", work_id: "w-shed" } } }), storage: paired, platform: "android", network: expoTokenService });
  await app.waitFor("id:composer");
  await app.waitFor("text:2 in progress");
  await app.press("id:state-control");
  await app.waitFor("id:tray-progress");
  return app;
}

describe("a thing of several Works", () => {
  test("shows the task count on the thing and opens every part on its own page", async () => {
    const app = await page();
    expect(app.count("id:tray-row")).toBe(2);
    expect(app.shows("id:tray-progress >> text:3")).toBe(false);
    await app.press("text:The garden shed");
    await app.waitFor("id:work-thing");
    expect(app.texts("id:thing-tasks")).toEqual(["3 tasks"]);
    expect(app.count("id:thing-progress >> id:tray-row")).toBe(2);
    expect(app.count("id:thing-waiting >> id:tray-row")).toBe(1);
    expect(app.texts()).toContain("The frame stands; the roof is next.");
    expect(app.texts()).toContain("Waits for a dry week.");
    // Room for the sentence here; the few words only until there is one.
    expect(app.texts()).toContain("Two posts to go.");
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
  const NEWS = { ...list, told: { "w-roof": ["m1", "m2"], "w-paint": ["m3"] }, progress: [list.progress[1]], fresh: [{ ...list.progress[0], section: "progress", running_session: "s", parts: [
    { id: "w-roof", title: "Order the roof", line: "It is ordered.", at: "2026-05-04T10:00:00Z", section: "fresh" },
    { id: "w-paint", title: "Paint it", line: "Two coats are on.", at: "2026-05-04T09:00:00Z", section: "fresh" },
    { id: "w-shed", title: "Raise the frame", line: "Two posts to go.", section: "progress", running_session: "s" },
  ] }] };
  const WORKS = [{ work_id: "w-roof", revision: 1, title: "roof", status: "running", updated_at: "2026-05-04T10:00:00Z" }, { work_id: "w-shed", revision: 1, title: "frame", status: "running", updated_at: "2026-05-04T10:00:00Z" }];
  test("older unread rows stay with the thing and do not clear Chat on Back", async () => {
    const app = await page(NEWS, WORKS);
    await app.press("text:The garden shed");
    await app.waitFor("id:thing-waiting");
    expect(app.count("id:thing-waiting >> id:tray-row")).toBe(2);
    expect(app.count("id:thing-fresh")).toBe(0);
    await app.wait(600);
    await app.back();
    await app.waitFor("id:tray-progress");
    expect(framesOf(app.host.posts(), "brain_told_seen")).toEqual([]);
  }, 30_000);
});
