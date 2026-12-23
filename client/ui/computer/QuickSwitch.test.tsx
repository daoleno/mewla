import { describe, expect, open, test } from "nsh/test";
import { paired } from "../testing/fixtures";
import { here, host_worker, on, phone, ready, ROW, session, three, view } from "../testing/quickSwitch";

const APP = "../FakeDaemonApp.tsx";

describe("a hold on a phone's header", () => {
  test("held and let go it goes to the last computer, and back; a tap still opens the computer page", async () => {
    const app = await open(APP, phone());
    await ready(app);
    await app.longPress("id:home-cat");
    await on(app, "Lab");
    // The name of the one arrived at, for a moment.
    expect(app.shows("id:computer-arrived")).toBe(true);
    await app.waitUntil(() => !app.shows("id:computer-arrived"), { timeout: 3_000 });
    await app.longPress("id:home-cat");
    await on(app, "Desk");
    await app.press("id:home-cat");
    await app.waitFor("id:computer-page");
    expect(here(app)).toBe("Desk");
  }, 20_000);

  test("the list comes up under the finger, which slides to one; let go off the list, nothing happens", async () => {
    const app = await open(APP, phone());
    await ready(app);
    await app.dragAndHold("id:home-cat", { y: ROW }, { hold: 500 });
    expect(app.shows("id:hold-s2")).toBe(true);
    expect(app.shows("id:hold-s1")).toBe(false);
    // Lab has a request open: its dot.
    expect(app.shows("id:hold-s2-dot")).toBe(true);
    expect(app.shows("id:hold-s3-dot")).toBe(false);
    await app.drop();
    await on(app, "Mini");
    expect(app.shows("id:computer-hold")).toBe(false);
    // Desk is now the last one used, first; far below the list is none of them.
    await app.drag("id:home-cat", { y: 400 }, { hold: 500 });
    await app.wait(200);
    expect(here(app)).toBe("Mini");
    expect(app.shows("id:computer-hold")).toBe(false);
  }, 20_000);

  test("a computer that is away is last, even when it was the last one used", async () => {
    const away = { ...view, computers: [{ ...view.computers[0], online: false }, view.computers[1]] };
    const app = await open(APP, phone({ computers: away }, { ...three, "mewla:v1:recent_computers": '["s1","s2"]' }));
    await ready(app);
    await app.longPress("id:home-cat");
    await on(app, "Mini");
  }, 20_000);

  test("one computer: a press held is no gesture", async () => {
    const app = await open(APP, phone({ computers: { computers: [], open_requests: 0 } }, paired));
    await ready(app);
    await app.longPress("id:home-cat");
    expect(app.shows("id:computer-hold")).toBe(false);
  }, 20_000);
});

describe("staying in place", () => {
  test("from a Session to the other's Sessions, held on Back; coming back, the same Session", async () => {
    const app = await open(APP, phone({ brain: { chat_thread_id: "t", host_worker }, worker_sessions: [session] }));
    await ready(app);
    await app.host.send("links.open", { url: "mewla://sessions/w1" });
    await app.waitFor("id:capsule-name", { timeout: 10_000 });
    await app.longPress("id:page-back");
    await on(app, "Lab");
    await app.waitFor("text:All Sessions");
    await app.longPress("id:page-back");
    await on(app, "Desk");
    await app.waitFor("id:capsule-name", { timeout: 10_000 });
    // Back from there is Brain, not the other computer's list.
    await app.press("id:page-back");
    await app.waitFor("id:home-cat");
  }, 30_000);

  test("Screen to its Screen, held on Screen's title or its Back; a tap on the title opens the same list", async () => {
    const off = (name: string) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify({ supported: true, platform: "darwin", name, disabled: true, approved: true, ready: false, permissions: [], video: "webrtc" }) });
    const base = phone();
    const app = await open(APP, { ...base, network: { ...base.network, "GET http://127.0.0.1:1/screen?video=webrtc": off("Desk"), "GET http://127.0.0.1:2/screen?video=webrtc": off("Lab") } });
    await ready(app);
    await app.press("id:home-cat");
    await app.press("id:computer-screen");
    await app.waitFor("text:Run mewla screen enable on Desk.", { timeout: 5_000 });
    await app.longPress("id:screen-title-switch");
    await on(app, "Lab");
    await app.waitFor("text:Run mewla screen enable on Lab.", { timeout: 5_000 });
    await app.longPress("id:page-back");
    await on(app, "Desk");
    await app.waitFor("text:Run mewla screen enable on Desk.", { timeout: 5_000 });
    await app.press("id:screen-title-switch");
    await app.press("id:menu-s2");
    await on(app, "Lab");
    expect(app.shows("id:screen-page")).toBe(true);
  }, 30_000);

  test("Calendar to its Calendar", async () => {
    const app = await open(APP, phone({ worker_sessions: [session] }));
    await ready(app);
    await app.host.send("links.open", { url: "mewla://calendar" });
    await app.waitFor("text:Calendar", { timeout: 10_000 });
    await app.longPress("id:page-back");
    await on(app, "Lab");
    await app.wait(300);
    expect(app.shows("id:page-back")).toBe(true);
    expect(app.shows("id:home-cat")).toBe(false);
  }, 30_000);

  test("a notification's own switch goes where it says, not where the computer was left", async () => {
    const app = await open(APP, phone({ brain: { chat_thread_id: "t", host_worker }, worker_sessions: [session] }));
    await ready(app);
    await app.host.send("links.open", { url: "mewla://calendar" });
    await app.waitFor("id:page-back", { timeout: 10_000 });
    await app.longPress("id:page-back");
    await on(app, "Lab");
    // Desk remembers its Calendar; its Session's notification opens the Session.
    await app.host.send("push.opened", { data: { worker_id: "w1", server_id: "s1" } });
    await on(app, "Desk");
    await app.waitFor("id:capsule-name", { timeout: 10_000 });
  }, 30_000);

  test("a list is where it was scrolled to on each computer", async () => {
    const many = Array.from({ length: 40 }, (_, i) => ({ ...session, id: `w${i}`, name: `task ${i}`, updated_at: Date.now() - i * 60_000 }));
    const app = await open(APP, phone({ brain: { chat_thread_id: "t", host_worker }, worker_sessions: many }));
    await ready(app);
    await app.press("id:state-control");
    await app.press("id:tray-all-sessions");
    await app.waitFor("id:sessions", { timeout: 5_000 });
    // How far the list is scrolled, by a row that is made at both places.
    await app.waitFor("text:task 12");
    const at = () => app.layout("text:task 12")?.y ?? NaN;
    const start = at();
    const top = () => start - at();
    await app.scroll("id:sessions", 600);
    await app.waitUntil(() => top() > 400);
    const left = top();
    await app.longPress("id:page-back");
    await on(app, "Lab");
    await app.waitUntil(() => top() < 2, { timeout: 4_000 });
    await app.longPress("id:page-back");
    await on(app, "Desk");
    await app.waitUntil(() => Math.abs(top() - left) < 2, { timeout: 4_000 });
  }, 30_000);

  test("a draft stays with its computer", async () => {
    const app = await open(APP, phone({ brain: { chat_thread_id: "t", host_worker } }));
    await ready(app);
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.type("id:composer", "half a thought");
    await app.longPress("id:home-cat");
    await on(app, "Lab");
    await app.waitUntil(() => app.value("id:composer") === "", { timeout: 5_000 });
    await app.longPress("id:home-cat");
    await on(app, "Desk");
    await app.waitUntil(() => app.value("id:composer") === "half a thought", { timeout: 5_000 });
  }, 30_000);
});
