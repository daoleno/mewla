import { cleanup, effect, lifecycle, platform, setAccessibilityFocus, signal, Text, untracked, View, type ViewRef } from "nsh";
import { openPermissions } from "../permissions/jump";
import type { Signal } from "nsh";
import { computerWorkRows, type ComputerWorkRow, type WorkRowTone } from "../../core/computer/computerWork";
import { canSwitch, computerEntry, LOAD_FRESH_MS, loadLine, loadTiles, type ComputerEntry } from "../../core/computer/reach";
import { setServerAutoConnect, type StoredServer } from "../../core/servers";
import { serverForComputer } from "../../core/settings/computerTeam";
import type { Worker } from "../../core/sessions/workers";
import { color } from "../kit/colors";
import type { IconName } from "../kit/Icon";
import { Page, Row, RowButton, Section, StatGrid, StatTile } from "../kit/kit";
import type { StateTone } from "../../core/more/colour";
import { tile } from "../kit/RowTile";
import { checks } from "../more/settings/computers";
import { connection, current, servers, switchTo, workers } from "../session";
import { goHome, nav, openSession, openWorkDetail } from "../shell/nav";
import { clock } from "../calendar/clock";
import { openNotificationLink } from "../push/push";
import { AgentVersions } from "./AgentVersions";
import { computersView, computerTwins, otherState, pairsHere, switchName, when } from "./computers";
import { daemon } from "../more/daemon";
import { answeredNow, askFailedNow, askSessionWorks, connectCount, destinationOf, sessionWorkOf, sessionWorks, sessionWorksGeneration } from "./sessionWorks";

/**
 * The Workers a computer's page lists: this computer's Brain's Workers that run there (by its daemon id), or for the
 * computer in use, the delegated Workers that run on it. Newest first.
 */
export function workersOn(all: readonly Worker[], entry: Pick<ComputerEntry, "reach" | "key">): Worker[] {
  const mine = entry.reach === "current"
    ? all.filter((w) => w.delegated && !w.computer && !w.lent_to)
    : all.filter((w) => w.computer_id?.toLowerCase() === entry.key);
  return mine.sort((a, b) => (b.updated_at ?? 0) - (a.updated_at ?? 0));
}

/** One computer's page's key, from its row: its daemon id, else `server:<id>`. */
export function openComputer(key: string): void {
  nav.push({ name: "peer", key });
}

/** Another computer paired with this app becomes the one in use; home says Connecting… until it is up. */
export function useComputer(entry: ComputerEntry): void {
  if (!entry.server) return;
  void setServerAutoConnect(entry.server.id, true);
  switchTo(entry.server);
  goHome();
}

/** The row each computer's page opened something from, to give the focus back to on the way back. */
const returnRows = new Map<string, string>();

/** Whether a computer's Finished group is open, kept while the app runs: back on the page finds it as it was. */
const finishedOpen = new Map<string, Signal<boolean>>();
const resourcesOpen = new Map<string, Signal<boolean>>();
function remembered(memory: Map<string, Signal<boolean>>, key: string): Signal<boolean> {
  let flag = memory.get(key);
  if (!flag) memory.set(key, (flag = signal(false)));
  return flag;
}

const TONE: Record<WorkRowTone, StateTone> = { attention: "warn", run: "ok", ok: "ok", failed: "error", off: "off" };
function leadOf(row: ComputerWorkRow): IconName {
  if (row.group === "needs") return "hand";
  if (row.group === "working") return "pulse";
  if (row.group === "failed" || row.tone === "failed") return "alert-circle";
  if (row.group === "back") return "return-forward";
  return row.tone === "ok" ? "check-circle" : "terminal";
}

/** The words under the page's name: in use, online or when last seen, or why it cannot be used. */
function stateWords(entry: ComputerEntry): { word: string; tone: StateTone } {
  if (entry.reach === "current") return { word: connection() === "connected" ? "In use · Connected" : connection() === "connecting" ? "In use · Connecting…" : "In use · Offline", tone: connection() === "connected" ? "ok" : "off" };
  if (entry.reach === "none") return { word: "Pair again to use it", tone: "error" };
  if (entry.server) {
    const own = otherState(entry.server);
    return { word: own.word || "Paired", tone: own.dim ? "off" : "ok" };
  }
  const peer = entry.peer!;
  return peer.online ? { word: "Online", tone: "ok" } : { word: peer.lastSeen ? `Offline · last seen ${when(peer.lastSeen)}` : "Offline", tone: "off" };
}

/**
 * One computer's page, the same whatever way it is reached: its state, what only the person can mend (it refused the
 * computer in use, it forgot this app), the Work Brain runs there (what asks you, what runs, the results to review,
 * what failed, then what ended, folded; one row per Work), then how this app uses it and what it can do from here
 * (use it, pair it), its load (folded), and its settings. Opening it never switches computers.
 */
export function ComputerDetail(props: { computerKey: string }) {
  const entry = () => computerEntry(props.computerKey, { servers: servers(), currentId: current()?.id, view: computersView(), checks: checks() });
  // What it was when the page opened: a computer gone since (removed, forgotten by the computer in use) keeps its name.
  const opened = untracked(entry);
  const name = () => entry()?.name ?? opened?.name ?? "Computer";
  // Removed from its settings: the page leaves too, once it is on top again (the settings page leaves first).
  const removed = () => Boolean(opened?.server) && !servers().some((s) => s.id === opened!.server!.id);
  let left = false;
  effect(() => {
    const top = nav.routes().at(-1);
    if (left || !removed() || top?.name !== "peer" || top.key !== props.computerKey) return;
    left = true;
    untracked(() => nav.pop());
  });
  // A computer seen only through the one in use is unknown while that one has not said (a reconnect): not gone.
  const unheard = () => !entry() && !opened?.server && computersView() === null;
  const list = () => (entry() ? workersOn(workers(), entry()!) : []);
  const rows = () => computerWorkRows(list(), sessionWorkOf);
  const finished = remembered(finishedOpen, props.computerKey);
  const resources = remembered(resourcesOpen, props.computerKey);
  const notes = signal<Record<string, string>>({});
  const opening = signal("");

  // The Workers' Work is asked for when the page shows, again each time it is shown (a Worker moves on), and again
  // when the answers went stale (a reconnect, a Work that changed). A failure is said on each row it left unasked
  // (askFailedNow), with Try again; it is not asked again by itself until the answers go stale.
  let askedFor = "";
  effect(() => {
    const ids = list().map((w) => w.id);
    const key = `${lifecycle() === "active"}|${connection()}|${sessionWorksGeneration()}|${ids.join(",")}`;
    untracked(() => {
      if (key === askedFor || lifecycle() !== "active" || connection() !== "connected") return;
      const fresh = !askedFor.startsWith("true|connected");
      askedFor = key;
      if (ids.length) void askSessionWorks(ids, { again: fresh }).catch(() => {});
    });
  });

  // A tap's answer opens something only while it still belongs here: this page alive and on top, the same computer
  // in use, the Worker still listed on it, and no later tap since.
  let alive = true;
  cleanup(() => { alive = false; });
  let taps = 0;
  const onTop = () => {
    const top = nav.routes().at(-1);
    return top?.name === "peer" && top.key === props.computerKey;
  };
  // Back from what a row opened (its Work, its terminal, a file from there): the focus returns to that row. The row
  // is kept per computer, not by this page: a page two or more under the top can be drawn again on its way back.
  const rowNodes = new Map<string, ViewRef>();
  let away = returnRows.has(props.computerKey);
  const focusRow = (id: string, tries = 10) => {
    const node = rowNodes.get(id);
    if (node) return setAccessibilityFocus(node);
    if (tries > 0) setTimeout(() => focusRow(id, tries - 1), 50);
  };
  effect(() => {
    const here = onTop();
    untracked(() => {
      if (!here) away = true;
      else if (away) {
        away = false;
        const id = returnRows.get(props.computerKey);
        returnRows.delete(props.computerKey);
        if (id) setTimeout(() => focusRow(id), 0);
      }
    });
  });
  cleanup(() => {
    // Left for good (not just drawn no more under the pages it opened): nothing to return to.
    if (!untracked(nav.routes).some((r) => r.name === "peer" && (r as { key?: string }).key === props.computerKey)) returnRows.delete(props.computerKey);
  });

  /** The computer that has an ended Worker's conversation, when this app is paired with it. */
  const pairedWith = (row: ComputerWorkRow): StoredServer | null => {
    const worker = list().find((w) => w.id === row.sessionId);
    return worker?.computer ? serverForComputer(servers(), worker.computer_id, current()?.id ?? null) : null;
  };
  /**
   * An ended Worker of another computer that the computer in use says has no Work of its Brain: nothing here leads
   * anywhere (its terminal ended there). The row has no chevron and says where its conversation is.
   */
  const deadEnd = (row: ComputerWorkRow) => row.remote && !row.live && !row.workId && (sessionWorks().support === "unsupported" || (answeredNow(row.sessionId) && Boolean(sessionWorks().none[row.sessionId])));

  async function open(row: ComputerWorkRow): Promise<void> {
    if (opening() || deadEnd(row)) return;
    returnRows.set(props.computerKey, row.sessionId);
    // Its agent asks in its terminal: the terminal is where the answer goes.
    if (row.asks === "agent") return openSession(row.sessionId);
    const tap = ++taps;
    const server = untracked(current)?.id;
    const bound = untracked(daemon);
    const link = connectCount();
    const same = () => untracked(current)?.id === server && untracked(daemon) === bound && connectCount() === link && untracked(connection) === "connected";
    const still = () => alive && tap === taps && same() && untracked(onTop) && untracked(list).some((w) => w.id === row.sessionId);
    opening.set(row.sessionId);
    notes.set({ ...notes(), [row.sessionId]: "" });
    try {
      const to = await destinationOf(row.sessionId);
      if (!still()) {
        // Answered over a link that has since dropped or come back: the answer may be old; the row asks to try again.
        if (alive && tap === taps && untracked(current)?.id === server && untracked(onTop) && !same()) notes.set({ ...notes(), [row.sessionId]: `Couldn't ask ${current()?.name || "the computer in use"} for its Work.` });
        return;
      }
      if (to.kind === "work") return openWorkDetail(to.workId);
      // No Work: a live Worker's terminal, or the conversation of one that ran here, is what there is to read.
      if (row.live || !row.remote) return openSession(to.sessionId);
      // An ended Worker of another computer: its row now says so (deadEnd), with the way to that computer.
    } catch {
      if (!alive || tap !== taps || untracked(current)?.id !== server) return;
      notes.set({ ...notes(), [row.sessionId]: `Couldn't ask ${current()?.name || "the computer in use"} for its Work.` });
    } finally {
      if (tap === taps) opening.set("");
    }
  }

  /** A row whose Work could not be asked of the computer in use: not known, not "none". */
  const unasked = (row: ComputerWorkRow) => !row.workId && sessionWorkOf(row.sessionId) === undefined && askFailedNow(row.sessionId);
  const couldNot = () => `Couldn't ask ${current()?.name || "the computer in use"} for its Work.`;
  /** Try again on a row: every row of this page left unasked is asked again, in one go; the pressed one then opens. */
  function retry(row: ComputerWorkRow): void {
    const others = untracked(list).map((w) => w.id).filter((id) => id !== row.sessionId && untracked(() => askFailedNow(id)));
    // One request for all of them; the pressed row's open waits on it rather than asking on its own.
    if (others.length) void askSessionWorks([row.sessionId, ...others], { again: true }).catch(() => {});
    void open(row);
  }

  const WorkRow = (p: { row: ComputerWorkRow }) => {
    const ended = () => deadEnd(p.row);
    const there = () => (ended() ? pairedWith(p.row) : null);
    const cur = () => current()?.name || "the computer in use";
    const worker = () => list().find((w) => w.id === p.row.sessionId);
    const where = () => worker()?.computer || "the computer it ran on";
    // What it said of itself, the one thing of it the computer in use has: shown as its summary, never as a report.
    const said = () => (ended() ? (worker()?.summary ?? "").trim() : "");
    return (
      <View>
        <Row nodeRef={(node) => rowNodes.set(p.row.sessionId, node)} testID={`computer-work-${p.row.sessionId}`} lead={tile(leadOf(p.row))} title={p.row.title}
          subtitle={p.row.doing ? `${p.row.state} · ${p.row.doing}` : p.row.state} subtitleOneLine subtitleTone={TONE[p.row.tone]}
          reading={opening() === p.row.sessionId} chevron={!ended() && opening() !== p.row.sessionId}
          accessibilityLabel={[p.row.title, p.row.state].join(", ")}
          accessibilityHint={ended() ? undefined : p.row.asks === "agent" ? "Opens its terminal" : "Opens its Work, or its Session when it has none"}
          onPress={ended() ? undefined : () => void open(p.row)} />
        <If when={notes()[p.row.sessionId] || (opening() !== p.row.sessionId && unasked(p.row) ? couldNot() : "")}>{(text) => <View class="flex-row items-center gap-3 px-4 pb-3">
          <Text testID={`computer-work-${p.row.sessionId}-note`} class="min-w-0 flex-1 text-sub text-muted-foreground" android={{ accessibilityLiveRegion: "polite" }}>{text()}</Text>
          <RowButton testID={`computer-work-${p.row.sessionId}-retry`} label="Try again" onPress={() => retry(p.row)} />
        </View>}</If>
        {/* Its terminal ended on the other computer, and the computer in use has no Work for it: what it said of
            itself, when it said anything, then where more may be. Nothing promises that computer kept it. */}
        <If when={said()}><View testID={`computer-work-${p.row.sessionId}-summary`} class="gap-0.5 px-4 pb-1">
          <Text class="text-caption font-semibold text-muted-foreground">Last summary</Text>
          <Text class="text-sub">{said()}</Text>
        </View></If>
        <If when={ended()}><View class="gap-2 px-4 pb-3">
          <Text testID={`computer-work-${p.row.sessionId}-where`} class="text-sub text-muted-foreground">{sessionWorks().support === "unsupported"
            ? `Update ${cur()} to open the Work of Workers on ${where()}.`
            : [said() ? "" : `${cur()} has nothing it wrote.`, there() ? `Its conversation is on ${where()} if it was kept there.` : pairsHere() ? `Pair ${where()} with this app to read its conversation there, if it was kept.` : `Mewla on ${where()} has its conversation, if it was kept.`].filter(Boolean).join(" ")}</Text>
          <If when={there()}>{(s) => <View class="flex-row"><RowButton testID={`computer-work-${p.row.sessionId}-there`} label={`Switch to ${switchName(s())}`} accessibilityLabel={`Switch this app to ${switchName(s())} and open this Worker there`}
            onPress={() => openNotificationLink(`mewla://sessions/${encodeURIComponent(p.row.sessionId)}?serverId=${encodeURIComponent(s().id)}${current() ? `&from=${encodeURIComponent(current()!.id)}` : ""}`)} /></View>}</If>
        </View></If>
      </View>
    );
  };

  const load = () => entry()?.peer?.load;
  const sampled = () => {
    const at = load()?.sampledAt;
    if (!at) return "";
    return clock().now - at > LOAD_FRESH_MS ? `As of ${when(at)}` : "Now";
  };

  return (
    <Page display title={name()} testID="computer-detail">
      <View class="flex-row items-center gap-2 pb-2 pl-1">
        <View class="size-2 rounded-full" style={{ backgroundColor: color(entry() && stateWords(entry()!).tone === "ok" ? "ok" : "soft") }} />
        <Text testID="computer-detail-state" class="text-sub text-muted-foreground">{entry() ? [computerTwins()[props.computerKey], stateWords(entry()!).word].filter(Boolean).join(" · ") : unheard() ? `Not known until ${current()?.name || "the computer in use"} answers` : "No longer listed"}</Text>
      </View>

      <If when={entry()} else={<If when={!unheard()}><Section><Row testID="computer-detail-gone" title="This computer is no longer paired or used from here" subtitle="It was removed, or the computer in use no longer reaches it." /></Section></If>}>{(e) => <>
        {/* What only the person can mend, first: it said no to the computer in use, or it no longer knows this app. */}
        <If when={e().reach === "none" || ((e().reach === "via" || e().reach === "both") && e().peer?.lets === false)}><Section testID="computer-detail-attention">
          <If when={e().reach === "none"}><Row testID="computer-detail-pair-again" lead={tile("alert-circle")} title="It no longer knows this app" subtitle="Pair it again to use it." chevron onPress={() => nav.push({ name: "pair" })} /></If>
          <If when={(e().reach === "via" || e().reach === "both") && e().peer?.lets === false}><Row testID="computer-detail-refused" lead={tile("alert-circle")}
            title={`It no longer lets ${current()?.name || "the computer in use"} run Workers here`}
            below={<View class="mt-1 gap-2">
              {/* Paired here: its Permissions, at the computer in use's switch. A browser's page reaches only the computer
                  that serves it, so there Mewla on that computer is the way; else pair it. */}
              <If when={e().server} else={<If when={platform.os !== "web"} else={
                  <Text testID="computer-detail-refused-there" class="text-sub text-muted-foreground">{`Allow ${current()?.name || "the computer in use"} again in Mewla on ${e().name}, in Settings › Permissions.`}</Text>
                }><View class="gap-2">
                  <Text class="text-sub text-muted-foreground">{`Pair ${e().name} with this app to allow it from here, or allow it in Mewla on ${e().name}.`}</Text>
                  <View class="flex-row"><RowButton testID="computer-detail-refused-pair" label="Pair" accessibilityLabel={`Pair ${e().name} with this app`} onPress={() => nav.push({ name: "pair" })} /></View>
                </View></If>}>{(s) => (
                  <View class="flex-row"><RowButton testID="computer-detail-refused-allow" label="Open" accessibilityLabel={`Open ${e().name}'s Permissions`} onPress={() => openPermissions({ serverId: s().id, item: `computer:${current()?.daemonId ?? ""}` })} /></View>
                )}</If>
              <View selectable class="gap-0.5">
                <Text class="text-caption text-muted-foreground">{`Or on ${e().name}, in a terminal:`}</Text>
                <Text testID="computer-detail-refused-command" class="font-mono text-code">{`mewla computers allow ${current()?.name || "<computer>"}`}</Text>
              </View>
            </View>} /></If>
        </Section></If>

        <If when={rows().needs.length}><Section title="Needs you" testID="computer-detail-needs">
          <Each of={rows().needs} key={(row) => row.sessionId}>{(row) => <WorkRow row={row()} />}</Each>
        </Section></If>
        <If when={rows().working.length}><Section title="Working" testID="computer-detail-working">
          <Each of={rows().working} key={(row) => row.sessionId}>{(row) => <WorkRow row={row()} />}</Each>
        </Section></If>
        <If when={rows().back.length}><Section title="Results to review" testID="computer-detail-back">
          <Each of={rows().back} key={(row) => row.sessionId}>{(row) => <WorkRow row={row()} />}</Each>
        </Section></If>
        <If when={rows().failed.length}><Section title="Failed" testID="computer-detail-failed">
          <Each of={rows().failed} key={(row) => row.sessionId}>{(row) => <WorkRow row={row()} />}</Each>
        </Section></If>
        <If when={rows().finished.length}><Section testID="computer-detail-finished">
          {/* Folded, it still says when some of its rows could not be asked (their rows say which). */}
          <Row testID="computer-detail-finished-toggle" title={`Finished · ${rows().finished.length}`} expanded={finished()}
            subtitle={!finished() && rows().finished.some(unasked) ? `Couldn't ask ${current()?.name || "the computer in use"} about ${rows().finished.filter(unasked).length}` : undefined}
            trailing={<Text class="text-sub text-muted-foreground">{finished() ? "Hide" : "Show"}</Text>}
            onPress={() => finished.set(!finished())} />
          <If when={finished()}><Each of={rows().finished} key={(row) => row.sessionId}>{(row) => <WorkRow row={row()} />}</Each></If>
        </Section></If>
        <If when={!list().length && e().reach !== "direct" && e().reach !== "none"}><Section testID="computer-detail-no-work">
          <Row title="No Work from Brain on it" />
        </Section></If>

        {/* How this app uses it, and the one thing it can do about that: routine, under its Work. */}
        <If when={e().reach !== "none"}><Section title="Connection" testID="computer-detail-use">
          <If when={e().reach === "current"}><Row testID="computer-detail-in-use" lead={tile("check-circle")} title="In use on this app" /></If>
          <If when={canSwitch(e().reach)}><Row testID="computer-detail-paired" lead={tile("link")} title="Paired with this app"
            trailing={<RowButton testID="computer-detail-switch" label="Use" accessibilityLabel={`Use ${e().name}`} onPress={() => useComputer(e())} />} /></If>
          {/* What the computer in use can do with it (start Workers there, read its files), and what only pairing this
              app with it gives (use it directly: switch to it, its terminals, its screen). */}
          <If when={(e().reach === "via" || e().reach === "both") && e().peer?.lets !== false}><Row testID="computer-detail-via" lead={tile("git-network")} title={`Brain on ${current()?.name || "the computer in use"} can run Workers here`} /></If>
          {/* A browser's page cannot pair another computer: there its terminals and screen are in Mewla on it. */}
          <If when={e().reach === "via"}><If when={pairsHere()} else={<Row testID="computer-detail-direct" lead={tile("qr-code")} title={`Its terminals and screen: in Mewla on ${e().name}`} />}>
            <Row testID="computer-detail-pair" lead={tile("qr-code")} title="Pair with this app" subtitle="To use it directly: its terminals and screen" chevron onPress={() => nav.push({ name: "pair" })} />
          </If></If>
        </Section></If>

        {/* Only a computer paired with this app answers for its agents. */}
        <If when={e().server}>{(s) => <AgentVersions server={s()} up={e().reach === "current" ? connection() === "connected" : !otherState(s()).dim} />}</If>

        {/* Its load: one line, the tiles under it. Only what it said while online; nothing from before. */}
        <If when={load()}>{(l) => <Section testID="computer-detail-resources">
          {/* Folded: the figures in one line, wrapped rather than cut; open, the tiles say them, the line only when. */}
          <Row testID="computer-detail-resources-toggle" lead={tile("resources")} title="Resources" subtitle={resources() ? sampled() || undefined : [loadLine(l()), sampled()].filter(Boolean).join(" · ")}
            expanded={resources()} trailing={<Text class="text-sub text-muted-foreground">{resources() ? "Hide" : "Show"}</Text>} onPress={() => resources.set(!resources())} />
          <If when={resources()}><View class="px-3 pb-3"><StatGrid testID="computer-detail-load">
            <Each of={loadTiles(l())} key={(t) => t.label}>{(t) => <StatTile testID={`computer-detail-${t().label.toLowerCase()}`} label={t().label} value={t().value} detail={t().detail} share={t().share} />}</Each>
          </StatGrid></View></If>
        </Section>}</If>
        <If when={e().reach === "current"}><Section><Row testID="computer-detail-resources-page" lead={tile("resources")} title="Resources" chevron onPress={() => nav.push({ name: "resources" })} /></Section></If>

        <If when={e().server}>{(s) => <Section>
          <Row testID="computer-detail-settings" lead={tile("settings")} title="Name, address and rules" chevron onPress={() => nav.push({ name: "settings-computer", id: s().id })} />
        </Section>}</If>
      </>}</If>
      <View class="h-6" />
    </Page>
  );
}
