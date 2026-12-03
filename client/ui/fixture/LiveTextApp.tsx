// The fixture app with nothing waiting on the person (no request cards over the thread's end), taking a scene's
// conversation news: Brain Chat's live text scene (scripts/shots/live-text.js, `shots.sh --entry`). Never bundled.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const quiet = (base.worker_sessions ?? []).map((session) => ({ ...(session as Record<string, unknown>), prompt: undefined, approvals: undefined }));
const daemon = new FakeDaemon({ ...base, worker_sessions: quiet as never, admitsInput: { reply: "On it." } });
installPlatform({ ...platform(), openSocket: () => daemon.open() });
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
// `app.host.send("app.conversation", { worker, upserts?, deletes? })`: a conversation's news, as a delta.
host.on<{ worker: string; upserts?: Record<string, unknown>[]; deletes?: string[] }>("app.conversation", (update) => daemon.conversation(update));
