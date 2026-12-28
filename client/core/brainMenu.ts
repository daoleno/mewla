/**
 * Brain's ⋯ menu and the Brain host switch, as the Expo app had them
 * (app/app/(primary)/index.tsx menuActions, components/brain/brainPresentation.ts,
 * services/brainHostSwitch.ts).
 */
import type { BrainExecutorRef, BrainExecutorState, BrainSnapshot } from "./brain";
import type { Transport } from "./transport";
import { agentKindFromProvider } from "./sessions/workerPresentation";

/** An agent provider's product name; an unknown provider keeps its own word. */
export function brainProviderLabel(value?: string): string {
  switch (value?.trim().toLowerCase()) {
    case "codex":
      return "Codex";
    case "grok":
      return "Grok";
    case "claude":
      return "Claude Code";
    case "pi":
      return "Pi";
    case "antigravity":
      return "Antigravity";
    case "opencode":
      return "OpenCode";
    case "dsh":
      return "DSH";
    default:
      return value?.trim() || "Custom";
  }
}

/**
 * An executor's name: the product it runs (Codex, Claude Code, Grok…)
 * unless the computer gave it a name of its own; the raw id ("codex", "agent")
 * is not one.
 */
export function brainExecutorLabel(executor?: BrainExecutorRef | null): string {
  if (!executor) return "";
  const provider = executor.provider?.trim().toLowerCase() ?? "";
  const name = executor.name?.trim() ?? "";
  const lower = name.toLowerCase();
  if (agentKindFromProvider(provider) !== "terminal" && (!name || lower === executor.id.trim().toLowerCase() || lower === provider)) {
    return brainProviderLabel(provider);
  }
  if (name) return name;
  return brainProviderLabel(provider && provider !== "custom" ? provider : executor.id);
}

/**
 * The line under an executor's name, only when another choice shows the same name: the executor's own id tells
 * them apart. Otherwise none (neither the runtime nor its sign-in is shown).
 */
export function brainExecutorMeta(executor: BrainExecutorRef, choices: readonly BrainExecutorRef[]): string {
  const label = brainExecutorLabel(executor);
  return choices.some((other) => other.id !== executor.id && brainExecutorLabel(other) === label) ? executor.id : "";
}

/**
 * The executors a person can choose: the ones installed on the computer, in the
 * computer's order. The rest are not choices; `moreToInstall` says there are
 * some, for one line pointing at `mewla deps`.
 */
export function brainExecutorChoices(
  executors: readonly BrainExecutorRef[],
  states: Readonly<Record<string, BrainExecutorState>> | undefined,
): { choices: BrainExecutorRef[]; moreToInstall: boolean } {
  const installed = executors.filter((executor) => states?.[executor.id]?.installed);
  return { choices: installed, moreToInstall: installed.length < executors.length };
}

/** Switching needs an installed executor other than the one Brain runs on. */
export function canSwitchBrainExecutor(snapshot: BrainSnapshot | null | undefined): boolean {
  const { choices } = brainExecutorChoices(snapshot?.executors ?? [], snapshot?.executor_states);
  return choices.some((executor) => executor.id !== snapshot?.host_executor?.id);
}

/**
 * "Switch executor" on "Brain can't start" is a way out only when the computer
 * has another agent installed; with none, the problem's own sentence says what to install.
 */
export function canSwitchBrainExecutorFromProblem(problem: { installed_executors?: readonly string[] }): boolean {
  return (problem.installed_executors?.length ?? 0) > 0;
}

export type BrainMenuRowId = "computer" | "find" | "terminal" | "workspace" | "executor" | "model" | "new-chat";
export type BrainMenuRow = { id: BrainMenuRowId; label: string; enabled: boolean };

export const BRAIN_MENU_LABELS: Record<BrainMenuRowId, string> = {
  computer: "Computer",
  find: "Find",
  terminal: "Open terminal",
  workspace: "Browse workspace",
  executor: "Switch executor",
  model: "Model",
  "new-chat": "New chat",
};

/** Brain runs: connected, with a host and no problem stated for it. */
export function brainRunning(input: { connected: boolean; snapshot: BrainSnapshot | null | undefined }): boolean {
  return input.connected && Boolean(input.snapshot?.host_worker?.id) && !input.snapshot?.host_problem;
}

/**
 * Brain's menu (soft-final/SPEC.md §1.6): the rows the computer can do now, in their
 * order. A row that cannot act is not drawn (the owner, 11-13: a grey Model row
 * "seems useless"), the same rule as the Session's "Model & Effort". Each row shows when:
 * - Computer: the header has no cat to press for it (Labs, Feed: the cat lies on the message box);
 * - Find: connected (the computer searches Brain's history, every thread);
 * - Open terminal: Brain's host Session is known (also offline or connecting);
 * - Browse workspace: connected (Starting and Can't start too);
 * - Switch executor: connected, and another agent is installed;
 * - Model: Brain runs and its route can switch models;
 * - New chat: Brain runs and its thread has loaded.
 */
export function brainMenuRows(input: {
  connected: boolean;
  snapshot: BrainSnapshot | null | undefined;
  threadLoaded: boolean;
  modelSwitchable: boolean;
  computer?: boolean;
}): BrainMenuRow[] {
  const { connected, snapshot } = input;
  const running = brainRunning({ connected, snapshot });
  const enabled: Record<BrainMenuRowId, boolean> = {
    computer: input.computer === true,
    find: connected,
    terminal: Boolean(snapshot?.host_worker?.id),
    workspace: connected,
    executor: connected && canSwitchBrainExecutor(snapshot),
    model: running && input.modelSwitchable,
    "new-chat": running && input.threadLoaded,
  };
  return (Object.keys(BRAIN_MENU_LABELS) as BrainMenuRowId[]).filter((id) => enabled[id]).map((id) => ({ id, label: BRAIN_MENU_LABELS[id], enabled: true }));
}

/**
 * Asks the computer to run Brain on another executor. It answers once the
 * choice is kept; the new host opens in its own time (`brainHostSwitchProgress`).
 * A refusal rejects with the computer's words (`brain_set_executor_failed`).
 */
export async function setBrainExecutor(transport: Pick<Transport, "request">, executorId: string): Promise<BrainSnapshot> {
  const frame = await transport.request<{ brain?: BrainSnapshot }>(
    "brain_set_executor",
    { executor_id: executorId, adapter_id: executorId },
    { reply: "brain_snapshot", timeoutMs: 15_000 },
  );
  return frame.brain ?? {};
}

/**
 * Where a Brain host switch stands, read from the snapshots the daemon already
 * pushes: "ready" once the new host shows up, "failed" on a host problem for
 * that executor, never a timer on the request.
 */
export type BrainHostSwitchProgress = { state: "pending" } | { state: "ready" } | { state: "failed"; detail: string };

/** How long the sheet shows a switch it has not seen finish; past it nothing is reported as failed. */
export const BRAIN_HOST_SWITCH_PATIENCE_MS = 90_000;

export function brainHostSwitchProgress(
  brain: Pick<BrainSnapshot, "host_executor" | "host_worker" | "host_problem"> | null | undefined,
  targetExecutorId: string,
): BrainHostSwitchProgress {
  const problem = brain?.host_problem;
  if (problem && problem.executor === targetExecutorId) return { state: "failed", detail: problem.detail };
  const executor = brain?.host_executor;
  const worker = brain?.host_worker;
  // The host worker names its provider only once the daemon observes the session.
  if (executor?.id === targetExecutorId && executor.provider && worker?.provider === executor.provider) return { state: "ready" };
  return { state: "pending" };
}
