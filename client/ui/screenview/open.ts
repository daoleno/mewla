import { signal, untracked } from "nsh";
import { current, networkGeneration } from "../session";
import type { Box } from "../../core/chat/holdLayout";
import type { Still } from "../../core/screen/still";

/** An agent's screen opened from its picture in a chat (AgentView.tsx): it grows out of the picture and goes back into it. */
export interface AgentViewRequest {
  /** New each time, so the same screen opened again is a new view. */
  run: number;
  slot?: number;
  server?: string;
  network?: number;
  pressedAt: number;
  worker: string;
  /** What the agent is at, as its card says it. */
  title: string;
  /** Its screen is there now; else only its last picture is. */
  live: boolean;
  still: Still | null;
  /** Where the picture was in the window as it was pressed; null: nowhere to grow from. */
  from: Box | null;
  /** Where it is now, for the way back. */
  place: () => Promise<Box | null>;
}

export const reserved = signal<AgentViewRequest | null>(null);
export const agentView = signal<AgentViewRequest | null>(null);
/** The view covers the app: what lies under it asks for no pictures of its own. */
export const agentViewUp = signal(false);

let runs = 0;

export async function openAgentView(request: Omit<AgentViewRequest, "run" | "from" | "pressedAt">): Promise<void> {
  const pressedAt = Date.now();
  const server = untracked(current)?.id;
  const run = (runs += 1);
  const from = await request.place().catch(() => null);
  // Pressed again meanwhile: the last press is the one that counts.
  if (run !== runs || server !== untracked(current)?.id) return;
  const warm = untracked(reserved);
  const slot = warm && request.live && warm.worker === request.worker && warm.server === server && warm.network === untracked(networkGeneration) ? warm.slot : undefined;
  agentView.set({ ...request, run, pressedAt, from, slot, server });
}
