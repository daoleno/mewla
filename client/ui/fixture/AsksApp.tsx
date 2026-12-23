// What Brain asks in its replies (client/scripts/shots/asks.js, with --entry): a question with its answers, something to
// do, one answered and one Brain settled, in Brain's thread and in Needs you.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const start = Date.now() - 20 * 60_000;
const at = (minutes: number) => new Date(start + minutes * 60_000).toISOString();
const row = (id: string, minutes: number, role: "user" | "assistant", body: string) => ({ id, seq: 9000 + minutes, timestamp: at(minutes), kind: `${role}_message`, role, body });
const block = (text: string, info = "") => `\`\`\`mewla-ask${info}\n${text}\n\`\`\``;
const NEMO = { id: "a1", work_id: "w-nemo", question: "Post the Little Nemo clip to X?", choices: ["Post it", "Not yet"], recommended: "Post it" };
const COPY = { id: "a2", question: "Which copy of the notes should stay?", choices: ["The newest edit", "Both"], recommended: "The newest edit" };
const LOGIN = { id: "a3", question: "Sign in to the test store account in the open browser window", todo: true };
const events = [
  row("ask-u1", 1, "user", "And the notes?"),
  row("ask-m1", 2, "assistant", `Two devices edited the same note while one was offline, so there are two copies.\n\n${block("Which copy of the notes should stay?\n+ The newest edit\n- Both")}`),
  row("ask-u2", 4, "user", "keep the newest, and where is the clip?"),
  row("ask-m2", 6, "assistant", `${block("The newest edit", " a2 settled")}\n\nThe older copy is in the trash for 30 days.\n\nThe clip is ready: 24 seconds, with the caption below. Nothing goes out before you say so.\n\n${block("Post the Little Nemo clip to X?\n+ Post it\n- Not yet", " work=w-nemo")}\n\nThe listing check needs a sign-in that only you can do.\n\n${block("Sign in to the test store account in the open browser window")}`),
];
const brain = base.brain as Record<string, unknown>;
const daemon = new FakeDaemon({
  ...base,
  brain: {
    ...brain,
    current_work: [{ work_id: "w-nemo", revision: 1, title: "Little Nemo clip", status: "done", unread_result: false }],
    asks: [
      { ...NEMO, places: [{ message_id: "ask-m2", block: 1 }], asked_at: at(6), state: "open" },
      { ...COPY, places: [{ message_id: "ask-m1", block: 0 }], settles: [{ message_id: "ask-m2", block: 0 }], asked_at: at(2), state: "settled", answer: "The newest edit" },
      { ...LOGIN, places: [{ message_id: "ask-m2", block: 2 }], asked_at: at(6), state: "open" },
    ],
  },
  worker_sessions: (base.worker_sessions ?? []).filter((session) => session.status === "running"),
  conversations: { ...base.conversations, "brain-host": events },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
