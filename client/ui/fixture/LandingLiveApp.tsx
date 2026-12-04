// The fixture app as the landing page's hero shows it, but Brain's last reply is not in the thread: once the app
// is up the reply arrives the way Brain's does, a live row growing a few words at a time, and the app types it out.
// The page's animation is a recording of this (scripts/site-live-reply.mjs). Never bundled.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const REPLY = "Tonight at 23:30, and it is on the Calendar. I will hold it if the rate-limit push is not approved by then.";
const base = scenario();
const brain = (base.conversations?.["brain-host"] ?? []) as Array<Record<string, unknown>>;
const events = brain.filter((e) => !(e.kind === "assistant_message" && e.body === REPLY));
const daemon = new FakeDaemon({ ...base, conversations: { ...base.conversations, "brain-host": events }, admitsInput: { reply: "On it." } });
installPlatform({ ...platform(), openSocket: () => daemon.open() });
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));

const KEY = "msg_landing:1";
const LIVE = "live:" + KEY;
const words = REPLY.split(" ");
const live = (rest: Record<string, unknown>) => ({ id: LIVE, seq: 0, timestamp: new Date().toISOString(), kind: "assistant_message", role: "assistant", partial: true, stream_key: KEY, ...rest });
// Two words every 400 ms, from 4 s after launch (a recording starts with the app and sees the thread at rest first).
words.forEach((_, i) => {
  if (i % 2) return;
  setTimeout(() => {
    const run = words.slice(i, i + 2).join(" ");
    daemon.conversation({ worker: "brain-host", upserts: [i === 0 ? live({ body: run }) : live({ body_from: LIVE, body_append: " " + run })] });
  }, 4000 + (i / 2) * 400);
});
