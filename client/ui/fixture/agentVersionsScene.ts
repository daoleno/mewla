import type { AgentVersion } from "../../core/computer/agentUpdates";

/** The agents on the computer in use: a failed update, a failed check and an open pi. */
export const agentVersions: AgentVersion[] = [
  { id: "claude", version: "2.1.351" },
  { id: "codex", reason: "recovery", lastWorkingVersion: "0.177.4", command: "npm install -g @openai/codex@0.177.4" },
  { id: "grok", version: "1.0.116", reason: "recovery" },
  { id: "pi", version: "0.94.2", waiting: true, open: true },
  { id: "opencode", version: "2.3.1" },
  { id: "agy", version: "1.9.4" },
];
