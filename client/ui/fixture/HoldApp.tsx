// Holding one piece of Brain's chat (client/scripts/shots/hold.js, with --entry): two Works answered in one reply, a
// question, a list and a message of the person's own. Everything is made up.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const start = Date.now() - 40 * 60_000;
const at = (minutes: number) => new Date(start + minutes * 60_000).toISOString();
const row = (id: string, minutes: number, role: "user" | "assistant", body: string) => ({ id, seq: 9000 + minutes, timestamp: at(minutes), kind: `${role}_message`, role, body });
const work = (title: string, id: string) => `[${title}](mewla://brain/work/${id})`;
const events = [
  row("hold-u0", -58, "user", "Morning. Anything I should know before ten?"),
  row("hold-m0", -57, "assistant", "Quiet night. The backup finished at 04:10 and the search index is fresh.\n\nThree things for today:\n\n- The translator sends the German copy before noon\n- The invoice from the print shop is due on Friday\n- The room for Thursday's demo is booked, 14:00"),
  row("hold-u1", 1, "user", "How are the pricing page and the checkout doing?"),
  row("hold-m1", 3, "assistant", [
    "Both moved this morning.",
    work("Pricing page", "w-price"),
    "The new layout is ready on a preview. The yearly plan now comes first, and the table fits a phone without scrolling.",
    work("Checkout that sometimes fails", "w-check"),
    "Found it: a card saved twice in the same second. The fix is written and its tests pass. Shall I put it live tonight?",
  ].join("\n\n")),
];
const brain = base.brain as Record<string, unknown>;
const shown = (id: string, title: string, status: string) => ({ work_id: id, revision: 1, title, status, unread_result: false });
const daemon = new FakeDaemon({
  ...base,
  brain: { ...brain, takes_emoji: true, current_work: [shown("w-price", "Pricing page", "working"), shown("w-check", "Checkout that sometimes fails", "working")], asks: [] },
  worker_sessions: (base.worker_sessions ?? []).filter((session) => session.status === "running"),
  conversations: { ...base.conversations, "brain-host": events },
  admitsInput: { reply: "Good. It goes out at 23:30, and I will watch the first hour." },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
