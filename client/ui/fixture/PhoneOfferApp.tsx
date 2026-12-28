// Brain's answer when a kind of phone data it needs is off (client/scripts/shots/phone-offer.js, with --entry), as the
// Android phone shows it: a browser has no such host, so the phone's state is set here. Invented words.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { phoneDataHere, phoneKinds } from "../phone/data";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const at = (minutes: number) => new Date(Date.now() + (minutes - 5) * 60_000).toISOString();
const row = (id: string, minutes: number, role: "user" | "assistant", body: string) => ({ id, seq: 9000 + minutes, timestamp: at(minutes), kind: `${role}_message`, role, body });
const question = "Connect SMS so I can find yesterday's code?";
const daemon = new FakeDaemon({
  ...base,
  brain: { ...(base.brain as Record<string, unknown>), current_work: [], asks: [{ id: "a1", question, todo: true, connect: "sms", places: [{ message_id: "offer-m1", block: 0 }], asked_at: at(2), state: "open" }] },
  worker_sessions: [],
  conversations: {
    ...base.conversations,
    "brain-host": [
      row("offer-u1", 1, "user", "What was the code from the library yesterday?"),
      row("offer-m1", 2, "assistant", `It is not in your notifications. Codes usually come by text message, and I cannot read those yet.\n\n\`\`\`mewla-ask connect=sms\n${question}\n\`\`\``),
    ],
  },
  connections: { catalog: [{ id: "phone", name: "Phone", available: true, setup_url: "", description: "Data on your phone" }], accounts: [] },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });

phoneDataHere.set(true);
phoneKinds.set([
  { kind: "notifications", state: "connected", allowed: ["notifications"], background: true },
  ...["sms", "contacts", "calendar", "location", "health", "photos", "files", "call_log"].map((kind) => ({ kind, state: "off" as const, allowed: [], background: true })),
]);
