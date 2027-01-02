import { describe, expect, open, test } from "nsh/test";
import { phoneHost } from "../testing/fixtures";
import { FIXTURE_NOW, storage } from "../fixture/scenario";

// The owner's capture (12-11, an Android phone with large text): the title read "22 running, 1 needs you", wrapped
// to two lines and overlapped the project chips under it. The title is one word now ("Work") and the counts are on the
// section labels (Needs you 1, In progress 22), which are one short line at any width, count length or text size.
const SQUEEZE = "../fixture/TraySqueezeApp.tsx";
type Counts = { needs: number; fresh: number; running: number };
type Screen = { shows(selector: string): boolean; texts(): string[]; layout(selector: string): { x: number; y: number; width: number; height: number } | null };

/** Every section label shows its count whole, on one line, inside the screen. */
const labels = (app: Screen, set: Counts, width: number) => {
  // (tray-new is also the + button's id: New's own section is found by its words.)
  for (const [id, n, label] of [["tray-needs", set.needs, "Needs you"], ["tray-progress", set.running, "In progress"]] as const) {
    if (!n) continue;
    expect(app.shows(`id:${id} >> text:${label}`)).toBe(true);
    expect(app.shows(`id:${id} >> text:${n}`)).toBe(true);
  }
  const title = app.layout("id:tray-title")!;
  expect(title.height).toBeLessThan(40);
  expect(title.x + title.width).toBeLessThanOrEqual(width);
  expect(title.y + title.height).toBeLessThanOrEqual(app.layout("id:tray-projects")!.y);
};

describe("the tray's title and the counts on its sections", () => {
  test("the phone's title is Work, one line clear of the project chips, from 320 to 412, with every count length", async () => {
    const sets: Counts[] = [{ needs: 1, fresh: 0, running: 22 }, { needs: 1, fresh: 1, running: 3 }, { needs: 12, fresh: 14, running: 17 }, { needs: 120, fresh: 150, running: 999 }];
    for (const width of [320, 360, 390, 412]) {
      for (const set of sets) {
        const phone = await open(SQUEEZE, { platform: "android", width, height: 800, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
        await phone.waitFor("id:state-control", { timeout: 15_000 });
        await phone.waitFor("text:3 running", { timeout: 15_000 });
        await phone.host.send("squeeze.set", set);
        await phone.press("id:state-control");
        await phone.waitFor("id:tray-projects", { timeout: 10_000 });
        await phone.waitUntil(() => phone.shows(`id:tray-progress >> text:${set.running}`), { timeout: 10_000 });
        expect(phone.texts()).toContain("Work");
        labels(phone, set, width);
      }
    }
  }, 240_000);

  test("the wide pane's title is Work too, and its sections count; no sentence to measure", async () => {
    const wide = await open(SQUEEZE, { platform: "web", width: 1280, height: 800, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
    await wide.waitFor("id:tray-progress", { timeout: 15_000 });
    await wide.host.send("squeeze.set", { needs: 1, fresh: 1, running: 22 });
    await wide.waitUntil(() => wide.shows("id:tray-progress >> text:22"), { timeout: 10_000 });
    expect(wide.texts()).toContain("Work");
    expect(wide.shows("id:tray-needs >> text:1")).toBe(true);
    expect(wide.texts()).not.toContain("New");
    expect(wide.shows("id:tray-done >> text:1")).toBe(true);
  }, 60_000);

  test("the Mac's pane at its least (240) too", async () => {
    const base = phoneHost({});
    const host = { ...base, params: { ...(base.params ?? {}), devScript: { traySqueeze: "busy" } } };
    const app = await open("../fixture/MacFixtureApp.tsx", { platform: "macos", width: 1280, height: 800, storage, host, clock: { time: FIXTURE_NOW } });
    await app.waitFor("id:tray-progress", { timeout: 15_000 });
    expect(app.texts()).toContain("Work");
    expect(app.shows("id:tray-needs >> text:12")).toBe(true);
    expect(app.texts()).toContain("14");
    expect(app.shows("id:tray-progress >> text:17")).toBe(true);
  }, 40_000);
});
