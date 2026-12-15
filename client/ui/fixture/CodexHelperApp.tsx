// A Codex code-mode turn in Brain chat and in a Codex Session (client/scripts/shots/codex-helper.js, with --entry):
// cells that call a stored helper, read exactly as the daemon reads the invented rollout
// daemon/work/testdata/codexhelper/helper.jsonl (codexHelperEvents.json, kept so by TestCodexCodeModeEventsTheAppsGet).
// Invented content; never bundled.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";
import recorded from "./codexHelperEvents.json";

const base = scenario();
const REPO = "/home/me/work/shop-web";
// The turn as if it had just happened: its own spacing, ending a minute ago.
const events = recorded as Record<string, unknown>[];
const last = Date.parse(String(events[events.length - 1].timestamp));
const shift = Date.now() - 60_000 - last;
const turn = events.map((event) => ({ ...event, timestamp: new Date(Date.parse(String(event.timestamp)) + shift).toISOString() }));

// Only this Session: the scenario's others bring asks that would sit under the chat.
const template = (base.worker_sessions ?? []).find((w) => w.id === "a11y")!;
const daemon = new FakeDaemon({
  ...base,
  brain: { ...base.brain!, host_worker: { ...base.brain!.host_worker!, command: "codex", provider: "codex", cwd: REPO } },
  worker_sessions: [
    { ...template, id: "helper-codex", name: "Cart fix · Codex", provider: "codex", command: "codex", project: "shop-web", cwd: REPO,
      status: "done", activity: "", summary: "", running_since: undefined, updated_at: new Date(Date.now() - 60_000).toISOString() },
  ],
  conversations: { ...base.conversations, "brain-host": turn, "helper-codex": turn },
  history: { ...base.history, "t-now": turn },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
