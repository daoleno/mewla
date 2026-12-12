import { Text, View } from "nsh";
import type { JSX } from "nsh";
import { PillButton } from "../kit/kit";
import { Icon } from "../kit/Icon";
import { brainExecutorChoices, brainExecutorLabel, brainProviderLabel, canSwitchBrainExecutor, canSwitchBrainExecutorFromProblem } from "../../core/brainMenu";
import { conversationUnreadableDetail } from "../../core/session/timelinePhase";
import { brainHostNeedsSignIn, type BrainSnapshot } from "../../core/brain";
import { currentBrain, type BrainSource } from "./source";

/** The centred place in Brain's thread area that says what is wrong, and its ways out. */
function ThreadState(props: { testID: string; title: string; detail?: string; children?: JSX.Element }) {
  return (
    <View testID={props.testID} class="flex-1 items-center justify-center gap-2 px-4">
      <Text class="text-center text-body font-semibold text-foreground">{props.title}</Text>
      <If when={props.detail}><Text testID={`${props.testID}-detail`} class="text-center text-sub text-muted-foreground">{props.detail}</Text></If>
      <View class="flex-row flex-wrap justify-center gap-2">{props.children ?? null}</View>
    </View>
  );
}

/**
 * Brain runs on an agent without chat events (soft-final/SPEC.md §1.3): "Chat isn't
 * available for {agent}", Open terminal and Switch executor (when another agent is
 * installed). Its composer is disabled meanwhile ("Chat isn't available",
 * `brainComposerBlock`).
 */
export function BrainChatUnavailable(props: { onOpenTerminal?: (hostWorkerId: string) => void; onSwitchExecutor?: () => void; source?: BrainSource }) {
  const source = props.source ?? currentBrain;
  const agent = () => brainExecutorLabel(source.snapshot()?.host_executor) || "this agent";
  return (
    <ThreadState testID="brain-chat-unavailable" title={`Chat isn't available for ${agent()}`}>
      <PillButton testID="brain-open-terminal" title="Open terminal" kind="ink" small onPress={() => props.onOpenTerminal?.(source.snapshot()?.host_worker?.id ?? "")} />
      <If when={canSwitchBrainExecutor(source.snapshot())}><PillButton testID="brain-switch-executor" title="Switch executor" small onCanvas onPress={() => props.onSwitchExecutor?.()} /></If>
    </ThreadState>
  );
}

/**
 * Brain's chat did not load: an error, or a transcript the computer cannot read
 * (soft-final/SPEC.md §1.3, `brainChatState` "failed"): "Couldn't load the chat",
 * Try again (reads it again) and Open terminal. Its composer is disabled meanwhile
 * ("Chat didn't load").
 */
export function BrainChatFailed(props: { onTryAgain?: () => void; onOpenTerminal?: (hostWorkerId: string) => void; source?: BrainSource; reason?: string }) {
  const source = props.source ?? currentBrain;
  const why = () => conversationUnreadableDetail(props.reason);
  const agent = () => brainExecutorLabel(source.snapshot()?.host_executor) || "The agent";
  return (
    <ThreadState testID="brain-chat-failed" title="Couldn't load the chat" detail={why() ? `${agent()} did not share this conversation: ${why()}.` : undefined}>
      <PillButton testID="brain-chat-try-again" title="Try again" kind="ink" small onPress={() => (props.onTryAgain ? props.onTryAgain() : source.chat()?.reload())} />
      <PillButton testID="brain-chat-open-terminal" title="Open terminal" small onCanvas onPress={() => props.onOpenTerminal?.(source.snapshot()?.host_worker?.id ?? "")} />
    </ThreadState>
  );
}

/** The host problem said as the notice's title: the agent's own sign-in is the next step, Brain that is off was asked
 * for, the rest can't start. */
function cantStartTitle(snapshot: BrainSnapshot | null | undefined): string {
  if (brainHostNeedsSignIn(snapshot)) {
    const id = snapshot?.host_problem?.executor ?? "";
    const label = brainExecutorLabel(snapshot?.host_executor);
    return `Sign in to ${(!label || label === id ? brainProviderLabel(id) : label) || "the agent"}`;
  }
  return snapshot?.host_problem?.code === "off" ? "Brain is off" : "Brain can't start";
}

/** The detail under the title: none when signing in is the step (the button says it), else the computer's reason. */
function cantStartDetail(snapshot: BrainSnapshot | null | undefined): string {
  return brainHostNeedsSignIn(snapshot) ? "" : snapshot?.host_problem?.detail ?? "";
}

/**
 * The ways out of "Brain can't start", where the notice is (the thread, the tray says the same): Open terminal
 * while the agent is open but not ready (its own sign-in, a first-run question or an error waits in Brain's
 * terminal, where the person answers it), Use {suggested} (another installed agent, when the host's own is not
 * installed; it switches in place, "Switching…") and Switch executor (when another agent is installed). A
 * refused switch shows under the buttons.
 */
function CantStartActions(props: { onOpenTerminal?: (hostWorkerId: string) => void; onSwitchExecutor?: () => void; source: BrainSource; inset?: boolean }) {
  const source = props.source;
  const problem = () => source.snapshot()?.host_problem;
  const terminal = () => (problem()?.code === "not_ready" && props.onOpenTerminal ? source.snapshot()?.host_worker?.id ?? "" : "");
  const suggested = () => {
    const id = problem()?.suggest_executor;
    return id ? brainExecutorChoices(source.snapshot()?.executors ?? [], source.snapshot()?.executor_states).choices.find((executor) => executor.id === id) : undefined;
  };
  const canSwitch = () => Boolean(problem() && canSwitchBrainExecutor(source.snapshot()) && canSwitchBrainExecutorFromProblem(problem()!));
  const pad = props.inset ? "pl-[38px]" : "justify-center";
  return (
    <>
      <If when={terminal() || suggested() || canSwitch()}><View class={`flex-row flex-wrap gap-2 ${pad}`}>
          <If when={terminal()}><PillButton testID="brain-cant-start-terminal" title={brainHostNeedsSignIn(source.snapshot()) ? "Sign in" : "Open terminal"} kind="ink" small onPress={() => props.onOpenTerminal?.(terminal())} /></If>
          <If when={suggested()}><PillButton testID="brain-use-suggested" kind={terminal() ? "ghost" : "ink"} small title={source.hostSwitch.switching() ? "Switching…" : `Use ${brainExecutorLabel(suggested())}`}
              disabled={Boolean(source.hostSwitch.switching()) || !source.connected()} onPress={() => void source.hostSwitch.switchTo(suggested()!)} /></If>
          <If when={canSwitch()}><PillButton testID="brain-switch-executor" title="Switch executor" kind={terminal() || suggested() ? "ghost" : "ink"} small onPress={() => props.onSwitchExecutor?.()} /></If>
        </View></If>
      <If when={source.hostSwitch.error()}><Text testID="brain-cant-start-error" class={`${props.inset ? "pl-[38px]" : "text-center"} text-sub text-foreground`}>{source.hostSwitch.error()}</Text></If>
    </>
  );
}

/**
 * "Brain can't start" as Brain's thread area (soft-final/SPEC.md §1.3) when there is no thread to show: the
 * computer's reason and the ways out (`CantStartActions`), never the reason alone. The composer is disabled
 * meanwhile ("Brain can't start", `brainComposerBlock`).
 */
export function BrainCantStart(props: { onOpenTerminal?: (hostWorkerId: string) => void; onSwitchExecutor?: () => void; source?: BrainSource; low?: boolean }) {
  const source = props.source ?? currentBrain;
  // `low`: a wide window holds it at the thread's foot, by the composer, as its other notices.
  return (
    <View testID="brain-cant-start" class={`flex-1 items-center gap-2 p-8 ${props.low ? "justify-end pb-6" : "justify-center"}`}>
      <Text testID="brain-notice" class="text-center text-title font-semibold tracking-title">{cantStartTitle(source.snapshot())}</Text>
      <If when={cantStartDetail(source.snapshot())}><Text testID="brain-cant-start-detail" class="text-center text-sub text-muted-foreground">{cantStartDetail(source.snapshot())}</Text></If>
      <CantStartActions source={source} onOpenTerminal={props.onOpenTerminal} onSwitchExecutor={props.onSwitchExecutor} />
    </View>
  );
}

/**
 * "Brain can't start" as a card in Brain's thread (the tray's notice, soft-final/SPEC.md §1.3): the host problem
 * as the computer reports it, then its ways out (`CantStartActions`). Shown under the thread while Brain's agent
 * is open but not ready, so what the person sent ("Not sent") and the agent's own question stay in view.
 * Renders nothing while Brain has no host problem.
 */
export function BrainCantStartNotice(props: { onOpenTerminal?: (hostWorkerId: string) => void; onSwitchExecutor?: () => void; source?: BrainSource }) {
  const source = props.source ?? currentBrain;
  const problem = () => source.snapshot()?.host_problem;
  return (
    <View>
      <If when={problem()}><View testID="brain-cant-start" class="min-h-[68px] gap-3 rounded-(--radius-group) bg-card px-4 py-3.5">
          <View class="flex-row items-start gap-3.5">
            <Icon name="alert-circle" size={24} tone="soft" />
            <View class="flex-1">
              <Text class="text-body font-semibold">{cantStartTitle(source.snapshot())}</Text>
              <If when={cantStartDetail(source.snapshot())}><Text testID="brain-cant-start-detail" class="mt-0.5 text-sub text-muted-foreground">{cantStartDetail(source.snapshot())}</Text></If>
            </View>
          </View>
          <CantStartActions source={source} onOpenTerminal={props.onOpenTerminal} onSwitchExecutor={props.onSwitchExecutor} inset />
        </View></If>
    </View>
  );
}
