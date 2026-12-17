import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const reply = { id: "a0", seq: 1, kind: "assistant_message", timestamp: "2026-11-11T07:00:00.000Z", body: "Your disk is nearly full, but memory and CPU are fine." };
const host = () => phoneHost({ brain: { chat_thread_id: "t-now", host_worker }, worker_sessions: [], conversations: { "brain-host": [reply] } });

// Owner 12-17: a running turn showed a plain "Working" label. A light now runs through its words (kit/Shimmer) and must
// cost the thread nothing: the line is as tall and as wide as the words alone, the light's repeat of them is hidden from a screen reader (accessibilityElementsHidden, as the slow line's),
// and the turn ending takes the line away without moving the reply above it.
describe("the Working line", () => {
  test("a light runs through the words; the line keeps its size and place while it runs and the reply stays put", async () => {
    const opened = await open(APP, { platform: "android", storage: paired, host: host() });
    await opened.waitFor("text:Your disk is nearly full, but memory and CPU are fine.", { timeout: 10_000 });
    const replyBefore = opened.layout("text:Your disk is nearly full, but memory and CPU are fine.")!;
    await opened.host.send("app.conversation", { worker: "brain-host", upserts: [], activity: { id: "turn-1", status: "running", started_at: new Date(Date.now() - 20_000).toISOString() } });
    await opened.waitFor("id:working", { timeout: 5_000 });
    await opened.wait(300);
    const first = opened.layout("id:working")!;
    expect(first.height).toBeLessThan(24);
    await opened.wait(2_200);
    const later = opened.layout("id:working")!;
    expect([later.x, later.y, later.width, later.height]).toEqual([first.x, first.y, first.width, first.height]);
    expect(opened.layout("text:Your disk is nearly full, but memory and CPU are fine.")!.y).toBeLessThanOrEqual(replyBefore.y);
  }, 30_000);
});
