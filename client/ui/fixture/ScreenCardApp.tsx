// An agent's screen as a card in Brain's chat and as its full view, for client/scripts/shots/screen-card.js (with
// --entry). The computer's display list and the picture are played here; the viewer sockets are fakes, so the full view
// shows the card's own picture as it does until the live one comes. Never bundled: App.tsx is the app's entry.
import "./seed";
import { host, setFontScale } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { installViewerSockets } from "../more/screen/testing/fakeViewerSockets";
import { FakeDaemon } from "../testing/fakeDaemon";
import { PAGE } from "./screenCardPage";

const now = Date.now();
const iso = (secondsAgo: number) => new Date(now - secondsAgo * 1000).toISOString();
const WORK = "w-lake";
const said = (id: string, seq: number, secondsAgo: number, role: "user" | "assistant", body: string) => ({ id, seq, timestamp: iso(secondsAgo), kind: `${role}_message`, role, body });
const daemon = new FakeDaemon({
  brain: {
    chat_thread_id: "t-now",
    host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me/workspace", command: "claude", provider: "claude", started_at: now - 3_600_000 },
    current_work: [{ work_id: WORK, revision: 1, title: "Trains to Pier Town", status: "running", progress_mode: "owned", unread_result: false, created_at: iso(40), updated_at: iso(1),
      shown: { title: "Trains to Pier Town", state: "Reading" } }],
  },
  conversations: { "brain-host": [
    said("u1", 1, 45, "user", "When is the last train back from Pier Town on Saturday?"),
    said("a1", 2, 40, "assistant", `[Trains to Pier Town](mewla://brain/work/${WORK})\n\nLooking at the railway's timetable now.`),
  ] },
  worker_sessions: [{ id: "lake", name: "Trains", status: "running", cwd: "/home/me", command: "claude", provider: "claude", delegated: true, updated_at: now }],
});
// `fixture.done`: the agent is finished, and only its last picture is there.
let done = false;
host.on("fixture.done", () => { done = true; });
// `fixture.text`: the person's text size.
host.on("fixture.text", (scale) => setFontScale(Number(scale)));
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
const real = platform();
installPlatform({
  ...real,
  openSocket: () => daemon.open(),
  fetch: async (input, init) => {
    const url = String(input);
    if (/\/display\/picture\?/.test(url)) {
      return /[?&]after=/.test(url) ? new Response(null, { status: 204 }) : json({ seq: done ? 0 : 1, at: now, width: PAGE.width, height: PAGE.height, webp: PAGE.data, edge: "#ffffff" });
    }
    if (/\/display(\?|$)/.test(url) && (init?.method ?? "GET") === "GET") {
      return json({ available: true, video: "webrtc", pictures: true, kept: [{ id: "lake", work: WORK, first: now - 30_000, last: now, starts: [now - 30_000] }],
        displays: done ? [] : [{ id: "lake", work: WORK, width: PAGE.width, height: PAGE.height, apps: 0, browser: 1, idle_s: 0, page: "lakesiderail.example", step: { do: "read" } }] });
    }
    if (/\/screen\?/.test(url)) return json({ supported: false, platform: "linux", name: "workbench", ready: false, agent_displays: true, video: "webrtc" });
    return real.fetch(input, init);
  },
});
installViewerSockets((url) => url.includes("/display/viewer"));
