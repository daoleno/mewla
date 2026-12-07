import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";

function setup(newApp?: string) {
  const h = phoneHost({ brain: {} });
  return {
    platform: "android" as const,
    storage: paired,
    network: { ...expoTokenService },
    host: { ...h, params: { ...h.params, ...(newApp ? { newApp } : {}) } },
  };
}

// Mewla moved to ai.mewla (owner, 2026-12-07): the old app's one-time card, and its permanent row in About.
describe("the old app's way to the new one", () => {
  test("the new app is real: the cat's dot leads to the card; its one button lets the card go and About keeps one row", async () => {
    const app = await open(APP, setup("https://mewla.ai/get/android"));
    await app.waitFor("id:home-cat-update", { timeout: 10_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:moved-card");
    expect(app.shows("text:Mewla moved to a new app")).toBe(true);
    expect(app.shows("text:Install it, pair once, then remove this one")).toBe(true);
    expect(app.count("id:moved-row")).toBe(0);
    await app.press("id:moved-card-action");
    await app.waitUntil(() => !app.shows("id:moved-card"));
    expect(app.count("id:moved-row")).toBe(1);
    expect(app.shows("text:Get the new Mewla")).toBe(true);
  }, 40_000);

  test("not real yet, or not the old app: no dot, no card, no row", async () => {
    const app = await open(APP, setup());
    await app.waitFor("id:home-cat", { timeout: 10_000 });
    expect(app.shows("id:home-cat-update")).toBe(false);
    await app.press("id:home-cat");
    await app.waitFor("id:computer-settings");
    expect(app.count("id:moved-card")).toBe(0);
    expect(app.count("id:moved-row")).toBe(0);
  }, 40_000);
});
