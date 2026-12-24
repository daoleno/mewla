import type { FakeDaemonState } from "../testing/fakeDaemon";

/** Something only the person can do, with the links it is about: the longest question Needs you holds. */
export const LINKS_ASK = [
  "把下面几个页面转给 Nora，请她今天看一遍",
  "Nora 只需要看文案，不用看代码：",
  ...["pricing", "tour", "download", "changelog", "guides/first-day", "guides/teams"].map((page) => `· https://docs.example.com/preview/spring/${page}?from=review`),
  "她看完以后，把这一页也转给 Theo：",
  "· https://docs.example.com/preview/spring/press-kit?from=review",
].join("\n");
export const NEMO_ASK = "Post the Little Nemo clip to X?";
export const COPY_ASK = "Two devices edited the same note while one was offline. Which copy of the notes should stay?";

/** The scene's parts of a scripted computer: `base` gives the Sessions and Brain's thread it stands in. */
export function answerScene(base: FakeDaemonState): FakeDaemonState {
  const start = Date.now() - 6 * 3600_000;
  const at = (minutes: number) => new Date(start + minutes * 60_000).toISOString();
  const row = (id: string, minutes: number, role: "user" | "assistant", body: string) => ({ id, seq: 9000 + minutes, timestamp: at(minutes), kind: `${role}_message`, role, body });
  const block = (text: string, info = "") => `\`\`\`mewla-ask${info}\n${text}\n\`\`\``;
  const para = "The clip is cut to 24 seconds and the caption sits under it. The sound is even from start to end, and the last frame holds long enough to read.\n\n";
  const long = (id: string, minutes: number) => row(id, minutes, "assistant", `Another part merged.\n\n${"The notes are kept and the checks are green.\n\n".repeat(6)}`);
  const session = (id: string, name: string, patch: Record<string, unknown>) => ({
    id, name, status: "blocked", cwd: `/home/me/${name}`, command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: at(300), delegated: true, needs_attention: true, ...patch,
  });
  return {
    calendar_items: [],
    brain: {
      ...(base.brain as object),
      chat_thread_id: "t-now",
      current_work: [
        { work_id: "w-nemo", revision: 1, title: "Little Nemo clip", status: "running", unread_result: false },
        { work_id: "w-trial", revision: 1, title: "Pricing page", status: "needs_input", unread_result: false, question: "How long is the free trial on the pricing page?", choices: ["7 days", "14 days"], recommended: "14 days", attention_since: at(200) },
      ],
      asks: [
        { id: "a1", question: LINKS_ASK, todo: true, thread_id: "t-now", places: [{ message_id: "m-links", block: 0 }], asked_at: at(1), state: "open" },
        { id: "a2", work_id: "w-nemo", question: NEMO_ASK, choices: ["Not yet", "Post it"], recommended: "Post it", thread_id: "t-now", places: [{ message_id: "m-nemo", block: 0 }], asked_at: at(20), state: "open" },
        { id: "a3", question: COPY_ASK, choices: ["The newest edit", "Both"], recommended: "The newest edit", thread_id: "t-now", places: [{ message_id: "m-copy", block: 0 }], asked_at: at(280), state: "open" },
      ],
    },
    worker_sessions: [
      ...(base.worker_sessions ?? []).filter((s) => s.status === "running"),
      session("s-port", "search-svc", { prompt: { id: "q-port", kind: "choice", provider: "claude", title: "Port", questions: [{ header: "Port", question: "Which port should the search service listen on in the test setup?", options: [{ number: 1, label: "7700 (Recommended)", description: "What the docs say" }, { number: 2, label: "9200", description: "What prod uses" }], allows_other: true }], options: [] } }),
      session("s-plan", "onboarding", { prompt: { id: "q-plan", kind: "plan", provider: "claude", title: "Ready to code?", request: "Shorten the first run to two steps", options: [{ number: 1, label: "Yes, and auto-accept edits" }, { number: 2, label: "Yes, and approve each edit" }, { number: 3, label: "No, keep planning" }] } }),
      session("s-push", "billing", { approvals: [{ id: "ap-push", kind: "permission", tool: "Bash", summary: "git push origin billing-retry", options: [{ id: "once", label: "Allow", scope: "once" }, { id: "deny", label: "Deny", scope: "deny" }] }] }),
      session("s-login", "press-kit", { prompt: { id: "q-login", kind: "signin", provider: "claude", title: "Sign in to Claude", link: "https://claude.example.com/oauth", input: "Paste code here", options: [{ number: 1, label: "Cancel" }] } }),
    ],
    conversations: {
      ...base.conversations,
      "brain-host": [
        row("m-links", 1, "assistant", `The pages are ready.\n\n${block(LINKS_ASK)}`),
        ...Array.from({ length: 8 }, (_, i) => long(`l${i}`, 4 + i)),
        row("m-nemo", 20, "assistant", `${para.repeat(14)}${block(`${NEMO_ASK}\n- Not yet\n+ Post it`, " work=w-nemo")}`),
        ...Array.from({ length: 14 }, (_, i) => long(`k${i}`, 30 + i)),
        row("m-copy", 280, "assistant", `${para.repeat(3)}${block(`${COPY_ASK}\n+ The newest edit\n- Both`)}`),
        row("u-last", 290, "user", "ok, back later"),
      ],
    },
  };
}
