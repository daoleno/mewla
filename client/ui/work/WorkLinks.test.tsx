import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, framesOf, paired, phoneHost } from "../testing/fixtures";
import { forgetProcessMemory } from "./WorkPage";

const APP = "../FakeDaemonApp.tsx";
const now = () => new Date().toISOString();
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me/.mewla/brain/workspace", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const FEEDBACK = "worklog/0g-sf-v21-dev-1218/FEEDBACK-mu-1218.md";
const ABSOLUTE = "/home/me/worklog/plan/PLAN.md";
const URL = "https://example.com/spec";

/** The Work of owner 12-18: a decision whose words name Brain's workspace file, in a Work that has outcomes, a report and a Process. */
async function linkedWork() {
  const at = now();
  const daemon = {
    brain: {
      chat_thread_id: "t-now", host_worker,
      current_work: [{
        work_id: "w-q", revision: 1, title: "0G V2.1 开发规划", status: "needs_input", progress_mode: "waiting", unread_result: false,
        ask: "mu 回复稿发吗？", question: `英文回复草稿在 ${FEEDBACK} 第 5 节，发吗？`, choices: ["发", "先改"], recommended: "发", attention_since: at, updated_at: at,
        progress: { stage: "moving", percent: 40, outcomes: [
          { id: "a", text: `把结论写进 ${ABSOLUTE}`, weight: 1, state: "doing" },
          { id: "b", text: `规格见 ${URL}`, weight: 1, state: "todo" },
        ] },
      }],
    },
    existing: [FEEDBACK],
    replies: {
      session_file_exists: { type: "session_file_exists", existing: [FEEDBACK] },
      brain_work_detail: { type: "brain_work_detail", work: {
        work_id: "w-q", revision: 1, title: "0G V2.1 开发规划", status: "needs_input", created_at: at, updated_at: at, worker_sessions: [],
        progress: { stage: "moving", percent: 40, outcomes: [
          { id: "a", text: `把结论写进 ${ABSOLUTE}`, weight: 1, state: "doing" },
          { id: "b", text: `规格见 ${URL}`, weight: 1, state: "todo" },
        ] },
        thread: [{ id: "w1", kind: "worker", at, session_id: "%3", name: "writer", state: "done", text: `草稿在 ${FEEDBACK}` }],
      } },
    },
  };
  forgetProcessMemory();
  const app = await open(APP, { host: phoneHost(daemon), storage: paired, platform: "android", network: expoTokenService });
  await app.waitFor("id:composer");
  await app.waitUntil(() => app.texts().some((text) => /needs? you/.test(text)), { timeout: 10_000 });
  await app.host.send("links.open", { url: "mewla://brain/work/w-q" });
  await app.waitFor("id:work-ask");
  await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_detail").length >= 1);
  await app.wait(300);
  return app;
}

describe("a Work's words link the paths and URLs they name (owner 12-18)", () => {
  test("a decision's question: a path of Brain's workspace opens in the preview, read through Brain's Session", async () => {
    const app = await linkedWork();
    await app.waitUntil(() => framesOf(app.host.posts(), "session_file_exists").length > 0, { timeout: 10_000 });
    const asked = framesOf(app.host.posts(), "session_file_exists")[0] as { worker_id: string; process_id: number; paths: string[] };
    expect(asked).toMatchObject({ worker_id: "brain-host", process_id: 4242 });
    expect(asked.paths).toContain(FEEDBACK);
    await app.wait(300);
    await app.press(`id:work-ask >> text:${FEEDBACK}`);
    await app.waitFor("id:file-preview", { timeout: 10_000 });
    await app.waitUntil(() => framesOf(app.host.posts(), "session_file_metadata").length > 0);
    expect(framesOf(app.host.posts(), "session_file_metadata")[0]).toMatchObject({ worker_id: "brain-host", path: FEEDBACK });
  }, 30_000);

  test("an outcome's absolute path opens in the preview and its URL in the browser", async () => {
    const app = await linkedWork();
    await app.waitFor("id:work-outcome");
    await app.press("text:/^\\/home\\/me\\/worklog\\/plan\\/PLAN\\.md$/");
    await app.waitFor("id:file-preview", { timeout: 10_000 });
    expect(framesOf(app.host.posts(), "session_file_metadata")[0]).toMatchObject({ worker_id: "brain-host", path: ABSOLUTE });
    await app.back();
    await app.waitFor("id:work-outcomes");
    await app.press(`text:${URL}`);
    await app.waitUntil(() => app.openedUrls().includes(URL));
  }, 30_000);

  test("a Worker's report names a file in Brain's workspace: one tap opens it", async () => {
    const app = await linkedWork();
    await app.waitFor("id:work-report");
    await app.waitUntil(() => framesOf(app.host.posts(), "session_file_exists").length > 0, { timeout: 10_000 });
    await app.wait(300);
    await app.press(`id:work-report >> text:${FEEDBACK}`);
    await app.waitFor("id:file-preview", { timeout: 10_000 });
  }, 30_000);
});
