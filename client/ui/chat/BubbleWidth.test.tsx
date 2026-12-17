import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

// Owner 12-17: a message holding a long GitHub URL drew past the phone's left edge, the start of every line cut off.
// The message's wrapper had no width of its own, so the text's longest unbreakable run (the 40-character hash, 431 wide)
// set it, and the 84% column only moved the whole bubble. A bubble never passes the chat's width, and what has no
// break in it wraps inside.
const APP = "../FakeDaemonApp.tsx";
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const brain = { chat_thread_id: "t-now", host_worker };
const at = (s: number) => `2026-11-12T07:00:${String(s).padStart(2, "0")}.000Z`;
const URL = "https://github.com/freeride-ai/wendao/blob/7866c2d03bd3fa19e73f43c5cfd1cf6b8191f8fb/data/raw/constituents/WENDAO_BBG_API_20261216.xlsx";
const HEX = "7866c2d03bd3fa19e73f43c5cfd1cf6b8191f8fb".repeat(4).slice(0, 150);
const SHOT = { name: "chat.png", path: "/state/uploads/chat.png", content_type: "image/png" };
const PIXEL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==";

const BODIES: Record<string, string> = {
  "a GitHub URL, then words": `${URL}\n\n他啥意思`,
  "150 characters with no separator": HEX,
  "Chinese and Latin with a long path": `看看这个路径 /home/me/workspace/mewla/client/ui/chat/TimelineRowsWithAVeryLongNameThatNeverBreaks.tsx 为什么 overflow 了`,
};

async function thread(body: string, width: number, attachments: unknown[] = []) {
  const events = [{ id: "u1", seq: 1, timestamp: at(1), kind: "user_message", role: "user", body, attachments }, { id: "a1", seq: 2, timestamp: at(2), kind: "assistant_message", role: "assistant", body: `Here: ${URL}` }];
  const app = await open(APP, { platform: "android", width, height: 844, storage: paired, host: phoneHost({ brain, conversations: { "brain-host": events }, replies: { codex_asset: { type: "codex_asset", data_url: PIXEL } } }) });
  await app.waitFor("id:user-message", { timeout: 10_000 });
  await app.wait(500);
  return app;
}

describe("a long unbroken run in a message", () => {
  for (const [name, body] of Object.entries(BODIES)) {
    for (const width of [390, 360, 1280]) {
      test(`stays inside the chat and wraps: ${name}, ${width} wide`, async () => {
        const app = await thread(body, width);
        const bubble = app.layout("id:user-message")!;
        const text = app.layout("id:user-message-text")!;
        // The chat's column is the one Brain's reply is laid out in.
        const column = app.layout("id:reply")!;
        expect(bubble.x).toBeGreaterThanOrEqual(column.x - 0.5);
        expect(bubble.x + bubble.width).toBeLessThanOrEqual(column.x + column.width + 0.5);
        expect(text.x).toBeGreaterThanOrEqual(bubble.x);
        expect(text.x + text.width).toBeLessThanOrEqual(bubble.x + bubble.width + 0.5);
        expect(bubble.clipped).toBe(false);
        expect(text.clipped).toBe(false);
        // The row is as tall as the wrapped text: Brain's reply under it starts below the bubble.
        expect(app.layout("id:reply")!.y).toBeGreaterThanOrEqual(bubble.y + bubble.height - 0.5);
        // Laid out in a line's width at most: the longest run never stands on one line wider than the bubble.
        if (width <= 390) expect(text.height).toBeGreaterThan(24 * 2);
      }, 20_000);
    }
  }

  test("a message with a picture keeps its words inside the chat too (the owner's was one)", async () => {
    const app = await thread(BODIES["a GitHub URL, then words"]!, 390, [SHOT]);
    await app.waitFor("id:sent-pictures", { timeout: 10_000 });
    const bubble = app.layout("id:user-message")!;
    const pictures = app.layout("id:sent-pictures")!;
    expect(bubble.x).toBeGreaterThanOrEqual(0);
    expect(bubble.x + bubble.width).toBeLessThanOrEqual(390.5);
    expect(pictures.x + pictures.width).toBeLessThanOrEqual(390.5);
    expect(bubble.clipped).toBe(false);
  }, 20_000);

  test("Brain's reply with the same URL wraps inside the chat", async () => {
    const app = await thread("go", 390);
    const reply = app.layout("id:reply")!;
    expect(reply.x).toBeGreaterThanOrEqual(0);
    expect(reply.x + reply.width).toBeLessThanOrEqual(390.5);
    expect(reply.clipped).toBe(false);
    expect(reply.height).toBeGreaterThan(24 * 2);
  }, 20_000);
});
