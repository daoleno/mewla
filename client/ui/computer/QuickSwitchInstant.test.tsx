import { describe, expect, open, test } from "nsh/test";
import { here, host_worker, on, phone, ready, session } from "../testing/quickSwitch";

const APP = "../FakeDaemonApp.tsx";
const say = (body: string) => ({ id: "a1", seq: 1, timestamp: new Date().toISOString(), kind: "assistant_message", role: "assistant", body });
const daemon = (body: string, name: string) => ({
  brain: { chat_thread_id: "t", host_worker }, conversations: { "brain-host": [say(body)] },
  worker_sessions: [{ ...session, name }],
});

describe("back on a computer", () => {
  test("its last thread is there at once, before it answers; never the other computer's", async () => {
    const options = phone(daemon("Desk says hello.", "desk-api"));
    const app = await open(APP, { ...options, host: { ...options.host, params: { ...options.host.params, daemons: { "127.0.0.1:2/": daemon("Lab says hello.", "lab-api") } } } });
    await ready(app);
    await app.waitFor("text:Desk says hello.", { timeout: 10_000 });
    await app.longPress("id:home-cat");
    await on(app, "Lab");
    expect(app.shows("text:Desk says hello.")).toBe(false);
    await app.waitFor("text:Lab says hello.", { timeout: 10_000 });
    // Desk does not answer any more: what it last showed is what the person sees, and it is Desk's.
    await app.host.send("app.refuseSockets", ["127.0.0.1:1/"]);
    await app.longPress("id:home-cat");
    await on(app, "Desk");
    await app.waitFor("text:Desk says hello.", { timeout: 1_000 });
    expect(app.shows("text:Lab says hello.")).toBe(false);
  }, 30_000);

  test("its Sessions too, then its own news replaces them", async () => {
    const options = phone(daemon("Desk.", "desk-api"));
    const app = await open(APP, { ...options, host: { ...options.host, params: { ...options.host.params, daemons: { "127.0.0.1:2/": daemon("Lab.", "lab-api") } } } });
    await ready(app);
    await app.host.send("links.open", { url: "mewla://sessions/w1" });
    await app.waitFor("text:desk-api", { timeout: 10_000 });
    await app.longPress("id:page-back");
    await on(app, "Lab");
    await app.waitFor("text:lab-api", { timeout: 10_000 });
    expect(app.shows("text:desk-api")).toBe(false);
    await app.host.send("app.refuseSockets", ["127.0.0.1:1/"]);
    await app.longPress("id:page-back");
    await on(app, "Desk");
    await app.waitFor("text:desk-api", { timeout: 1_000 });
    await app.host.send("app.refuseSockets", []);
    expect(here(app)).toBe("Desk");
  }, 30_000);
});
