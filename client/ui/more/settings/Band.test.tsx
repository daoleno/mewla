import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, framesOf, paired, phoneHost } from "../../testing/fixtures";

// The switch that sends the two counts to a Xiaomi band (client/band/README.md): nobody meets it but by its link.
const APP = "../../FakeDaemonApp.tsx";
const brain = { chat_thread_id: "t-now" };

function phone(state: { shown: boolean; on: boolean; problem: string }, set: () => string | Promise<string> = () => "") {
  const calls: string[] = [];
  const host = phoneHost({ brain }, {
    "live.bandState": () => (calls.push("state"), { ...state }),
    "live.bandShow": () => (calls.push("show"), (state.shown = true), null),
    "live.bandSet": async ({ on }: { on: boolean }) => {
      calls.push(on ? "on" : "off");
      const problem = on ? await set() : "";
      state.on = on && !problem;
      return problem;
    },
    "live.countsRead": () => state.on,
  });
  return { calls, host };
}

describe("the counts on a band", () => {
  test("Settings has no such switch until its link was opened; then it turns on, and the phone registers anew", async () => {
    const { calls, host } = phone({ shown: false, on: false, problem: "" });
    const app = await open(APP, { platform: "android", storage: paired, host, network: expoTokenService });
    const refresh = () => framesOf(app.host.posts(), "register_push").at(-1)?.live_refresh === true;
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.host.send("links.open", { url: "mewla://settings" });
    await app.waitFor("id:settings-general");
    await app.waitUntil(() => calls.includes("state"));
    expect(app.shows("id:settings-band")).toBe(false);

    await app.host.send("links.open", { url: "mewla://settings/band" });
    await app.waitFor("id:settings-band");
    expect(calls).toContain("show");
    await app.press("id:settings-band");
    // The computer repeats unchanged counts for this phone from now on.
    await app.waitUntil(refresh);
    await app.press("id:settings-band");
    await app.waitUntil(() => !refresh());
    expect(calls.filter((c) => c === "on" || c === "off")).toEqual(["on", "off"]);
  }, 30_000);

  test("what stands in the way is one short line, and the switch goes back", async () => {
    const { host } = phone({ shown: true, on: false, problem: "" }, () => "permission");
    const app = await open(APP, { platform: "android", storage: paired, host });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.host.send("links.open", { url: "mewla://settings" });
    await app.waitFor("id:settings-band");
    await app.press("id:settings-band");
    await app.waitFor("text:Not allowed in Mi Fitness");
  }, 30_000);

  test("a send that failed is said beside it; an iPhone and an older Android app have none", async () => {
    const failed = phone({ shown: true, on: true, problem: "away" });
    const app = await open(APP, { platform: "android", storage: paired, host: failed.host });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.host.send("links.open", { url: "mewla://settings" });
    await app.waitFor("text:Band not connected");

    const iphone = phone({ shown: true, on: true, problem: "" });
    const ios = await open(APP, { platform: "ios", storage: paired, host: iphone.host });
    await ios.waitFor("id:composer", { timeout: 10_000 });
    await ios.host.send("links.open", { url: "mewla://settings/band" });
    await ios.waitFor("id:settings-general");
    await ios.wait(500);
    expect(ios.shows("id:settings-band")).toBe(false);
    expect(iphone.calls).toEqual([]);

    const older = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain }) });
    await older.waitFor("id:composer", { timeout: 10_000 });
    await older.host.send("links.open", { url: "mewla://settings/band" });
    await older.waitFor("id:settings-general");
    await older.wait(500);
    expect(older.shows("id:settings-band")).toBe(false);
  }, 40_000);
});
