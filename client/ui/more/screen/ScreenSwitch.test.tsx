import { describe, expect, open, test } from "nsh/test";
import { on, phone, ready } from "../../testing/quickSwitch";

/** Screen while the person moves between computers (client/DESIGN.md "Moving between computers"). */
const HARNESS = "./testing/ScreenHarness.tsx";
const PIXEL = "data:image/jpeg;base64,/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAMCAgICAgMCAgIDAwMDBAYEBAQEBAgGBgUGCQgKCgkICQkKDA8MCgsOCwkJDRENDg8QEBEQCgwSExIQEw8QEBD/yQALCAABAAEBAREA/8wABgAQEAX/2gAIAQEAAD8A0s8g/9k=";
const base = { supported: true, platform: "darwin", name: "Studio", disabled: false, approved: true, ready: true, keep_awake: true, permissions: [], video: "webrtc" };
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const DESK = { id: "s1", name: "Desk", url: "ws://desk.test:9877/ws" };
const LAPTOP = { id: "s2", name: "Laptop", url: "ws://laptop.test:9877/ws" };

type App = Awaited<ReturnType<typeof open>>;
const posts = (app: App, name: string) => app.host.posts().filter((p) => p.name === name).map((p) => p.data as Record<string, unknown>);
const openedAt = (app: App, computer: string) => posts(app, "app.socketOpened").filter((p) => String(p.url).startsWith(`ws://${computer}.test:9877/screen/viewer`)).length;
const said = (app: App, type: string) => posts(app, "app.viewerSent").flatMap((p) => p.messages as Record<string, unknown>[]).filter((m) => m.type === type);
const connected = (app: App) => app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });

const start = async (platform: "android" | "macos") => {
  const app = await open(HARNESS, {
    platform, ...(platform === "macos" ? { width: 1280, height: 800 } : {}),
    host: {
      params: { page: { name: "screen" }, recordViewer: true },
      handlers: {
        "secure.get": () => null, "secure.set": () => undefined, "secure.remove": () => undefined,
        "app.daemon": () => ({ error: "not in this test" }), "app.socketOpened": null, "app.socketClosed": null, "app.socketSent": null, "app.viewerSent": null,
        "phone.status": () => ({ supported: false, enabled: false }),
      },
    },
    network: {
      "GET http://desk.test:9877/screen?video=webrtc": json(base),
      "GET http://laptop.test:9877/screen?video=webrtc": json({ ...base, name: "Laptop" }),
    },
  });
  await app.waitUntil(() => openedAt(app, "desk") > 0);
  await connected(app);
  return app;
};

describe("Screen, from one computer to another and back", () => {
  test("back on a computer its last picture is there at once, still, until the new one shows; a computer never seen has none", async () => {
    const app = await start("android");
    await app.host.send("app.viewer", { type: "picture", image: PIXEL });
    await app.host.send("app.daemonSwitch", LAPTOP);
    await app.waitUntil(() => openedAt(app, "laptop") === 1);
    expect(app.shows("id:screen-last-picture")).toBe(false);
    await connected(app);
    await app.host.send("app.daemonSwitch", DESK);
    await app.waitFor("id:screen-last-picture");
    await app.waitUntil(() => openedAt(app, "desk") === 2);
    expect(app.shows("id:screen-last-picture")).toBe(true);
    await connected(app);
    await app.waitUntil(() => !app.shows("id:screen-last-picture"));
  });

  test("a picture that is not one is dropped", async () => {
    const app = await start("android");
    await app.host.send("app.viewer", { type: "picture", image: "https://elsewhere.test/a.jpg" });
    await app.host.send("app.daemonSwitch", LAPTOP);
    await app.waitUntil(() => openedAt(app, "laptop") === 1);
    await app.host.send("app.daemonSwitch", DESK);
    await app.waitUntil(() => openedAt(app, "desk") === 2);
    expect(app.shows("id:screen-last-picture")).toBe(false);
  });

  test("with one computer the view keeps no key from the remote and tells no picture", async () => {
    const app = await start("macos");
    await app.wait(100);
    expect(said(app, "others").filter((m) => m.on)).toEqual([]);
  });
});

describe("Screen held sideways", () => {
  test("nothing over the picture, and the rail's ⋯ held goes to the last computer; a tap on it is still the menu", async () => {
    const given = phone();
    const answers = (name: string) => json({ ...base, name });
    const app = await open("./testing/ScreenApp.tsx", {
      ...given,
      host: { ...given.host, handlers: { ...given.host.handlers, "app.socketOpened": null, "app.socketClosed": null, "app.socketSent": null } },
      network: { ...given.network, "GET http://127.0.0.1:1/screen?video=webrtc": answers("Desk"), "GET http://127.0.0.1:2/screen?video=webrtc": answers("Lab"), "GET http://127.0.0.1:1/display": json({ displays: [], available: true, video: "webrtc" }), "GET http://127.0.0.1:2/display": json({ displays: [], available: true, video: "webrtc" }) },
    });
    const views = (port: number) => posts(app, "app.socketOpened").filter((p) => String(p.url).startsWith(`ws://127.0.0.1:${port}/screen/viewer`)).length;
    await ready(app);
    await app.press("id:home-cat");
    await app.press("id:computer-screen");
    await app.waitUntil(() => views(1) === 1, { timeout: 5_000 });
    await connected(app);
    await app.host.send("app.viewer", { type: "picture", image: PIXEL });
    await app.setViewport(844, 390);
    await app.waitFor("id:screen-rail-options");
    expect(app.shows("id:screen-title-switch")).toBe(false);
    await app.press("id:screen-rail-options");
    await app.waitFor("text:Disconnect");
    await app.back();
    await app.longPress("id:screen-rail-options");
    await on(app, "Lab");
    await app.waitUntil(() => views(2) === 1, { timeout: 5_000 });
    await connected(app);
    await app.waitFor("id:screen-rail-options");
    await app.longPress("id:screen-rail-options");
    await on(app, "Desk");
    // Its last picture has the whole display, with no bar flashing by.
    await app.waitFor("id:screen-last-picture");
    expect(app.shows("id:screen-title-switch")).toBe(false);
  }, 30_000);
});
