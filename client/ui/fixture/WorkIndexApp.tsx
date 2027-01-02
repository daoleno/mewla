// The Work journey in client/scripts/shots/work-index.js. Only used by nsh test.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import type { WorkListRow } from "../../core/work/list";
import { FakeDaemon } from "../testing/fakeDaemon";

const at = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const jobs: [string, string, string, number][] = [
  ["Atlas 图册索引扩充与持续质量验收", "核对目录中缺失的页码", "Library", 15],
  ["绘本集：校对印刷前的文字与配图", "复核第二章插图（含封面）", "Studio", 6],
  ["Example 客户端签名更新、分批发布和失败回退", "验证失败后的回退", "Atlas", 4],
  ["Atlas：完成导出模块的 PR 复审", "复测 #327 的图层导出", "Atlas", 8],
  ["夜空图谱：核对每季的观测记录", "读观测笔记", "Observatory", 1],
  ["Maple 能在小屏上阅读长篇文章", "核对段落间距", "Maple", 2],
];
const workers: Record<string, unknown>[] = [];
const current_work: Record<string, unknown>[] = [];
const progress = jobs.map(([title, action, project, n], i): WorkListRow => {
  const parts = Array.from({ length: n }, (_, j): WorkListRow => {
    const id = `p${i}-${j}`;
    const remote = j === 1 && (i === 2 || i === 5);
    const step = !j ? action : remote ? (i === 2 ? "生成测试签名包" : "实测窄屏滚动") : `校验第 ${j + 1} 组样本`;
    const name = n === 1 ? title : step;
    const live = !j || remote;
    const session = `s-${id}`;
    if (live) workers.push({ id: session, name, delegated: true, status: remote ? "unknown" : "running", provider: "codex", command: "codex", cwd: "/project", summary: step, phase: "working", updated_at: at(1), running_since: at(10),
      ...(remote ? { computer: i === 2 ? "Atlas Build Station · 第三实验室签名工作站" : "Maple Reader · 小屏排版测试机", computer_id: (i === 2 ? "c" : "d").repeat(64), computer_quiet_since: at(3) } : {}) });
    current_work.push({
      work_id: id, title: name, revision: 1, shown: { project, title: name, state: step }, status: j ? "waiting" : "running", updated_at: at(1), unread_result: false,
      worker_sessions: live ? [{ session_id: session, name, summary: step, provider: "codex", state: remote ? "waiting" : "running", live: true, joined_at: at(10), updated_at: at(1) }] : [],
      thread: [{ id: "r", kind: "worker", state: "done", session_id: session, text: "已整理待核对的项目。", at: at(9) }],
      ...(i === 4 ? { progress: { stage: "moving", percent: 0, outcomes: ["春季星图", "夏季星图", "秋季星图", "冬季星图", "全年汇总"].map((text, k) => ({ id: String(k), text, weight: 1, state: k ? "todo" : "doing" })) } } : {}),
    });
    return { id, title: name, state: step, project, section: j ? "waiting" : "progress", sessions: live ? [session] : [], running_session: j ? undefined : session };
  });
  if (n === 1) return parts[0]!;
  return { id: parts[0]!.id, thing: `group-${i}`, title, project, parts, works: parts.map((p) => p.id), sessions: parts.flatMap((p) => p.sessions ?? []), running_session: parts[0]!.running_session };
});
const waiting = [
  ["图册目录已按新顺序排列", "待检查跨页图片", "Library"],
  ["Maple 阅读器的夜间配色", "待核对小屏对比度", "Maple"],
  ["核实 Atlas 的校样是否已送达", "等印刷厂回信", "Atlas"],
  ["绘本集二月版插画", "等画师交付终稿", "Studio"],
  ["检查镜像站的定时同步", "复查下一轮同步记录", "Atlas"],
  ["夜空图谱的观测计划与天气简报", "复查夜间观测报告", "Observatory"],
].map(([title, state, project], i) => {
  const id = `w${i}`;
  const until = at(-45 - i * 120);
  current_work.push({ work_id: id, title, status: "waiting", revision: 1, updated_at: at(1), shown: { project, title, state },
    ...(i < 2 ? { attention_reason: "turn_done", attention_state: "queued" } : { wake: { kind: i < 4 ? "named" : "due_retry", ref: id, until } }) });
  return { id, title, state, project, until, condition: i < 2 ? "Review" : i < 4 ? undefined : "Retry" };
});
const done = ["恢复链接", "导出笔记", "添加图注"].map((title, i) => ({ id: `d${i}`, title, project: i ? "Library" : "Studio", at: at(45 + i * 5) }));
const daemon = new FakeDaemon({
  worker_sessions: workers, calendar_items: [], conversations: {
    "brain-host": ["目录的页码怎么核对？", "我会逐章比对原稿和排版稿。", "遇到跨页插图呢？", "保留两页的页码，并标出插图的位置。"].map((body, i) => ({
      id: `message-${i}`, seq: i + 1, timestamp: at(6 - i), kind: i % 2 ? "assistant_message" : "user_message", role: i % 2 ? "assistant" : "user", body,
    })),
  },
  closed_work: done.map((row) => ({ work_id: row.id, title: row.title, status: "done", updated_at: row.at })),
  brain: { host_worker: { id: "brain-host", name: "Brain", status: "running", command: "codex", cwd: "/project" }, chat_thread_id: "thread", asks: [], current_work, open_work: [], work_list: { needs: [], fresh: [], progress, stuck: [], waiting, done } },
});
const secure = new Map<string, string>();
installPlatform({
  ...platform(),
  secure: { getItem: async (key) => secure.get(key) ?? null, setItem: async (key, value) => void secure.set(key, value), removeItem: async (key) => void secure.delete(key) },
  openSocket: () => daemon.open(),
  fetch: async (input) => new Response(JSON.stringify(/\/feed(\?|$)/.test(String(input)) ? { enabled: true, rounds: [] } : {}), { headers: { "content-type": "application/json" } }),
});
