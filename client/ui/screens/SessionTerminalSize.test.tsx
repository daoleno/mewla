import { describe, expect, open, test, type App } from "nsh/test";
import { framesOf, paired, phoneHost } from "../testing/fixtures";

/**
 * A chat opened before the computer's Session list is in (a reload, a link, a notification's cold start) read as a
 * plain terminal for that moment: the terminal behind sized the Session to the phone, 43 columns, and Claude's
 * suggested next prompt was cut and never offered (12-22).
 */
const APP = "../FakeDaemonApp.tsx";
const worker = (patch: Record<string, unknown> = {}) => ({ id: "w1", name: "squares", status: "done", cwd: "/home/me/squares", command: "claude", provider: "claude", updated_at: Date.now(), ...patch });
const transcript = [{ id: "a1", seq: 1, kind: "assistant_message", timestamp: "2026-12-22T13:00:00.000Z", body: "Wrote squares.py." }];

const sizing = (app: App) => [...framesOf(app.host.posts(), "terminal_open"), ...framesOf(app.host.posts(), "terminal_resize")].map((f) => [f.type, f.cols, f.rows]);

/** The app on a phone, a Session opened by `enter` while the computer's list is still out, its terminal measured. */
async function openedEarly(session: ReturnType<typeof worker>, enter: (app: App) => Promise<void>) {
  const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain: {}, worker_sessions: [session], holds_session_list: true, conversations: { w1: transcript } }) });
  await app.waitFor("id:composer", { timeout: 10_000 });
  await enter(app);
  await app.waitFor("id:terminal-group", { timeout: 10_000 });
  await app.nativeEvent("id:terminal-surface", "size", { cols: 43, rows: 38, keys: true });
  await app.wait(600);
  return app;
}

const listArrives = (app: App, session: ReturnType<typeof worker>) => app.host.send("app.daemonPush", { type: "worker_session_list", worker_sessions: [session] });

const ways: [string, (app: App) => Promise<void>][] = [
  ["a link", (app) => app.host.send("links.open", { url: "mewla://sessions/w1" })],
  ["a notification's tap", (app) => app.host.send("push.opened", { data: { worker_id: "w1", server_id: "s1" } })],
];

describe("a Session opened before the computer's list is in", () => {
  for (const [way, enter] of ways) {
    test(`${way}: its chat leaves the Session's size alone, and the terminal takes it when shown`, async () => {
      const app = await openedEarly(worker(), enter);
      expect(sizing(app)).toEqual([]);
      await listArrives(app, worker());
      await app.waitFor("id:session-chat", { timeout: 10_000 });
      await app.wait(600);
      expect(sizing(app)).toEqual([]);
      await app.press("id:session-mode");
      await app.waitUntil(() => sizing(app).length > 0);
      expect(sizing(app)[0]).toEqual(["terminal_open", 43, 38]);
    }, 25_000);
  }

  test("a plain terminal attaches once the list says it is one, at the grid it had measured", async () => {
    const shell = worker({ command: "zsh", provider: "" });
    const app = await openedEarly(shell, ways[0]![1]);
    expect(sizing(app)).toEqual([]);
    await listArrives(app, shell);
    await app.waitUntil(() => sizing(app).length > 0);
    expect(sizing(app)[0]).toEqual(["terminal_open", 43, 38]);
  }, 25_000);
});
