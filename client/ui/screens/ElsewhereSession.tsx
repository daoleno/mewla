import { cleanup, effect, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { refusedLine } from "../../core/computer/computerWork";
import { serverForComputer } from "../../core/settings/computerTeam";
import { workerComputerLabel } from "../../core/sessions/workerPresentation";
import { listTime } from "../../core/sessions/listRow";
import { threadIsHere, type Worker } from "../../core/sessions/workers";
import { endedSessionHint } from "../../core/session/endedSessions";
import { connection, current, resumeConnection, servers } from "../session";
import { BusyPlace, StateView } from "../kit/wait";
import { openNotificationLink } from "../push/push";
import { NavPage } from "../shell/NavPage";
import { nav, openWorkDetail } from "../shell/nav";
import { answeredNow, askSessionWorks, connectCount, sessionRefusedBy, sessionWorkOf } from "../computer/sessionWorks";
import { daemon } from "../more/daemon";
import { pairsHere, switchName } from "../computer/computers";

/** How long Switch to waits for the Worker's Work before it switches without it. */
const OPEN_WAIT_MS = 4_000;

/** Its agent is there: one that only reported "done" still has its process. */
const live = (worker: Worker) => Boolean(worker.process_id) || worker.status === "running" || worker.status === "blocked" || worker.status === "unknown";

/**
 * Whether a Session route must show this page instead of a terminal: a Worker of this computer's Brain that runs on
 * another computer, when the terminal here would be empty. The computer in use cannot show that computer's panes
 * (too old to), or the Worker's agent ended there (its pane is gone), or that computer is not heard from. One whose
 * thread the computer in use holds opens as any Session: its chat is read here whatever became of its pane.
 *
 * A "rw-…" id the list does not have is said to have ended elsewhere only when it is known to be this computer's
 * Brain's Worker (`ours`: its Work, or the Work page that opened it, names it) and the list is in: a "rw-…" id is
 * also how the computer it ran on knows its own Session (its `lent_id`), and before the list arrives nothing is known
 * (computers round 3: "Open on Lab-Mini" landed on "It ended on another computer" on Lab-Mini itself).
 */
export function elsewhereOf(found: Worker | undefined, routeId: string, proxies: boolean, known: { hydrated: boolean; ours: boolean }): boolean {
  if (!found) return routeId.startsWith("rw-") && known.hydrated && known.ours;
  if (!found.computer) return false;
  if (threadIsHere(found)) return false;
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
    if (!worker && sessionRefusedBy(props.id)) return refusedLine(sessionRefusedBy(props.id));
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
    if (computer()) return pairsHere()
      ? `Its agent ended, so it has no terminal. Pair ${computer()} with this app to read its conversation there, if it was kept.`
      : `Its agent ended, so it has no terminal. Mewla on ${computer()} has its conversation, if it was kept.`;
    return "Its agent ended, so it has no terminal.";
  };
  // The switch names where it goes (the computer's id when another has its name), and carries where it came from and
  // the Work there, so a Session with nothing to read on that computer leads back (Session's `nothingHere`).
  // Its Work, asked of the computer in use once it is connected (a Worker opened by a link or from the Sessions list):
  // for Open its Work, and for the way back from the computer Switch to goes to.
  effect(() => {
    if (connection() !== "connected") return;
    untracked(() => { if (!answeredNow(props.id)) void askSessionWorks([props.id]).catch(() => {}); });
  });
  // One press at a time, said on the button while its Work is found. What the press was made on (this page on top,
  // the computer in use over the same link, the computer it switches to as paired then) must all still stand when the
  // answer comes: else it goes nowhere (REVIEW-b9c484632: Back, then a late answer switched the app anyway).
  const opening = signal(false);
  const lost = signal(false);
  let alive = true;
  cleanup(() => { alive = false; });
  const openThere = async () => {
    const server = untracked(target);
    if (!server || untracked(opening)) return;
    const from = untracked(current)?.id;
    const route = untracked(nav.routes).at(-1);
    const bound = untracked(daemon);
    const link = connectCount();
    // Pressed while connected: an answer over a link that dropped since is not followed. Pressed while not connected
    // (its Work can't be asked), the switch itself needs nothing of this computer.
    const up = untracked(connection) === "connected";
    const sameTarget = () => {
      const now = untracked(target);
      return !!now && now.id === server.id && now.daemonId === server.daemonId && now.url === server.url;
    };
    const here = () => alive && untracked(nav.routes).at(-1) === route;
    const still = () => here() && untracked(current)?.id === from && untracked(daemon) === bound && connectCount() === link && (!up || untracked(connection) === "connected") && sameTarget();
    opening.set(true);
    lost.set(false);
    try {
      // Pressed before the answer came: it is asked first, for at most a few seconds (a failure, or no answer by then,
      // leaves the way back to this Worker on the computer it came from).
      if (!untracked(() => answeredNow(props.id))) {
        await Promise.race([askSessionWorks([props.id]).catch(() => {}), new Promise((done) => setTimeout(done, OPEN_WAIT_MS))]);
      }
    } finally {
      if (alive) opening.set(false);
    }
    if (!still()) {
      // Still on this page, but the link or the pairing moved under it: said, never followed.
      if (here()) lost.set(true);
      return;
    }
    const workId = untracked(() => sessionWorkOf(props.id))?.workId;
    const back = `${from ? `&from=${encodeURIComponent(from)}` : ""}${from && workId ? `&work=${encodeURIComponent(workId)}` : ""}`;
    openNotificationLink(`mewla://sessions/${encodeURIComponent(props.id)}?serverId=${encodeURIComponent(server.id)}${back}`);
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
        <If when={target()} else={<If when={!ended() && computer()}><Text class="text-sub text-muted-foreground text-center">{pairsHere() ? `Pair ${computer()} with this app to see its terminal and screen.` : `Its terminal and screen are in Mewla on ${computer()}.`}</Text></If>}>{(server) => (
          <View class="items-center gap-1">
            <Button testID="session-elsewhere-open" accessibilityLabel={`Switch this app to ${switchName(server())} and open this Worker there`} accessibilityState={{ busy: opening() }}
              onPress={() => void openThere()} class={`rounded-full px-5 py-2.5 active:opacity-80 ${opening() ? "opacity-70 " : ""}${work() ? "bg-card" : "bg-primary"}`}>
              <Text class={`text-sub font-semibold ${work() ? "" : "text-primary-foreground"}`}>{opening() ? "Finding its Work…" : `Switch to ${switchName(server())}`}</Text>
            </Button>
            <If when={lost()}><Text testID="session-elsewhere-lost" class="text-sub text-muted-foreground text-center" android={{ accessibilityLiveRegion: "polite" }}>{`The connection changed before it opened. Try again.`}</Text></If>
          </View>
        )}</If>
      </View>
    </NavPage>
  );
}

/**
 * A "rw-…" link while it is looked for: the computer's list, then, for one it does not list, its Brain's word on it.
 * Reading, slow, no answer and offline are each said, with Try again; the page's Back leaves. Never an empty terminal.
 */
export function SessionLooking() {
  return (
    <NavPage title="" testID="session-resolving">
      <BusyPlace label="Finding this Session" testID="session-resolving-wait" rows={4} onRetry={() => resumeConnection()} />
    </NavPage>
  );
}

/**
 * A "rw-…" link the computer in use does not list, and whose Brain names no Work for it: said as that, with where the
 * Sessions it has are. Why it is not there is not known, so not said. `failed`: the computer could not be asked.
 */
export function SessionNotListed(props: { failed: () => boolean; retry: () => void; allSessions: () => void }) {
  const cur = () => current()?.name || "The computer in use";
  return (
    <NavPage title="" testID="session-missing">
      <View class="flex-1 justify-center">
        <If when={props.failed()} else={
          <StateView icon="terminal" testID="session-missing-none" title={`${cur()} doesn't list this Session`}
            actions={[{ title: "All Sessions", onPress: props.allSessions, testID: "session-missing-all" }]} />
        }>
          <StateView icon="alert-circle" testID="session-missing-failed" title={`Couldn't ask ${cur()} about this Session`}
            actions={[{ title: "Try again", onPress: props.retry, testID: "session-missing-retry" }]} />
        </If>
      </View>
    </NavPage>
  );
}
