import { cleanup, effect, lifecycle, signal, Text, untracked, View } from "nsh";
import type { JSX } from "nsh";
import { agentKindOf, behindNote, couldNotUpdate, getAgentVersions, retryAgentUpdates, waitNote, type AgentVersion } from "../../core/computer/agentUpdates";
import { brainProviderLabel } from "../../core/brainMenu";
import { bounded } from "../../core/motion/wait";
import type { StoredServer } from "../../core/servers";
import { AgentIcon } from "../icons/AgentIcon";
import { writeClipboard } from "../kit/clipboard";
import { Icon } from "../kit/Icon";
import { Row, RowButton, Section } from "../kit/kit";

const FOLLOW_MS = 3_000;

/**
 * The agents on a computer paired with this app and their versions; one that stays behind says why, with the one thing
 * to do. One that could not be updated waits for the person, so it stands above `children` (what the page shows between
 * the two); the others are listed under it.
 */
export function AgentVersions(props: { server: StoredServer; up: boolean; children?: JSX.Element }) {
  const agents = signal<AgentVersion[]>([]);
  /** The person pressed Try again: what came of it is said, a wait too. */
  const asked = signal(false);
  const sending = signal(false);
  const copied = signal("");
  /** The press itself got no answer. */
  const unanswered = signal(false);
  let alive = true;
  let follow: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => { alive = false; clearTimeout(follow); });

  const took = (list: AgentVersion[]) => {
    if (!alive) return;
    agents.set(list);
    clearTimeout(follow);
    if (untracked(asked) && list.some((a) => a.updating)) follow = setTimeout(read, FOLLOW_MS);
  };
  const read = () => void getAgentVersions(untracked(() => props.server)).then((list) => list && took(list)).catch(() => {});
  effect(() => {
    if (props.up && lifecycle() === "active") untracked(read);
  });

  async function retry(): Promise<void> {
    if (untracked(sending)) return;
    sending.set(true);
    asked.set(true);
    unanswered.set(false);
    const answered = await bounded(retryAgentUpdates(untracked(() => props.server))).then((list) => { took(list); return true; }, () => false);
    if (!alive) return;
    unanswered.set(!answered);
    sending.set(false);
  }
  async function copy(agent: AgentVersion): Promise<void> {
    if (await writeClipboard(agent.command!).then(() => true, () => false)) if (alive) copied.set(agent.id);
  }

  const AgentRow = (p: { agent: AgentVersion }) => {
    const note = () => behindNote(p.agent);
    const retryable = () => note()?.action === "retry" || note()?.action === "repair";
    const busy = () => sending() || (asked() && Boolean(p.agent.updating));
    const id = () => `computer-agent-${p.agent.id}`;
    return (
      <Row testID={id()} leading={<AgentIcon kind={agentKindOf(p.agent.id)} size={22} slot={32} bare />} title={brainProviderLabel(agentKindOf(p.agent.id))} value={p.agent.version || undefined}
        subtitle={(!note() && asked() && waitNote(p.agent)) || undefined}
        below={<If when={note()}>{(n) => <View class="mt-1 gap-2">
          <View class="flex-row items-center gap-1.5">
            <Icon name="alert-circle" size={16} tone="soft" />
            <Text testID={`${id()}-note`} class="min-w-0 flex-1 text-sub text-muted-foreground">{n().text}</Text>
          </View>
          <If when={unanswered() && retryable()}><Text testID={`${id()}-unanswered`} class="text-sub text-muted-foreground" android={{ accessibilityLiveRegion: "polite" }}>{`${props.server.name || "Your computer"} didn't answer`}</Text></If>
          <If when={n().action}><View class="flex-row flex-wrap gap-2">
            <If when={n().action === "copy" || n().action === "repair"}><RowButton testID={`${id()}-copy`} label={copied() === p.agent.id ? "Copied" : "Copy command"} onPress={() => void copy(p.agent)} /></If>
            <If when={retryable()}><RowButton testID={`${id()}-retry`} label="Try again" busy={busy()} onPress={() => void retry()} /></If>
          </View></If>
        </View>}</If>} />
    );
  };

  const stuck = () => agents().filter(couldNotUpdate);
  const others = () => agents().filter((a) => !couldNotUpdate(a));
  return (
    <>
      <If when={stuck().length}><Section testID="computer-detail-agents-stuck">
        <Each of={stuck()} key={(a) => a.id}>{(a) => <AgentRow agent={a()} />}</Each>
      </Section></If>
      {props.children}
      <If when={others().length}><Section title="Agents" testID="computer-detail-agents">
        <Each of={others()} key={(a) => a.id}>{(a) => <AgentRow agent={a()} />}</Each>
      </Section></If>
    </>
  );
}
