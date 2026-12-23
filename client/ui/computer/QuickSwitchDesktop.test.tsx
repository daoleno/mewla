import { describe, expect, open, test } from "nsh/test";
import { settle } from "../testing/fixtures";
import { here, host_worker, on, phone } from "../testing/quickSwitch";

const APP = "../FakeDaemonApp.tsx";

describe("on a desktop window", () => {
  const mac = (daemon: Record<string, unknown> = {}) => ({ ...phone(daemon), platform: "macos" as const, width: 1440, height: 900 });

  test("a click on the computer's name opens the others under it, and one click goes; the cat still opens the computer page", async () => {
    const app = await open(APP, mac());
    await app.waitFor("id:pane-computer-switch", { timeout: 10_000 });
    await settle(app);
    await app.press("id:pane-computer-switch");
    await app.waitFor("id:computer-menu");
    expect(app.shows("id:menu-s1")).toBe(false);
    expect(app.shows("id:menu-s2-dot")).toBe(true);
    expect(app.texts()).toContain("\u2325\u23182");
    await app.press("id:menu-s3");
    await on(app, "Mini");
    expect(app.shows("id:computer-menu")).toBe(false);
    await app.press("id:home-cat");
    await app.waitFor("id:computer-page");
  }, 20_000);

  test("the palette: the start of its name, Return, there", async () => {
    const app = await open(APP, mac());
    await app.waitFor("id:pane-computer-switch", { timeout: 10_000 });
    await settle(app);
    await app.keyboard.press("mod+k");
    await app.waitFor("text:Search or run");
    await app.wait(200);
    await app.type("id:palette-command", "min");
    await app.wait(100);
    await app.keyboard.press("enter");
    await on(app, "Mini");
  }, 20_000);

  test("the number keys go by the order of pairing; in the message box too", async () => {
    const app = await open(APP, mac({ brain: { chat_thread_id: "t", host_worker } }));
    await app.waitFor("id:composer", { timeout: 10_000 });
    await settle(app);
    await app.type("id:composer", "x");
    await app.keyboard.press("cmd+alt+3");
    await on(app, "Mini");
    await app.keyboard.press("cmd+alt+1");
    await on(app, "Desk");
    await app.waitUntil(() => app.value("id:composer") === "x", { timeout: 5_000 });
  }, 20_000);

  test("the held key walks from the last computer on; Return goes, Esc stays", async () => {
    const app = await open(APP, mac());
    await app.waitFor("id:pane-computer-switch", { timeout: 10_000 });
    await settle(app);
    await app.keyboard.press("ctrl+`");
    await app.keyboard.press("ctrl+`");
    await app.waitFor("id:computer-walk-list");
    await app.keyboard.press("enter");
    await on(app, "Mini");
    await app.keyboard.press("ctrl+`");
    await app.keyboard.press("escape");
    await app.wait(300);
    expect(here(app)).toBe("Mini");
    expect(app.shows("id:computer-walk")).toBe(false);
  }, 20_000);

  test("over a terminal: Esc gives it the keyboard back, and so does coming back to its computer", async () => {
    const app = await open("../testing/OverTerminalApp.tsx", mac());
    await app.waitFor("id:pane-computer-switch", { timeout: 10_000 });
    await settle(app);
    const given = () => Number(app.storage()["fake:terminalKeys"] ?? 0);
    await app.keyboard.press("ctrl+`");
    await app.waitFor("id:computer-walk");
    expect(given()).toBe(0);
    await app.keyboard.press("escape");
    await app.waitUntil(() => given() === 1, { timeout: 5_000 });
    expect(here(app)).toBe("Desk");
    await app.keyboard.press("cmd+alt+3");
    await on(app, "Mini");
    await app.wait(300);
    expect(given()).toBe(1);
    await app.keyboard.press("ctrl+`");
    await app.keyboard.press("enter");
    await on(app, "Desk");
    await app.waitUntil(() => given() === 2, { timeout: 5_000 });
  }, 20_000);
});
