import { describe, expect, open, test } from "nsh/test";
import { phoneHost } from "../testing/fixtures";
import { FIXTURE_NOW, storage } from "../fixture/scenario";

// Craft plan 12-06 V13: narrowing a window (a tablet's split screen, a foldable folding) closed the open Session and
// went back to Brain. Crossing a layout's gate only adds or removes the pane: the page stays.
const APP = "../fixture/FixtureApp.tsx";
const fixture = (platform: "web" | "android", width: number, height: number) =>
  open(APP, { platform, width, height, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });

describe("narrowing a window keeps the page it shows (craft V13)", () => {
  for (const platform of ["android", "web"] as const) {
    test(`${platform}: a Session opened wide stays open at 834 and at 390`, async () => {
      const app = await fixture(platform, 1280, 800);
      await app.waitFor("id:work-card", { timeout: 20_000 });
      await app.host.send("links.open", { url: "mewla://sessions/pricing" });
      await app.waitFor("id:session-actions", { timeout: 10_000 });
      for (const [width, height] of [[834, 1194], [390, 844]] as const) {
        await app.setViewport(width, height);
        await app.wait(800);
        expect(app.shows("id:session-actions")).toBe(true);
      }
    }, 40_000);

    test(`${platform}: a Session opened from the tray at 834 stays open at 390`, async () => {
      const app = await fixture(platform, 834, 1194);
      await app.waitFor("id:work-card", { timeout: 20_000 });
      await app.press("id:state-control");
      await app.press("id:tray-progress >> id:tray-row-session >> nth=0");
      await app.waitFor("id:session-actions", { timeout: 10_000 });
      await app.setViewport(390, 844);
      await app.wait(800);
      expect(app.shows("id:session-actions")).toBe(true);
    }, 40_000);
  }
});

// Craft plan 12-06 V21 (SPEC §13 reading column, "at every width, so a tablet in portrait reads like a phone"): under the
// wide gate the thread and its composer still keep to the 760 column, centred, instead of running to the edges.
describe("a tablet in portrait reads in the column (craft V21)", () => {
  test("Brain's composer keeps to the centred 760 column at 834", async () => {
    const app = await fixture("android", 834, 1194);
    await app.waitFor("id:work-card", { timeout: 20_000 });
    const composer = app.layout("id:composer")!;
    expect(composer.width).toBeLessThanOrEqual(760);
    const left = composer.x;
    const right = 834 - (composer.x + composer.width);
    // The column is 37 from either edge; the composer keeps its own insets inside it, as on a phone.
    expect(left).toBeGreaterThan(37);
    expect(right).toBeGreaterThan(37);
    expect(Math.abs(left - right)).toBeLessThan(8);
  }, 40_000);
});
