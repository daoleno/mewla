import { bodyPurpose, signedJSON } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";
import type { SessionActor } from "./sessionActor";

/** Agents outside Mewla (Claude Code, Codex in your own terminal) that may hand work to Brain. */

export interface PendingAgent {
  id: string;
  name: string;
  /** The number the agent's terminal shows; match it before approving. */
  number: string;
  expires_at: string;
}

export interface ApprovedAgent {
  id: string;
  name: string;
  approved_at: string;
  last_used_at?: string;
  /** The Session that approved it; absent when the person did. */
  by?: SessionActor;
}

/** An agent a Session removed, kept so the page can still say who and when. */
export interface RevokedAgent {
  id: string;
  name: string;
  revoked_at: string;
  by: SessionActor;
}

export interface OutsideAgents {
  pending: PendingAgent[];
  agents: ApprovedAgent[];
  revoked: RevokedAgent[];
}

function parse(raw: Partial<OutsideAgents> | null): OutsideAgents {
  return { pending: raw?.pending ?? [], agents: raw?.agents ?? [], revoked: raw?.revoked ?? [] };
}

export async function listOutsideAgents(server: StoredServer): Promise<OutsideAgents> {
  return parse(await signedJSON<Partial<OutsideAgents>>(server, "GET", "/agents", "mewla-agents-admin:list:GET:/agents"));
}

export async function decideOutsideAgent(server: StoredServer, action: "approve" | "deny" | "revoke", id: string): Promise<OutsideAgents> {
  return parse(await signedJSON<Partial<OutsideAgents>>(server, "POST", "/agents", bodyPurpose("mewla-agents-admin:decide:POST:/agents"), { body: { action, id } }));
}

/**
 * The agent an outside client is, for its logo (SPEC §10.4). The daemon reports only the name the client gave when
 * it connected ("claude-code", "codex-mcp-client"), no kind, so the logo follows that name; an unknown one has none.
 */
export function outsideAgentKind(name: string): "claude" | "codex" | "opencode" | "grok" | null {
  const lower = name.toLowerCase();
  for (const kind of ["claude", "codex", "opencode", "grok"] as const) if (lower.includes(kind)) return kind;
  return null;
}
