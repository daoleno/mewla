// The fixture computer (FixtureApp.tsx) with two wide replies at the end of Brain's thread, a code block and a table,
// for Brain's sideways swipes on a device without the phone host: SideSwipe.test.tsx, `nsh test --target ios`.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const state = scenario();
const thread = state.conversations!["brain-host"] as Record<string, unknown>[];
const last = thread[thread.length - 1]!;
const after = (s: number) => new Date(Date.parse(String(last.timestamp)) + s * 1000).toISOString();
const code = "```sh\nGH_TOKEN=$(gh auth token -u someone) gh api \"repos/example/project/commits?path=crates/platform-android/java/ScrollBox.java&per_page=10\"\n```";
const table = ["| Problem | Cause | Fix | PR |", "|---|---|---|---|", `| Browsing takes 13–17 s | ${"every document's first paragraph is worked out again ".repeat(2)}| mark one first row | #136 |`].join("\n");
thread.push(
  { id: "wide-code", seq: Number(last.seq) + 1, kind: "assistant_message", role: "assistant", timestamp: after(1), body: `The command:\n\n${code}\n\nEnd of the code reply.` },
  { id: "wide-table", seq: Number(last.seq) + 2, kind: "assistant_message", role: "assistant", timestamp: after(2), body: `The fixes:\n\n${table}\n\nEnd of the table reply.` },
);
// Two projects among the open Work, so the tray has its chips (they are tabs: a swipe on the list moves between them).
const work = (state.brain as { current_work?: Record<string, unknown>[] } | undefined)?.current_work;
const slip = (id: string, session: string, title: string, project: string) => ({
  work_id: id, revision: 1, title: id, status: "running", unread_result: false, attempt_session_id: session, attempt_delegated: true,
  shown: { title, line: "On it", project, changed_at: new Date().toISOString() },
});
work?.push(slip("w-docs", "cache", "Ship the docs", "Docs"), slip("w-sync", "deps", "Fix sync", "Sync"), slip("w-sync2", "a11y", "Sync on resume", "Sync"));
const daemon = new FakeDaemon(state);
const secure = new Map<string, string>();
installPlatform({
  ...platform(),
  secure: { getItem: async (key) => secure.get(key) ?? null, setItem: async (key, value) => void secure.set(key, value), removeItem: async (key) => void secure.delete(key) },
  openSocket: () => daemon.open(),
});
