// Two Works whose question has long choices (client/scripts/shots/work-choice-wrap.js, with --entry): the Work page's
// answer chips must wrap inside the card, Chinese and English, the pick kept.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const WORKS = [
  { id: "w-zh", title: "0G 邮件真实发送测试", question: "0G 的邮件还没真实发过一封（只测了模拟接口）。真实测试要一个托管在 Cloudflare 上的发信域名、开通 Email Sending 并通过域名验证。用哪种方式测？", ask: "用哪种方式测？",
    choices: ["我们自己的 Cloudflare 账号 + 一个测试子域名", "等 0G 按清单配好后，在正式站发一封验证", "先不测"], recommended: "等 0G 按清单配好后，在正式站发一封验证" },
  { id: "w-en", title: "ArcAIProdCloudflare", question: "Prod has zero channels. Which way do we go?", ask: "Which way do we go?",
    choices: ["Add the Gemini channel to prod now, with the same group and mappings as test", "Wait for your review of the test setup before touching prod at all", "Skip"], recommended: "Add the Gemini channel to prod now, with the same group and mappings as test" },
];
const current_work = WORKS.map((w) => ({
  work_id: w.id, revision: 1, title: w.title, status: "needs_input", unread_result: false, attempt_session_id: `mh-${w.id}`,
  question: w.question, shown: { ask: w.ask, ask_of: w.question }, choices: w.choices, recommended: w.recommended, attention_since: new Date().toISOString(),
  worker_sessions: [{ session_id: `mh-${w.id}`, name: w.title, provider: "claude", state: "running", summary: "waiting", live: true, joined_at: "2026-11-13T09:00:00Z", updated_at: "2026-11-13T09:01:00Z" }],
}));
const daemon = new FakeDaemon({
  ...base,
  calendar_items: [],
  brain: { ...(base.brain as object), current_work: [...(((base.brain as { current_work?: unknown[] }).current_work) ?? []), ...current_work] },
  replies: { ...base.replies, brain_work_action: { type: "brain_work_action", status: "ok", admission: "accepted" } },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
