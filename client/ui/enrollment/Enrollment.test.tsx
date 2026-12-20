import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const asking = { id: "r1", device_name: "Firefox on Linux", platform: "web", origin: "https://desk.example.ts.net", created_at: "2026-12-20T11:00:00Z", status: "pending", ip: "203.0.113.9", via: "remote access" };
const browserHost = { params: { daemon: { brain: {} } }, handlers: { "app.origin": () => "https://desk.example.ts.net", "links.initial": () => null, "secure.get": () => null, "secure.set": () => null, "app.testFrame": () => null } };

// Security report 12-20: a page load anywhere raised "Approve new device" on every paired device, and the right number
// could be told from the decoys. Now nothing is ever raised: the person opens Add a browser and types the code.
describe("Add a browser", () => {
  async function phone(network: Record<string, unknown>) {
    const app = await open(APP, { width: 390, height: 844, host: phoneHost({ brain: {} }), storage: paired, platform: "android", network: { ...expoTokenService, ...network } as never });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    return app;
  }

  test("a paired phone opens the window, sees who asks, and types the browser's code to let it in", async () => {
    let open = false;
    const app = await phone({
      "POST http://127.0.0.1:1/enrollment/window": (request: { body?: string | null }) => {
        open = JSON.parse(request.body ?? "{}").open;
        return { status: 200, body: { open, expires_at: "2099-01-01T00:05:00Z", requests: [] } };
      },
      "GET http://127.0.0.1:1/enrollment/pending": () => ({ status: 200, body: { open, expires_at: "2099-01-01T00:05:00Z", requests: open ? [asking] : [] } }),
      "POST http://127.0.0.1:1/enrollment/approve": (request: { body?: string | null }) =>
        JSON.parse(request.body ?? "{}").code === "482913" ? { status: 200, body: { status: "approved", device_id: "b1", device_name: "Firefox on Linux" } } : { status: 409, body: "that code doesn't match" },
    });
    // Nothing is asked of the computer until the person opens it.
    expect(app.requests().some((r) => r.url.includes("/enrollment/"))).toBe(false);
    await app.press("id:home-cat");
    await app.waitFor("id:computer-add-browser", { timeout: 10_000 });
    await app.press("id:computer-add-browser");
    await app.waitFor("id:add-browser");
    await app.waitFor("id:add-browser-asking", { timeout: 5_000 });
    expect(app.texts()).toContain("Firefox on Linux");
    expect(app.texts().join(" ")).toContain("203.0.113.9 · remote access · asked");
    expect(app.texts().join(" ")).toContain("Approving gives it full use of Desk.");
    // The address is a link with copy beside it (phones and the Mac share it; a browser tab has no share sheet); the field's hint is not a code.
    expect(app.texts()).toContain("http://127.0.0.1:1");
    expect(app.shows("id:add-browser-open")).toBe(true);
    expect(app.shows("id:add-browser-share")).toBe(true);
    expect(app.texts().join(" ")).not.toContain("123 456");
    await app.press("id:add-browser-copy");
    await app.waitFor("label:Copied");
    await app.type("id:add-browser-code", "111111");
    await app.press("id:add-browser-approve");
    await app.waitFor("text:That code doesn't match.");
    await app.type("id:add-browser-code", "482 913");
    await app.press("id:add-browser-approve");
    await app.waitFor("id:add-browser-added");
    expect(app.texts()).toContain("Firefox on Linux is paired.");
    const approvals = app.requests().filter((r) => r.url.endsWith("/enrollment/approve"));
    expect(JSON.parse(approvals.at(-1)!.body ?? "{}")).toEqual({ code: "482913" });
    await app.waitFor("id:add-browser", { state: "gone", timeout: 5_000 });
  }, 30_000);

  test("Deny closes the window: whoever waits is refused", async () => {
    const posts: boolean[] = [];
    const app = await phone({
      "POST http://127.0.0.1:1/enrollment/window": (request: { body?: string | null }) => {
        posts.push(JSON.parse(request.body ?? "{}").open);
        return { status: 200, body: { open: posts.at(-1), requests: [] } };
      },
      "GET http://127.0.0.1:1/enrollment/pending": { status: 200, body: { open: true, requests: [asking] } },
    });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-add-browser", { timeout: 10_000 });
    await app.press("id:computer-add-browser");
    await app.waitFor("id:add-browser");
    await app.press("id:add-browser-deny");
    await app.waitFor("id:add-browser", { state: "gone" });
    await app.waitUntil(() => posts.join(",") === "true,false");
  }, 30_000);
});

describe("a browser that isn't paired", () => {
  test("asks nothing on load; Pair this browser shows a code, and it joins once approved", async () => {
    let polls = 0;
    const app = await open(APP, {
      host: browserHost,
      platform: "web",
      network: {
        "POST https://desk.example.ts.net/enrollment/request": { status: 201, body: { request_id: "r1", secret: "s", code: "482913", expires_at: "2099-01-01T00:00:00Z" } },
        "GET https://desk.example.ts.net/enrollment/status?id=r1&secret=s": () => {
          polls += 1;
          return { status: 200, body: polls < 2 ? { status: "pending" } : { status: "approved", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64), device_id: "d" } };
        },
      },
    });
    await app.waitFor("id:join-pair");
    await app.wait(500);
    expect(app.requests().some((r) => r.url.endsWith("/enrollment/request"))).toBe(false);
    await app.press("id:join-pair");
    await app.waitFor("id:join-code");
    expect(app.texts()).toContain("482 913");
    expect(app.texts()).toContain("Type this code on your paired device");
    expect(app.texts().join(" ")).toContain("mewla devices approve 482913");
    await app.waitFor("id:browser-join", { state: "gone", timeout: 10_000 });
  }, 20_000);

  test("with no window open, it says to open Add a browser and sends nothing more", async () => {
    const app = await open(APP, {
      host: browserHost,
      platform: "web",
      network: { "POST https://desk.example.ts.net/enrollment/request": { status: 403, body: "pairing is closed" } },
    });
    await app.waitFor("id:join-pair");
    await app.press("id:join-pair");
    await app.waitFor("text:Add a browser isn't open");
    expect(app.shows("id:join-code")).toBe(false);
    expect(app.requests().filter((r) => r.url.endsWith("/enrollment/request")).length).toBe(1);
  }, 20_000);
});

describe("a new device was paired", () => {
  const old = { id: "phone-old", name: "Pixel", added_at: "2026-01-01T00:00:00Z", last_seen_at: "2026-12-20T10:00:00Z" };
  const stranger = { id: "web-new", name: "Headless Chrome on Linux", added_at: new Date().toISOString(), last_seen_at: new Date().toISOString(), paired_from: { ip: "198.51.100.7", via: "remote access" } };

  test("what was paired before the update is not news; a device paired since is shown with Revoke, in one tap", async () => {
    let devices: unknown[] = [old];
    let revoked = "";
    const app = await open(APP, {
      width: 390, height: 844, host: phoneHost({ brain: {} }), storage: paired, platform: "android",
      network: {
        ...expoTokenService,
        "GET http://127.0.0.1:1/devices": () => ({ status: 200, body: { devices } }),
        "DELETE http://127.0.0.1:1/devices": (request: { body?: string | null }) => {
          revoked = JSON.parse(request.body ?? "{}").device_id;
          return { status: 200, body: { ok: true } };
        },
      } as never,
    });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.waitUntil(() => app.requests().some((r) => r.url.endsWith("/devices")));
    await app.wait(300);
    expect(app.shows("id:device-added")).toBe(false);
    devices = [old, stranger];
    await app.host.send("app.daemonPush", { type: "device_added", device_id: "web-new" });
    await app.waitFor("id:device-added");
    expect(app.texts()).toContain("Headless Chrome on Linux");
    expect(app.texts().join(" ")).toContain("198.51.100.7 · remote access");
    await app.press("id:device-added-revoke");
    await app.waitFor("id:device-added", { state: "gone" });
    expect(revoked).toBe("web-new");
  }, 30_000);

  test("It's mine settles it: it is not shown again on the next connect", async () => {
    let devices: unknown[] = [old];
    const app = await open(APP, {
      width: 390, height: 844, host: phoneHost({ brain: {} }), storage: paired, platform: "android",
      network: { ...expoTokenService, "GET http://127.0.0.1:1/devices": () => ({ status: 200, body: { devices } }) } as never,
    });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.waitUntil(() => app.requests().some((r) => r.url.endsWith("/devices")));
    await app.wait(300);
    devices = [old, stranger];
    await app.host.send("app.daemonPush", { type: "device_added", device_id: "web-new" });
    await app.waitFor("id:device-added");
    await app.press("id:device-added-mine");
    await app.waitFor("id:device-added", { state: "gone" });
    await app.host.send("app.daemonDrop");
    await app.wait(3000);
    expect(app.shows("id:device-added")).toBe(false);
  }, 30_000);
});
