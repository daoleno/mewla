// A fresh computer with no agent CLI at all: Brain's one next step is an agent's own installer, on the phone as on the
// Mac (client/scripts/shots/brain-no-agent.js, with --entry). Never bundled: App.tsx is the app's entry and does not
// import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const brain = (base.brain ?? {}) as Record<string, any>;
const noAgent = {
  ...brain, current_work: [], open_work: [], host_worker: null, chat_thread_id: "",
  host_executor: { id: "claude", name: "claude", provider: "claude" }, executor_states: {},
  host_problem: { code: "not_installed", executor: "claude", installed_executors: [],
    detail: "Brain is set to run on claude, but claude is not installed on this computer. Run mewla deps there to install an agent; Brain starts by itself." },
  agent_installs: [{ id: "claude", name: "Claude Code", command: "mewla deps -agent claude" }, { id: "codex", name: "Codex", command: "mewla deps -agent codex" }],
};
const daemon = new FakeDaemon({ ...base, brain: noAgent, worker_sessions: [], history: {} });
installPlatform({ ...platform(), openSocket: () => daemon.open() });
