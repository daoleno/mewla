import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me/.mewla/brain/workspace", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const brain = { chat_thread_id: "t-now", host_worker };
const FEEDBACK = "worklog/0g-sf-v21-dev-1218/FEEDBACK-mu-1218.md";
const URL = "https://example.com/spec";

// A decision card's question names a file of Brain's workspace and a web page (owner 12-18: plain text, nothing to tap).
const asked = {
  id: "claude-tool:toolu_1", seq: 1, timestamp: new Date().toISOString(), kind: "tool", tool_name: "AskUserQuestion", call_id: "toolu_1",
  choice: { kind: "AskUserQuestion", state: "pending", questions: [{ header: "mu", question: `英文回复草稿在 ${FEEDBACK} 第 5 节，规格见 ${URL}，发吗？`, multi_select: false, options: [{ label: "发" }, { label: "先改" }] }] },
};

async function card() {
  const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, conversations: { "brain-host": [asked] }, replies: { session_file_exists: { type: "session_file_exists", existing: [FEEDBACK] } } }) });
  await app.waitFor("id:request-card", { timeout: 10_000 });
  await app.waitUntil(() => framesOf(app.host.posts(), "session_file_exists").length > 0, { timeout: 10_000 });
  await app.wait(500);
  return app;
}

describe("a decision card's question links the paths and URLs it names", () => {
  test("a path of Brain's workspace opens in the preview", async () => {
    const app = await card();
    await app.press(`id:request-card >> text:${FEEDBACK}`);
    await app.waitFor("id:file-preview", { timeout: 10_000 });
    await app.waitUntil(() => framesOf(app.host.posts(), "session_file_metadata").length > 0);
    expect(framesOf(app.host.posts(), "session_file_metadata")[0]).toMatchObject({ worker_id: "brain-host", path: FEEDBACK });
  }, 30_000);

  test("a web address opens in the browser", async () => {
    const app = await card();
    await app.press(`id:request-card >> text:${URL}`);
    await app.waitUntil(() => app.openedUrls().includes(URL));
  }, 30_000);
});
