import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

// Owner 12-04, from a person on a Gemini Brain: 「同时问brian两个work的下一步……根本看不出是两个work的回复」. Brain opens each
// Work's part with a line holding only its link; the thread draws that line as the Work, as the tray shows it.
const APP = "../FakeDaemonApp.tsx";
const now = () => new Date().toISOString();
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const brain = {
  chat_thread_id: "t-now",
  host_worker,
  current_work: [
    { work_id: "w-run", revision: 1, title: "ship-the-beta", status: "running", progress_mode: "owned", unread_result: false, updated_at: now() },
  ],
  open_work: [{ work_id: "w-queued", title: "write-the-docs", status: "open", progress_mode: "owned" }],
};
const at = (s: number) => `2026-12-04T07:00:${String(s).padStart(2, "0")}.000Z`;
const reply = (id: string, seq: number, body: string) => ({ id, seq, timestamp: at(seq), kind: "assistant_message", role: "assistant", body });
const work = (id: string, title: string) => `[${title}](mewla://brain/work/${id})`;

const TWO = [
  work("w-run", "Ship the beta"),
  "",
  "1. Run the release checks",
  "2. Tag it",
  "",
  `**${work("w-queued", "Docs")}**`,
  "",
  `Starts once ${work("w-run", "the beta")} is out.`,
  "",
  "```",
  work("w-run", "in code"),
  "```",
].join("\n");

async function brainWith(body: string, platform: "android" | "ios" = "android") {
  const app = await open(APP, { platform, width: 390, height: 844, storage: paired, host: phoneHost({ brain, conversations: { "brain-host": [reply("a1", 1, body)] } }) });
  await app.waitFor("id:composer", { timeout: 10_000 });
  await app.waitFor("id:work-header", { timeout: 10_000 });
  return app;
}

describe("a reply about two Works", () => {
  test("each part opens with its Work as the tray shows it; a link in a sentence or in code is no header", async () => {
    const app = await brainWith(TWO);
    expect(app.count("id:work-header")).toBe(2);
    const texts = app.texts();
    // The tray's names for them (not Brain's link words), in the reply's order, each above its part.
    const beta = texts.indexOf("ship the beta");
    const docs = texts.indexOf("write the docs");
    expect(beta).toBeGreaterThan(-1);
    expect(docs).toBeGreaterThan(beta);
    expect(texts.findIndex((t) => t.includes("Run the release checks"))).toBeGreaterThan(beta);
    expect(texts.findIndex((t) => t.includes("Run the release checks"))).toBeLessThan(docs);
    expect(texts).not.toContain("Ship the beta");
    expect(texts.some((t) => t.includes("mewla://brain/work/w-run)"))).toBe(true);
  }, 20_000);

  test("a header opens its Work, and Back returns to the thread", async () => {
    const app = await brainWith(TWO);
    await app.wait(300);
    await app.press("id:work-header >> nth=0");
    await app.waitFor("id:work-detail", { timeout: 10_000 });
    await app.back();
    await app.waitFor("id:home-header");
  }, 20_000);

  test("a Work named inside a sentence opens it too, never the browser", async () => {
    const app = await brainWith(TWO);
    await app.waitFor("text:the beta");
    await app.wait(300);
    await app.press("text:the beta");
    await app.waitFor("id:work-detail", { timeout: 10_000 });
    expect(app.openedUrls()).toEqual([]);
  }, 20_000);

  test("a link at the head of a part's first line heads it too; the words after it stay under it", async () => {
    const app = await brainWith(`${work("w-run", "Ship the beta")} 下一步：跑发布检查。\n\n${work("w-queued", "Docs")} is waiting on the beta.`);
    expect(app.count("id:work-header")).toBe(1);
    const texts = app.texts();
    expect(texts.indexOf("ship the beta")).toBeLessThan(texts.findIndex((t) => t.includes("下一步：跑发布检查。")));
    expect(texts).toContain("Docs is waiting on the beta.");
  }, 20_000);

  test("a Work the tray no longer lists is headed by Brain's words for it", async () => {
    const app = await brainWith(`${work("w-gone", "Old migration")}\n\nIt finished last week.`);
    expect(app.count("id:work-header")).toBe(1);
    expect(app.texts()).toContain("Old migration");
  }, 20_000);

  // Owner 12-11 21:07, 「老是出现红框内的任务无法解析的东西」: a Trigger's Work (no tray row) titled "0G Slack" read as
  // "Slack](mewla://brain/work/…) Aya …", its `[0G` taken for a terminal escape. It is headed by its title, which opens it.
  test("a Work whose title starts like an escape (\"0G …\") is still its header, never raw Markdown", async () => {
    const app = await brainWith(`${work("w-trigger", "0G Slack")}\nAya 在 12 月 PRD 那条消息下面问了一句。`);
    expect(app.count("id:work-header")).toBe(1);
    const texts = app.texts();
    expect(texts).toContain("0G Slack");
    expect(texts.some((t) => t.includes("](mewla://"))).toBe(false);
    expect(texts.some((t) => t.includes("Aya 在 12 月 PRD"))).toBe(true);
    await app.wait(300);
    await app.press("id:work-header");
    await app.waitFor("id:work-detail", { timeout: 10_000 });
    expect(app.openedUrls()).toEqual([]);
  }, 20_000);
});
