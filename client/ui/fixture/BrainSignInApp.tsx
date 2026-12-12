// A fresh install whose Brain runs on an agent that is not signed in (12-12 first-reply funnel walk): Claude's own
// "Select login method" on Brain's terminal, the person's first message not sent, and the computer saying Brain is
// open but not ready (client/scripts/shots/brain-sign-in.js, with --entry).
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const brain = (base.brain ?? {}) as Record<string, any>;
const host = brain.host_worker;
const login = {
  id: "p-login", kind: "permission", provider: "claude",
  title: "Claude Code can be used with your Claude subscription or billed based on API usage through your Console account.",
  options: [
    { number: 1, label: "Claude account with subscription", description: "Individual, Team, or Enterprise", selected: true },
    { number: 2, label: "Anthropic Console account", description: "API usage billing" },
    { number: 3, label: "3rd-party platform", description: "Bedrock, Microsoft Foundry, Google Vertex AI" },
  ],
};
const notReady = {
  ...brain, current_work: [], open_work: [],
  host_worker: { ...host, prompt: login },
  host_problem: { code: "not_ready", executor: "claude", installed_executors: [], sign_in: true,
    detail: "Brain's claude session is open but not ready; Brain continues once it is. It shows: Select login method: / ❯ 1. Claude account with subscription · Individual, Team, or Enterprise / 2. Anthropic Console account · API usage billing / 3. 3rd-party platform · Bedrock, Microsoft Foundry, Google Vertex AI" },
};
const daemon = new FakeDaemon({
  ...base,
  brain: notReady,
  worker_sessions: [],
  conversations: { ...base.conversations, "brain-host": [] },
  history: {},
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
