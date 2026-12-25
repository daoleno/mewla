import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";

/** The app on `platform`, whose host answers `update.restart` with `answer`; `shown`: what was on screen as it was called. */
async function start(platform: "android" | "ios", answer: () => null) {
  const shown: boolean[] = [];
  let app: Awaited<ReturnType<typeof open>> | null = null;
  const host = phoneHost({ brain: {} }, { "update.restart": () => {
    shown.push(app!.shows("id:home-cat"));
    return answer();
  } });
  app = await open(APP, { platform, storage: { ...paired }, network: expoTokenService, host });
  await app.waitFor("id:home-cat", { timeout: 10_000 });
  return { app, shown };
}

// NSH's Android keeps what the old code's views were bound to for the new code's views of the same ids (shell/cleared.ts).
describe("the app's code starting again in place", () => {
  test("Android: every view is gone before the host starts the new code", async () => {
    const { app, shown } = await start("android", () => null);
    await app.host.send("app.restartCode");
    expect(shown).toEqual([false]);
    expect(app.shows("id:home-cat")).toBe(false);
  }, 30_000);

  test("Android: refused, the app is back as it was", async () => {
    const { app, shown } = await start("android", () => {
      throw new Error("no package waits");
    });
    await app.host.send("app.restartCode");
    await app.waitFor("id:home-cat");
    expect(shown).toEqual([false]);
    // Tried again while the package may still be on trial: the screen stays, the host is not asked.
    await app.host.send("app.restartCode");
    expect(app.shows("id:home-cat")).toBe(true);
    expect(shown).toEqual([false]);
  }, 30_000);

  test("iPhone: nothing to clear, the old screen stays until the new code draws", async () => {
    const { app, shown } = await start("ios", () => null);
    await app.host.send("app.restartCode");
    expect(shown).toEqual([true]);
  }, 30_000);
});
