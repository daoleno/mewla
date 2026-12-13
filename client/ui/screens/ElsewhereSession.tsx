import { Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { serverForComputer } from "../../core/settings/computerTeam";
import { workerComputerLabel } from "../../core/sessions/workerPresentation";
import { listTime } from "../../core/sessions/listRow";
import type { Worker } from "../../core/sessions/workers";
import { endedSessionHint } from "../../core/session/endedSessions";
import { current, servers } from "../session";
import { openNotificationLink } from "../push/push";
import { NavPage } from "../shell/NavPage";
import { nav, openWorkDetail } from "../shell/nav";
import { sessionWorkOf } from "../computer/sessionWorks";

const live = (worker: Worker) => worker.status === "running" || worker.status === "blocked" || worker.status === "unknown";

/**
 * Whether a Session route must show this page instead of a terminal: a Worker of this computer's Brain that runs on
 * another computer, when the terminal here would be empty. The computer in use cannot show that computer's panes
 * (too old to), or the Worker's agent ended there (its pane is gone), or that computer is not heard from.
 *
 * A "rw-…" id the list does not have is said to have ended elsewhere only when it is known to be this computer's
 * Brain's Worker (`ours`: its Work, or the Work page that opened it, names it) and the list is in: a "rw-…" id is
 * also how the computer it ran on knows its own Session (its `lent_id`), and before the list arrives nothing is known
 * (computers round 3: "Open on Lab-Mini" landed on "It ended on another computer" on Lab-Mini itself).
 */
export function elsewhereOf(found: Worker | undefined, routeId: string, proxies: boolean, known: { hydrated: boolean; ours: boolean }): boolean {
  if (!found) return routeId.startsWith("rw-") && known.hydrated && known.ours;
  if (!found.computer) return false;
  return !proxies || !live(found) || Boolean(found.computer_quiet_since);
}

/**
 * A Worker of this computer's Brain that runs, or ran, on another computer, when its terminal cannot be shown here:
 * where it is, whether it still runs there, and what there is to read instead: its Work's page, its conversation
 * on that computer (this app becomes that computer's), or how to get there (pair it). Never an empty terminal.
 */
export function ElsewhereSession(props: { id: string; worker: () => Worker | undefined }) {
  const w = props.worker;
  const name = () => w()?.name?.replace(` (${props.id})`, "") || endedSessionHint(props.id)?.name || "Worker";
  const computer = () => w()?.computer;
  const target = () => (w() ? serverForComputer(servers(), w()!.computer_id, current()?.id ?? null) : null);
  const ended = () => !w() || !live(w()!);
  const where = () => {
    const worker = w();
    // Not listed any more: where it ran is known (its id is another computer's), why it went is not.
    if (!worker) return `It ran on another computer and ${current()?.name || "the computer in use"} no longer lists it.`;
    if (ended()) return `It ended ${workerComputerLabel(worker)}${worker.updated_at ? ` · ${listTime(worker.updated_at, new Date())}` : ""}.`;
    if (worker.computer_quiet_since) return `Runs ${workerComputerLabel(worker)}. Not heard from since ${listTime(worker.computer_quiet_since, new Date())}; it keeps running there.`;
    return `Runs ${workerComputerLabel(worker)}. ${current()?.name || "The computer in use"} can't show its terminal.`;
  };
  // Its Work, unless that is the page this one was opened from.
  const work = () => {
    const found = sessionWorkOf(props.id);
    if (!found) return undefined;
    const routes = nav.routes();
    const before = routes.at(-2) as { name?: string; workId?: string } | undefined;
    return before?.name === "workDetail" && before.workId === found.workId ? undefined : found;
  };
  // What it said of itself: the one thing of it the computer in use has, shown as its summary, never as a report.
  const said = () => (w() && ended() ? (w()!.summary ?? "").trim() : "");
  const why = () => {
    if (!ended() || !w()) return "";
    if (target()) return `Its agent ended, so it has no terminal. Its conversation is on ${computer()} if it was kept there.`;
    if (computer()) return `Its agent ended, so it has no terminal. Pair ${computer()} with this app to read its conversation there, if it was kept.`;
    return "Its agent ended, so it has no terminal.";
  };
  const openThere = () => {
    const server = untracked(target);
    if (server) openNotificationLink(`mewla://sessions/${encodeURIComponent(props.id)}?serverId=${encodeURIComponent(server.id)}`);
  };
  return (
    <NavPage title={name()} testID="session-elsewhere">
      <View class="flex-1 items-center justify-center gap-3 px-6">
        <Text class="text-title font-semibold text-center">{name()}</Text>
        <Text testID="session-elsewhere-where" class="text-sub text-muted-foreground text-center">{where()}</Text>
        <If when={said()}><View testID="session-elsewhere-summary" class="items-center gap-0.5">
          <Text class="text-caption font-semibold text-muted-foreground">Last summary</Text>
          <Text class="text-sub text-center">{said()}</Text>
        </View></If>
        <If when={why()}><Text testID="session-elsewhere-why" class="text-sub text-muted-foreground text-center">{why()}</Text></If>
        <If when={work()}>{(found) => (
          <Button testID="session-elsewhere-work" accessibilityLabel={`Open its Work, ${found().title}`} onPress={() => openWorkDetail(found().workId)}
            class="rounded-full bg-primary px-5 py-2.5 active:opacity-80">
            <Text class="text-sub font-semibold text-primary-foreground">Open its Work</Text>
          </Button>
        )}</If>
        <If when={target()} else={<If when={!ended() && computer()}><Text class="text-sub text-muted-foreground text-center">{`Pair ${computer()} with this app to see its terminal and screen.`}</Text></If>}>
          <Button testID="session-elsewhere-open" accessibilityLabel={`Use ${computer()} and open this Worker there`} onPress={openThere}
            class={`rounded-full px-5 py-2.5 active:opacity-80 ${work() ? "bg-card" : "bg-primary"}`}>
            <Text class={`text-sub font-semibold ${work() ? "" : "text-primary-foreground"}`}>{`Open on ${computer()}`}</Text>
          </Button>
        </If>
      </View>
    </NavPage>
  );
}
