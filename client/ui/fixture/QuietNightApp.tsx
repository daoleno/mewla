// Brain's chat after a night of Workers (client/scripts/shots/quiet-night.js, with --entry): the hand-overs Brain settled
// without a word are `aside`, as the computer sends them (daemon/brain/chat_cards.go); a finished Work has its card, and
// Brain's words that open with a Work's link carry its card themselves. Everything is made up.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const QUIET = true;
const base = scenario();
const start = Date.now() - 100 * 60_000;
const at = (minutes: number) => new Date(start + minutes * 60_000).toISOString();
let seq = 9000;
const row = (minutes: number, event: Record<string, unknown>) => ({ id: `night-${++seq}`, seq, timestamp: at(minutes), ...event });
const said = (minutes: number, role: "user" | "assistant", body: string) => row(minutes, { kind: `${role}_message`, role, body });
const quiet = (event: Record<string, unknown>) => (QUIET ? { ...event, aside: true } : event);
const steps = (minutes: number, ...intents: string[]) => intents.map((intent) => quiet(row(minutes, {
  kind: "command", command: "true", status: "done", exit_code: 0, source: "claude_code_transcript", tool: { kind: "command", target: "true", intent, status: "done", duration_ms: 180 },
})));
const card = (minutes: number, id: string, title: string, body: string) => row(minutes, {
  kind: "status", source: "work_result", status: "session.done", title, body, work_id: id, work_session_id: `s-${id}`, session_name: title,
  unread: false, work_review_state: "resolved", work_session_state: "open", work_result_current: true,
});
const settled = row(0, { kind: "assistant_message", role: "assistant", body: "<!--needs nothing-->", source: "claude_code_transcript" });
const over = (minutes: number) => ({ ...settled, id: `night-${++seq}`, seq, timestamp: at(minutes) });

const WORKS: [string, string, string, string, number][] = [
  ["w-german", "German copy", "Translating the pricing page", "Translating", 60], ["w-photos", "Photo import", "Trying it on 2,000 pictures", "Testing", 80],
  ["w-search", "Search index", "The reviewer asked for one more test", "In review", 70], ["w-mail", "Order e-mails", "Drawing the receipts again", "Drafting", 40],
  ["w-speed", "Cart page speed", "Measuring on a slow phone", "Measuring", 55],
];
const name = (id: string) => WORKS.find((work) => work[0] === id)![1];
const events = [
  said(0, "user", "I'm off to bed. Keep going, and tell me in the morning."),
  said(1, "assistant", "Good night. Five things run, and none of them needs you."),
  quiet(card(8, "w-german", name("w-german"), "Half of the page is translated")),
  ...steps(9, "Read the reviewer's note", "Send it back for one test"), over(9),
  quiet(card(14, "w-photos", name("w-photos"), "The first 500 pictures are in")),
  quiet(card(21, "w-search", name("w-search"), "The index is built again")), over(22),
  card(33, "w-backup", "Backup drill", "Restored to a scratch database in 9 minutes, every table counted"),
  ...steps(41, "See what uses the memory", "Settle the notice"), over(41),
  quiet(card(47, "w-mail", name("w-mail"), "Two of five e-mails are drawn")), over(48),
  quiet(card(58, "w-speed", name("w-speed"), "First numbers from the slow phone")), over(59),
  ...steps(66, "Read the new pull request", "Record who reviews it"), over(66),
  said(80, "assistant", "[Upload limit](mewla://brain/work/w-limit)\nIt is live: pictures up to 200 MB go through now. I sent three large ones to be sure."),
  quiet(card(79, "w-limit", "Upload limit", "Live on both servers")),
];
const brain = base.brain as Record<string, unknown>;
const work = (id: string, title: string, status: string, patch: Record<string, unknown>) => ({ work_id: id, revision: 1, title, status, unread_result: false, updated_at: at(90), created_at: at(-200), ...patch });
const daemon = new FakeDaemon({
  ...base,
  brain: {
    ...brain, asks: [],
    current_work: [
      ...WORKS.map(([id, title, line, state, percent]) => work(id, title, "running", {
        attempt_session_id: `s-${id}`, attempt_delegated: true, summary: line, progress: { stage: "moving", percent }, shown: { title, line, state },
        worker_sessions: [{ session_id: `s-${id}`, name: title, provider: "claude", state: "running", live: true, summary: line, joined_at: at(-100), updated_at: at(90) }],
      })),
      work("w-backup", "Backup drill", "done", { shown: { title: "Backup drill", line: "Restored in 9 minutes, every table counted", status: "done" } }),
      work("w-limit", "Upload limit", "done", { shown: { title: "Upload limit", line: "Pictures up to 200 MB go through", status: "done" } }),
    ],
  },
  worker_sessions: WORKS.map(([id, title, line]) => ({ id: `s-${id}`, name: title, status: "running", command: "claude", provider: "claude", cwd: "/home/me/work", delegated: true, activity: line, running_since: at(20), started_at: at(-100), updated_at: at(90), summary: "", last_output_lines: [] })),
  conversations: { ...base.conversations, "brain-host": events },
} as never);
installPlatform({ ...platform(), openSocket: () => daemon.open() });
