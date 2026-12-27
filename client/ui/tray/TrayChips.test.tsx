import { describe, expect, open, test } from "nsh/test";
import { phoneHost } from "../testing/fixtures";
import { FIXTURE_NOW, storage } from "../fixture/scenario";

// The owner's capture (12-18, Android): Work's project chips swiped sideways and jumped back to the picked chip. The row
// scrolled the picked chip into view on every run of its effect, and that effect reads the tray model, which is made
// again whenever Work refreshes (every second, for the elapsed times). The row moves only when the picked chip changes.
const SQUEEZE = "../fixture/TraySqueezeApp.tsx";

describe("Work's project chips", () => {
  test("a data refresh does not move the chip row the finger left", async () => {
    const phone = await open(SQUEEZE, { platform: "android", width: 320, height: 800, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
    await phone.waitFor("id:state-control", { timeout: 15_000 });
    await phone.waitFor("text:3 running", { timeout: 15_000 });
    await phone.host.send("squeeze.set", { needs: 1, fresh: 1, running: 22 });
    await phone.press("id:state-control");
    await phone.waitFor("id:tray-projects", { timeout: 10_000 });
    const all = () => phone.layout("id:tray-project-all")!.x;
    const before = all();
    await phone.scroll("id:tray-projects", 120);
    const moved = all();
    expect(moved).toBeLessThan(before);
    // Work refreshes under the finger's rest: new counts, then the clock's ticks.
    await phone.host.send("squeeze.set", { needs: 1, fresh: 2, running: 21 });
    await phone.waitUntil(() => phone.shows("id:tray-progress >> text:21"), { timeout: 10_000 });
    await phone.wait(2500);
    expect(all()).toBe(moved);
  }, 60_000);
});
