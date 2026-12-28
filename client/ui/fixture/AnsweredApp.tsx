// Messages that answer something Brain asked (client/scripts/shots/answered.js and scripts/shots/answered-phone.sh, with
// --entry): a picked answer, one typed by hand, a to-do marked Done and a Work's own question, each with its card above.
// The rows are what the computer sends (daemon/brain/work_input.go). All of it is invented.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const start = Date.now() - 30 * 60_000;
const at = (minutes: number) => new Date(start + minutes * 60_000).toISOString();
const row = (id: string, minutes: number, role: "user" | "assistant", body: string) => ({ id, seq: 9000 + minutes, timestamp: at(minutes), kind: `${role}_message`, role, body });
const block = (text: string) => `\`\`\`mewla-ask\n${text}\n\`\`\``;

export const TELL = { id: "a1", question: "Tell Ana in the group that replies are out and work after updating?", choices: ["Reply to her", "Not yet"], recommended: "Reply to her", answer: "Reply to her" };
export const COPY = { id: "a2", question: "Two devices edited the trip notes while one was offline. Which copy should stay, and what should happen to the other one?", choices: ["The newest edit", "Both"], answer: "Keep the newest, but copy the packing list at the bottom of the older one across first, then move the older one to the trash." };
export const LOGIN = { id: "a3", question: "Sign in to the test store account in the open browser window", todo: true, answer: "Done" };

/** The person's message that answers an ask, as the computer sends it: the answer, with the question quoted over it. */
const answered = (id: string, minutes: number, message: string, ask: { id: string; question: string; answer: string }) =>
  ({ ...row(id, minutes, "user", ask.answer), reply_to: { message_id: message, from: "brain", words: ask.question, ask_id: ask.id } });

const events = [
  row("an-u1", 1, "user", "Anything waiting on me?"),
  row("an-m1", 2, "assistant", `Ana asked in the group whether replies are out.\n\n${block(`${TELL.question}\n+ ${TELL.choices[0]}\n- ${TELL.choices[1]}`)}`),
  answered("an-a1", 3, "an-m1", TELL),
  row("an-m2", 4, "assistant", `Sent. The trip notes came apart too.\n\n${block(`${COPY.question}\n- ${COPY.choices[0]}\n- ${COPY.choices[1]}`)}`),
  answered("an-a2", 5, "an-m2", COPY),
  row("an-m3", 6, "assistant", `Merged. The listing check needs a sign-in only you can do.\n\n${block(LOGIN.question)}`),
  answered("an-a3", 8, "an-m3", LOGIN),
  row("an-m4", 9, "assistant", "Signed in. The clip is 24 seconds, ready with its caption."),
  // A Work's own question, answered on its card or its page.
  { ...row("an-a4", 10, "user", "Post it on Friday morning"), work_id: "w-nemo", title: "Little Nemo clip", reply_to: { message_id: "work-question:w-nemo", from: "brain", words: "When should the clip go out?" } },
  row("an-m5", 11, "assistant", "Scheduled for Friday at 9:00."),
];

const place = (message_id: string) => ({ message_id, block: 0 });
const asked = (ask: typeof TELL | typeof COPY | typeof LOGIN, message: string, minutes: number) => ({ ...ask, places: [place(message)], asked_at: at(minutes), state: "answered" });

const brain = base.brain as Record<string, unknown>;
const daemon = new FakeDaemon({
  ...base,
  brain: {
    ...brain,
    current_work: [{ work_id: "w-nemo", revision: 2, title: "Little Nemo clip", status: "running", unread_result: false }],
    asks: [asked(TELL, "an-m1", 2), asked(COPY, "an-m2", 4), asked(LOGIN, "an-m3", 6)],
  },
  worker_sessions: (base.worker_sessions ?? []).filter((session) => session.status === "running"),
  conversations: { ...base.conversations, "brain-host": events },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
