import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";
import events from "../fixture/codexHelperEvents.json";

// A Codex code-mode turn whose cells call a stored helper (owner 12-15: Brain showed "Performed 4 other actions",
// opened onto four identical "Use Tool" rows). The events are exactly what the daemon reads from the invented
// rollout daemon/work/testdata/codexhelper/helper.jsonl (TestCodexCodeModeEventsTheAppsGet keeps them so): each
// cell is what Codex recorded it ran, a cell Codex recorded nothing for is "Run code", and two of those in a row are
// one step with a count.
const APP = "../FakeDaemonApp.tsx";
const turn = events as Record<string, unknown>[];
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me/work/shop-web", command: "codex", started_at: 1_762_840_800_000, process_id: 4242 };
const brain = { chat_thread_id: "t-now", host_worker };
const RUN = /^Edited 1 file, ran 9 commands, read 2 files$/;

async function brainChat() {
  const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, conversations: { "brain-host": turn } }) });
  await app.waitFor("id:composer", { timeout: 10_000 });
  await app.waitFor("id:ledger-run", { timeout: 10_000 });
  return app;
}

describe("a Codex turn of helper cells", () => {
  test("closed, the run says what it did and what failed; no call is a bare Use Tool", async () => {
    const app = await brainChat();
    expect(app.texts().some((text) => RUN.test(text))).toBe(true);
    // The failures sit outside the summary, which a narrow screen may cut.
    expect(app.shows("text:3 failed")).toBe(true);
    expect(app.shows("text:/Use Tool|Performed \\d+ other action/")).toBe(false);
    // Closed means closed: no step, no output.
    expect(app.shows("text:/Check run 4576/")).toBe(false);
  }, 20_000);

  test("opened, each step names its act and object, with its result; the same code run twice is one step ×2", async () => {
    const app = await brainChat();
    await app.press("id:activity");
    await app.waitFor("text:/Check run 4576/", { timeout: 5_000 });
    for (const title of [/^Read README\.md$/, /^Git status/, /^Check PR #812/, /^Search “retryPayment” in src/, /^Edit .*cart\.ts$/, /^Test cart/, /^Run build/, /^Git diff/, /^Call the GitHub API/, /^Read package\.json$/, /^Navigate http:\/\/localhost:4173\/cart/]) {
      expect(app.texts().some((text) => title.test(text))).toBe(true);
    }
    expect(app.shows("text:/exit 1/")).toBe(true);
    expect(app.shows("text:/2 results/")).toBe(true);
    expect(app.shows("text:/\\+2/")).toBe(true);
    // The secret in the GitHub call's command line is masked in its row, and in its command once opened.
    expect(app.shows("text:/abcdefghijklmnopqrstu/")).toBe(false);
    await app.press("text:/^Call the GitHub API/");
    await app.waitFor("text:/^\\$ gh api/", { timeout: 5_000 });
    expect(app.shows("text:/abcdefghijklmnopqrstu/")).toBe(false);
    // One "Run code ×2" step, not two identical rows; a failed "Run code" stands alone.
    expect(app.shows("text:/^Run code  ×2$/")).toBe(true);
    expect(app.texts().filter((text) => /^Run code/.test(text)).length).toBe(2);
    expect(app.shows("id:ledger-step-repeat-list")).toBe(false);
    await app.press("text:/×2/");
    await app.waitFor("id:ledger-step-repeat-list", { timeout: 5_000 });
    expect(app.texts().filter((text) => /^Run code/.test(text)).length).toBe(4);
    // Opening the count opens none of its calls; a call opens on its own tap and the list stays.
    expect(app.shows("text:/3 open issues/")).toBe(false);
    await app.press("text:/^Run code$/ >> nth=1");
    await app.waitFor("text:/3 open issues/", { timeout: 5_000 });
    expect(app.shows("id:ledger-step-repeat-list")).toBe(true);
    await app.press("text:/×2/");
    expect(app.shows("id:ledger-step-repeat-list")).toBe(false);
  }, 20_000);

  test("a failed step opens on a tap to the end of its output", async () => {
    const app = await brainChat();
    await app.press("id:activity");
    await app.waitFor("text:/^Test cart/", { timeout: 5_000 });
    expect(app.shows("text:/Tests: 1 failed, 23 passed/")).toBe(false);
    await app.press("text:/^Test cart/");
    await app.waitFor("text:/Tests: 1 failed, 23 passed/", { timeout: 5_000 });
    // The cell that threw after its command: the script's error, never its source.
    await app.press("text:/^Run code$/");
    await app.waitFor("text:/Error: stop here/", { timeout: 5_000 });
    expect(app.shows("text:/eval\\(load|store\\(/")).toBe(false);
  }, 20_000);

  test("a Codex Session's chat shows the same run as Brain's", async () => {
    const worker = { id: "w-codex", name: "Cart fix", status: "done", cwd: "/home/me/work/shop-web", command: "codex", provider: "codex", delegated: true, started_at: 1_762_840_800_000, updated_at: Date.now() };
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [worker], conversations: { "brain-host": [], "w-codex": turn } }) });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.host.send("links.open", { url: "mewla://sessions/w-codex" });
    await app.waitFor("text:/Cart fix/", { timeout: 10_000 });
    await app.waitFor("id:ledger-run", { timeout: 10_000 });
    expect(app.texts().some((text) => RUN.test(text))).toBe(true);
    expect(app.shows("text:/Use Tool/")).toBe(false);
  }, 20_000);
});
