import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, pairedTwo, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const at = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const host = { id: "brain-host", name: "Brain", status: "running", cwd: "/project", command: "codex" };
const storage = { ...pairedTwo, "mewla:v3:servers": pairedTwo["mewla:v3:servers"].replace("Desk", "Atlas Studio · 北区图册实验室的主工作站") };
const thread = Array.from({ length: 16 }, (_, i) => ({
  id: `m${i}`, seq: i + 1, kind: i % 2 ? "assistant_message" : "user_message", timestamp: at(20 - i), body: `${i + 1} ${"查看目录中的长篇说明。".repeat(16)}`,
}));
const title = "Example 客户端签名更新、分批发布和失败回退";
const progress = Array.from({ length: 6 }, (_, i) => ({ id: `job${i}`, title: i ? `图册第 ${i} 章` : title, running_session: `run${i}`, sessions: [`run${i}`] }));
const brain = { host_worker: host, chat_thread_id: "t1", work_list: { progress } };

async function phone(platform: "android" | "ios" | "web", feed: boolean) {
  const app = await open(APP, { platform, width: 364, height: 724, storage: { ...storage, "mewla:v1:feed_on": JSON.stringify(feed ? ["s1"] : []) },
    host: phoneHost({ brain, conversations: { "brain-host": thread } }),
    network: { ...expoTokenService, "GET http://127.0.0.1:1/feed": { status: 200, body: { enabled: feed, rounds: [] } } },
  });
  await app.waitFor("text:6 in progress");
  await app.waitFor("id:brain-chat");
  await app.wait(500);
  return app;
}

describe("Work from Brain", () => {
  for (const platform of ["android", "ios", "web"] as const) for (const feed of [true, false]) {
    test(`${platform}, Feed ${feed}: the header keeps its controls, words and bounds on open and close`, async () => {
      const app = await phone(platform, feed);
      const header = () => ["home-header", "home-title", "home-computer", "home-cat-sprite", "state-control", "state-dot-ink", "state-words", "brain-menu"].map((id) => {
        const box = app.layout(id === "home-header" ? "id:home-header" : `id:home-header >> id:${id}`);
        return box ? [id, box.x, box.y, box.width, box.height] : [id];
      });
      expect(app.shows("id:box-cat")).toBe(feed);
      expect(app.shows("id:home-cat-sprite")).toBe(!feed);
      expect(app.shows("id:home-computer")).toBe(true);
      const before = header();
      await app.press("id:state-control");
      await app.waitFor("id:tray-progress");
      await app.wait(400);
      expect(header()).toEqual(before);
      expect(app.shows("id:box-cat")).toBe(feed);
      expect(app.shows("id:home-cat-sprite")).toBe(!feed);
      expect(app.texts("id:state-words")).toEqual(["6 in progress"]);
      expect(app.texts("id:row-title >> nth=0").join("")).toBe(title);
      await app.press("id:state-control");
      await app.waitUntil(() => !app.shows("id:tray-overlay"));
      expect(header()).toEqual(before);
      if (platform === "web") return;
      await app.scroll("id:brain-chat", -440);
      await app.waitFor("id:capsule-collapsed");
      await app.wait(400);
      const collapsed = header();
      expect(app.texts("id:state-words")).toEqual(["6"]);
      await app.dragAndHold("id:brain-chat", { x: -180 });
      expect(header()).toEqual(collapsed);
      await app.drop();
      await app.waitFor("id:tray-pan");
      await app.wait(500);
      expect(header()).toEqual(collapsed);
      expect(app.shows("id:capsule-collapsed")).toBe(true);
      await app.drag("id:tray-pan", { x: 180 });
      await app.waitUntil(() => !app.shows("id:tray-overlay"));
      expect(header()).toEqual(collapsed);
      await app.press("id:state-control");
      await app.waitFor("id:tray-pan");
      expect(header()).toEqual(collapsed);
      await app.press("text:图册第 1 章");
      await app.waitFor("id:work-detail");
      await app.back();
      await app.waitFor("id:tray-title");
      expect(header()).toEqual(collapsed);
      await app.back();
      await app.waitUntil(() => !app.shows("id:tray-overlay"));
      expect(header()).toEqual(collapsed);
    }, 40_000);
  }
});

const remote = "Atlas Build Station · 第三实验室签名工作站";
const worker = (id: string, summary: string, away = false) => ({
  id, name: `Studio ${id}`, provider: "codex", command: "codex", status: "running", cwd: "/project", delegated: true, summary, phase: "working",
  updated_at: at(1), ...(away ? { computer_id: "c".repeat(64), computer: remote, computer_quiet_since: at(1) } : {}),
});
const steps = [worker("old", "生成测试签名包", true), worker("second", "核对文件大小", true), worker("local", "验证回退")];
const parts = steps.map((s, i) => ({ id: `part-${i}`, title: s.summary, state: s.summary, sessions: [s.id], section: i === 2 ? "progress" : "waiting", running_session: i === 2 ? s.id : undefined }));
const group = { ...progress[0], id: parts[2]!.id, title, thing: "book", project: "Studio", parts, sessions: steps.map((s) => s.id), works: parts.map((p) => p.id), running_session: "local" };
const current_work = parts.map((part, i) => ({
  work_id: part.id, title: part.title, revision: 1, status: i === 2 ? "running" : "waiting", updated_at: at(1),
  shown: { title: part.title, state: part.state, steps: [{ at: at(2), kind: "delivered", text: "已整理样本", session_id: steps[i]!.id }] },
  worker_sessions: [{ session_id: steps[i]!.id, name: steps[i]!.name, summary: part.state, state: "running", live: true, joined_at: at(10), updated_at: at(1) }],
}));
const grouped = { ...brain, current_work, work_list: { progress: [group, { ...progress[1], project: "Archive" }] } };

describe("Reading a Work row", () => {
  test("independent targets open the affected device, all tasks, Activity and the right Session, and return to search", async () => {
    const app = await open(APP, { platform: "android", storage, host: phoneHost({ brain: grouped, worker_sessions: steps }), network: expoTokenService, width: 364, height: 724 });
    await app.waitFor("text:2 in progress");
    await app.press("id:state-control");
    await app.waitFor("text:1 offline");
    expect(app.shows("text:验证回退")).toBe(true);
    expect(app.shows(`text:${remote}`)).toBe(false);
    await app.press("id:row-offline");
    await app.waitFor("id:offline-sheet");
    expect(app.shows("id:work-thing")).toBe(false);
    expect(app.count("id:offline-device")).toBe(1);
    for (const text of [remote, "Affected", "生成测试签名包", "核对文件大小", "Running", "验证回退"]) expect(app.shows(`id:offline-sheet >> text:${text}`)).toBe(true);
    await app.press("id:offline-device");
    await app.waitFor("id:computer-detail");
    await app.back();
    await app.waitFor("id:tray-title");
    await app.press("label:Archive");
    expect(app.shows("id:row-offline")).toBe(false);
    await app.press("label:All");
    app.onDialog((dialog) => dialog.buttons.includes("Device offline") ? "Device offline" : null);
    await app.press("id:tray-menu");
    await app.waitFor("label:Clear filter · Device offline");
    expect(app.count("id:tray-row")).toBe(1);
    await app.press("id:tray-search");
    await app.type("id:work-search", "更新、分批");
    await app.press("id:row-offline");
    await app.press("id:offline-work");
    await app.waitFor("id:work-thing");
    expect(app.texts("id:thing-tasks")).toEqual(["3 tasks"]);
    expect(app.count("id:work-thing >> id:tray-row")).toBe(3);
    await app.press("id:thing-progress >> id:tray-row");
    await app.waitFor("id:work-detail");
    await app.waitFor("id:work-process");
    await app.press("id:work-process");
    await app.waitFor("text:已整理样本");
    await app.press("id:work-details");
    await app.waitFor("id:work-device");
    expect(app.shows("text:Devices")).toBe(true);
    expect(app.shows("text:Sessions")).toBe(true);
    await app.press("id:work-device");
    await app.waitFor("id:computer-detail");
    await app.back();
    await app.waitFor("id:work-worker");
    await app.press("id:work-worker");
    await app.waitFor("id:session-chat");
    await app.back();
    await app.waitFor("id:work-detail");
    await app.back();
    await app.waitFor("id:work-thing");
    await app.press("id:thing-progress >> id:tray-row-session");
    await app.waitFor("id:session-chat");
    await app.back();
    await app.waitFor("id:work-thing");
    await app.back();
    await app.waitFor("id:work-search");
    expect(app.count("id:tray-row")).toBe(1);
    await app.press("id:tray-back");
    await app.press("id:row-offline");
    await app.host.send("links.open", { url: "mewla://sessions?serverId=s2" });
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] === "s2");
    expect(app.shows("id:offline-sheet")).toBe(false);
    expect(app.shows("label:Clear filter · Device offline")).toBe(false);
  }, 45_000);

  test("the drawer follows reconnection and never invents an ID or count for an old peer", async () => {
    const anonymous = { ...worker("run0", "校对页码", true), computer_id: undefined };
    const app = await open(APP, { platform: "ios", storage, host: phoneHost({ brain, worker_sessions: [anonymous] }), network: expoTokenService, width: 364, height: 724 });
    await app.waitFor("text:6 in progress");
    await app.press("id:state-control");
    await app.waitFor("id:row-offline");
    expect(app.texts("id:row-offline")).toEqual(["Offline"]);
    await app.press("id:row-offline");
    await app.waitFor("id:offline-sheet");
    expect(app.shows("id:offline-sheet >> text:Running")).toBe(false);
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: worker("run0", "复核") });
    await app.waitUntil(() => !app.shows("id:offline-sheet"));
    expect(app.shows("id:row-offline")).toBe(false);
    expect(app.shows("text:6 in progress")).toBe(true);
  }, 25_000);
});

describe("Reading at phone widths", () => {
  for (const [width, fontScale] of [[364, 1], [320, 1.6], [390, 2]] as const) {
    test(`${width} pt at text scale ${fontScale}: every shortcut is below the full title and has its own target`, async () => {
      const session = worker("run0", "", true);
      const rows = [
        { ...progress[0], state: "校对图注" },
        { id: "empty", title: "暂时没有动作", running_session: "start" },
        { id: "long", title: "Review the illustrations", running_session: "next", line: "这是一份有多个句子的长报告。".repeat(22) },
      ];
      const item = { work_id: "job0", title, status: "running", revision: 1,
        progress: { stage: "moving", percent: 82, outcomes: ["done", "doing", "todo"].map((state, i) => ({ id: String(i), text: state, state, weight: 1 })) } };
      const snapshot = { ...brain, work_list: { progress: rows }, current_work: [item] };
      const app = await open("./testing/Harness.tsx", { platform: "android", width, height: 724, fontScale, host: { params: { workers: [session], brain: snapshot } } });
      await app.waitFor("text:3 in progress");
      await app.press("id:state-control");
      await app.waitFor("id:row-offline");
      await app.wait(400);
      const titleBox = app.layout("id:row-title >> nth=0")!;
      const sessionBox = app.layout("id:tray-row-session")!;
      const offlineBox = app.layout("id:row-offline")!;
      for (const box of [sessionBox, offlineBox]) {
        expect(box.width).toBeGreaterThanOrEqual(44);
        expect(box.height).toBeGreaterThanOrEqual(44);
        expect(box.y + 1).toBeGreaterThanOrEqual(titleBox.y + titleBox.height);
        expect(box.x + box.width).toBeLessThanOrEqual(width);
      }
      expect(sessionBox.x + sessionBox.width).toBeLessThanOrEqual(offlineBox.x + 1);
      expect(titleBox.width).toBeGreaterThanOrEqual(width - 65);
      expect(app.texts("id:row-title >> nth=0").join("")).toBe(title);
      expect(app.shows("text:1/3")).toBe(true);
      expect(app.shows("text:校对图注")).toBe(true);
      expect(app.shows("id:tray-row >> nth=1 >> id:work-subline")).toBe(false);
      const report = app.layout("id:tray-row >> nth=2 >> id:work-action")!;
      expect(report.height).toBeLessThanOrEqual(42 * fontScale);
      await app.press("id:tray-row-session");
      await app.waitFor("text:session run0");
      await app.back();
      await app.press("id:row-offline");
      await app.waitFor("id:offline-sheet");
      await app.back();
      await app.waitUntil(() => !app.shows("id:offline-sheet"));
      await app.waitFor("id:tray-title");
      await app.press("id:tray-row >> nth=0");
      await app.waitFor("text:workDetail");
    }, 30_000);
  }

  test("waiting groups share filters, check times, project scope and back navigation", async () => {
    const until = at(-120);
    const waits = [
      { attention_reason: "turn_done" }, { wake: { kind: "named", ref: "Printed cover proof", until } },
      { wake: { kind: "due_retry", next_attempt_at: until } }, {},
    ].map((fields, i) => ({ ...fields, work_id: `w${i}`, revision: 1, status: "waiting", title: `Preview ${i}` }));
    const waiting = waits.map((w, i) => ({ id: w.work_id, title: w.title, state: `校对第 ${i + 1} 页`, project: i === 3 ? "Studio" : "Library" }));
    const app = await open(APP, { platform: "ios", storage, width: 364, height: 724, network: expoTokenService,
      host: phoneHost({ brain: { ...brain, current_work: waits, work_list: { waiting } } }) });
    await app.waitFor("text:4 waiting");
    await app.press("id:state-control");
    await app.press("id:tray-waiting-toggle");
    for (const group of ["review", "external", "check", "other"]) expect(app.count(`id:wait-${group} >> id:tray-row`)).toBe(1);
    const local = new Date(Date.parse(until) + 8 * 3_600_000);
    const minutes = String(local.getUTCMinutes()).padStart(2, "0");
    const wall = `${local.getUTCHours() % 12 || 12}:${minutes} ${local.getUTCHours() < 12 ? "AM" : "PM"}`;
    expect(app.texts("id:wait-check").some((line) => line.includes(wall))).toBe(true);
    await app.press("text:Preview 2");
    await app.waitFor("id:work-detail");
    expect(app.texts().some((line) => line.startsWith("Next check") && line.includes(wall))).toBe(true);
    await app.back();
    await app.waitFor("id:wait-external");
    await app.press("label:Library");
    app.onDialog((dialog) => dialog.buttons.includes("Waiting") ? "Waiting" : null);
    await app.press("id:tray-menu");
    await app.waitFor("label:Clear filter · Waiting");
    expect(app.shows("id:tray-waiting-toggle")).toBe(false);
    expect(app.shows("id:wait-other")).toBe(false);
    expect(app.count("id:tray-row")).toBe(3);
    expect(app.shows("id:wait-external >> text:校对第 2 页")).toBe(true);
    expect(app.shows("text:4 waiting")).toBe(true);
  }, 30_000);
});

test("a desktop keyboard closes Work search and the narrow Work panel in order", async () => {
  const app = await phone("web", true);
  await app.press("id:state-control");
  await app.press("id:tray-search");
  await app.type("id:work-search", "更新、分批");
  await app.waitUntil(() => app.count("id:tray-row") === 1);
  await app.keyboard.press("escape");
  await app.waitFor("id:tray-title");
  expect(app.shows("id:work-search")).toBe(false);
  await app.keyboard.press("escape");
  await app.waitUntil(() => !app.shows("id:tray-overlay"));
  await app.waitFor("id:brain-chat");
}, 20_000);

test("a report stays short on the list and can be read whole on the Work page", async () => {
  const line = "正在核对图册的全部插图，已记录缺失的页码。".repeat(14);
  const row = { id: "report", title: "Catalog 图册插图", running_session: "s", line };
  const current = { work_id: row.id, title: row.title, revision: 1, status: "running", updated_at: at(1), shown: { line } };
  const app = await open(APP, { platform: "ios", storage, width: 364, height: 724, network: expoTokenService,
    host: phoneHost({ brain: { ...brain, current_work: [current], work_list: { progress: [row] } } }) });
  await app.waitFor("text:1 in progress");
  await app.press("id:state-control");
  await app.waitFor("id:work-action");
  expect(app.layout("id:work-action")!.height).toBeLessThanOrEqual(41);
  await app.press("text:Catalog 图册插图");
  await app.waitFor("id:work-details");
  await app.press("id:work-details");
  expect(app.texts("id:work-full-line")).toContain(line);
}, 20_000);
