import type { AgentVersion } from "../../core/computer/agentUpdates";

/** The agents on the computer in use, including a failed compatibility check. */
export const agentVersions: AgentVersion[] = [
  { id: "claude", version: "2.1.352", reason: "pinned" },
  { id: "codex", reason: "recovery", lastWorkingVersion: "0.177.4", command: "npm install -g @openai/codex@0.177.4" },
  { id: "grok", version: "1.0.116", reason: "recovery" },
  { id: "pi", version: "0.94.2", waiting: true, open: true },
  { id: "opencode", version: "2.3.1" },
  { id: "agy", version: "1.6.3", reason: "managed", command: "brew upgrade --cask antigravity-cli" },
];
