// A Work that asks a decision whose words name a file of Brain's workspace (client/scripts/shots/work-links.js, with --entry):
// the path in the question, an outcome and the report is a link, and one tap opens the file.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const FILE = "worklog/pay-plan-1218/FEEDBACK-review.md";
const NOW = new Date().toISOString();
const question = `The reviewer's notes are in, and our reply is drafted in ${FILE} section 5. Send it?`;
const outcomes = [
  { id: "a", text: `Merge the interface PRs and keep them consistent, see ${FILE}`, weight: 1, state: "doing" },
  { id: "b", text: "Tell Brain to start the next wave once both land (spec: https://example.com/pay/spec)", weight: 1, state: "todo" },
];
const work = {
  work_id: "w-links", revision: 1, title: "Pay plan v2.1", status: "needs_input", unread_result: false, attempt_session_id: "mh-w-links",
  question, shown: { ask: "Send the reply?", ask_of: question }, choices: ["Send", "Edit first"], recommended: "Send", attention_since: NOW, progress: { stage: "moving", percent: 40, outcomes },
  worker_sessions: [{ session_id: "mh-w-links", name: "reply-draft", provider: "claude", state: "running", summary: "waiting", live: true, joined_at: "2026-11-13T09:00:00Z", updated_at: "2026-11-13T09:01:00Z" }],
};
const daemon = new FakeDaemon({
  ...base,
  calendar_items: [],
  brain: { ...(base.brain as object), host_worker: { ...((base.brain as { host_worker: object }).host_worker), process_id: 4242 }, current_work: [...(((base.brain as { current_work?: unknown[] }).current_work) ?? []), work] },
  replies: {
    ...base.replies,
    session_file_exists: { type: "session_file_exists", existing: [FILE] },
    session_file_metadata: { type: "session_file_metadata", metadata: { name: "FEEDBACK-review.md", path: FILE, relative_path: FILE, kind: "markdown", content_type: "text/markdown", size: 220, modified_at: NOW, generation: "g1", too_large: false, preview_limit_bytes: 50 * 1024 * 1024 } },
    session_file_text: { type: "session_file_text", text: { content: "# Reply to the reviewer\n\n## 5. Prepayment cap\n\nNo change to the contract. The prepayment cap stays at 25,000, carried by the partner; what is not swapped in 7 days goes back in the original currency.\n", bytes_read: 220, truncated: false, generation: "g1" } },
  },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
