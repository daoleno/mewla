import { effect, lifecycle, signal, Text, untracked, View } from "nsh";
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
import { computersView, otherState, when } from "./computers";
import { askSessionWorks, destinationOf, sessionWorkOf, sessionWorks } from "./sessionWorks";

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
  return row.tone === "ok" ? "check-circle" : row.tone === "failed" ? "alert-circle" : "terminal";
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
 * One computer's page (owner 12-14: one computer, one stable page, whatever way it is reached): its state, how this
 * app uses it and what it can do from here (use it, pair it), the Work Brain runs there (what asks you first, then
 * what runs, then what ended, folded), its load (folded), and its settings. Opening it never switches computers.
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

  // The Workers' Work is asked for when the page shows and again each time it is shown (a Worker moves on).
  let askedFor = "";
  effect(() => {
    const ids = list().map((w) => w.id);
    const key = `${lifecycle() === "active"}|${connection()}|${ids.join(",")}`;
    untracked(() => {
      if (key === askedFor || lifecycle() !== "active" || connection() !== "connected") return;
      const fresh = !askedFor.startsWith("true|connected");
      askedFor = key;
      if (ids.length) void askSessionWorks(ids, { again: fresh }).catch(() => {});
    });
  });

  /** A finished Worker of another computer with no Work to open: the computer that has its terminal, when this app is paired with it. */
  const elsewhere = signal<Record<string, StoredServer | null>>({});
  async function open(row: ComputerWorkRow): Promise<void> {
    if (opening()) return;
    opening.set(row.sessionId);
    notes.set({ ...notes(), [row.sessionId]: "" });
    try {
      const to = await destinationOf(row.sessionId);
      if (to.kind === "work") return openWorkDetail(to.workId);
      const cur = current()?.name || "This computer";
      const worker = untracked(list).find((w) => w.id === row.sessionId);
      // Its terminal is on another computer and its agent ended: the proxied pane would be a blank terminal (owner
      // 12-14). It stays here and says why, with the way to its terminal when this app is paired with that computer.
      if (worker?.computer && !(worker.status === "running" || worker.status === "blocked" || worker.status === "unknown")) {
        const there = serverForComputer(servers(), worker.computer_id, current()?.id ?? null);
        elsewhere.set({ ...elsewhere(), [row.sessionId]: there });
        notes.set({ ...notes(), [row.sessionId]: to.why === "old_computer"
          ? `${cur} is too old to name this Worker's Work. Update it to read the Work here.`
          : `It ended on ${worker.computer} without a Work from Brain here: nothing more to read on ${cur}.` });
        return;
      }
      // A live one, or one of this computer: its Session is the record there is; the row says why it is not a Work.
      notes.set({ ...notes(), [row.sessionId]: to.why === "old_computer" ? `${cur} is too old to name this Worker's Work. Update it to read the Work here.` : "" });
      openSession(to.sessionId);
    } catch {
      notes.set({ ...notes(), [row.sessionId]: `Couldn't ask ${current()?.name || "the computer"} for its Work. Tap to try again.` });
    } finally {
      opening.set("");
    }
  }

  const WorkRow = (p: { row: ComputerWorkRow }) => (
    <View>
      <Row testID={`computer-work-${p.row.sessionId}`} lead={tile(leadOf(p.row))} title={p.row.title}
        subtitle={p.row.doing ? `${p.row.state} · ${p.row.doing}` : p.row.state} subtitleOneLine subtitleTone={TONE[p.row.tone]}
        reading={opening() === p.row.sessionId} chevron={opening() !== p.row.sessionId}
        accessibilityLabel={[p.row.title, p.row.state].join(", ")} accessibilityHint={p.row.workId ? "Opens its Work" : "Opens its Work, or its Session when it has none"}
        onPress={() => void open(p.row)} />
      <If when={notes()[p.row.sessionId]}><View class="gap-2 px-4 pb-3">
        <Text testID={`computer-work-${p.row.sessionId}-note`} class="text-sub text-muted-foreground" android={{ accessibilityLiveRegion: "polite" }}>{notes()[p.row.sessionId]}</Text>
        {/* Its terminal is there: opening it makes that computer the one in use, so the button says so. */}
        <If when={elsewhere()[p.row.sessionId]}>{(there) => <View class="flex-row">
          <RowButton testID={`computer-work-${p.row.sessionId}-there`} label={`Switch to ${there().name || "it"} and open`} onPress={() => openNotificationLink(`mewla://sessions/${encodeURIComponent(p.row.sessionId)}?serverId=${encodeURIComponent(there().id)}`)} />
        </View>}</If>
      </View></If>
    </View>
  );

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
        <Text testID="computer-detail-state" class="text-sub text-muted-foreground">{entry() ? stateWords(entry()!).word : unheard() ? `Not known until ${current()?.name || "the computer in use"} answers` : "No longer listed"}</Text>
      </View>

      <If when={entry()} else={<If when={!unheard()}><Section><Row testID="computer-detail-gone" title="This computer is no longer paired or used from here" subtitle="It was removed, or the computer in use no longer reaches it." /></Section></If>}>{(e) => <>
        {/* How this app uses it, and the one thing it can do about that. */}
        <Section title="Connection" testID="computer-detail-use">
          <If when={e().reach === "current"}><Row testID="computer-detail-in-use" lead={tile("check-circle")} title="In use on this app" /></If>
          <If when={canSwitch(e().reach)}><Row testID="computer-detail-paired" lead={tile("link")} title="Paired with this app"
            trailing={<RowButton testID="computer-detail-switch" label="Use" accessibilityLabel={`Use ${e().name}`} onPress={() => useComputer(e())} />} /></If>
          <If when={e().reach === "none"}><Row testID="computer-detail-pair-again" lead={tile("alert-circle")} title="It no longer knows this app" subtitle="Pair it again to use it." chevron onPress={() => nav.push({ name: "pair" })} /></If>
          <If when={e().reach === "via" || e().reach === "both"}><Row testID="computer-detail-via" lead={tile("git-network")} title={`Brain on ${current()?.name || "the computer in use"} uses it`} /></If>
          <If when={e().reach === "via"}><Row testID="computer-detail-pair" lead={tile("qr-code")} title="Pair with this app" subtitle="To switch to it and open its terminals" chevron onPress={() => nav.push({ name: "pair" })} /></If>
        </Section>

        <If when={rows().needs.length}><Section title="Needs you" testID="computer-detail-needs">
          <Each of={rows().needs} key={(row) => row.sessionId}>{(row) => <WorkRow row={row()} />}</Each>
        </Section></If>
        <If when={rows().working.length}><Section title="Working" testID="computer-detail-working">
          <Each of={rows().working} key={(row) => row.sessionId}>{(row) => <WorkRow row={row()} />}</Each>
        </Section></If>
        <If when={rows().finished.length}><Section testID="computer-detail-finished">
          <Row testID="computer-detail-finished-toggle" title={`Finished · ${rows().finished.length}`} expanded={finished()}
            trailing={<Text class="text-sub text-muted-foreground">{finished() ? "Hide" : "Show"}</Text>}
            onPress={() => finished.set(!finished())} />
          <If when={finished()}><Each of={rows().finished} key={(row) => row.sessionId}>{(row) => <WorkRow row={row()} />}</Each></If>
        </Section></If>
        <If when={!list().length && e().reach !== "direct" && e().reach !== "none"}><Section testID="computer-detail-no-work">
          <Row title="No Work from Brain on it" />
        </Section></If>
        <If when={sessionWorks().support === "unsupported" && list().length}><View class="mt-2 px-4"><Text testID="computer-detail-old" class="text-caption text-muted-foreground">{`Update ${current()?.name || "the computer in use"} to open finished Work from here.`}</Text></View></If>

        {/* Its load: one line, the tiles under it. Only what it said while online; nothing from before. */}
        <If when={load()}>{(l) => <Section testID="computer-detail-resources">
          <Row testID="computer-detail-resources-toggle" lead={tile("resources")} title="Resources" subtitle={[loadLine(l()), sampled()].filter(Boolean).join(" · ")} subtitleOneLine
            expanded={resources()} trailing={<Text class="text-sub text-muted-foreground">{resources() ? "Hide" : "Show"}</Text>} onPress={() => resources.set(!resources())} />
          <If when={resources()}><View class="px-3 pb-3"><StatGrid testID="computer-detail-load">
            <Each of={loadTiles(l())} key={(t) => t.label}>{(t) => <StatTile testID={`computer-detail-${t().label.toLowerCase()}`} label={t().label} value={t().value} detail={t().detail} share={t().share} />}</Each>
          </StatGrid></View></If>
        </Section>}</If>
        <If when={e().reach === "current"}><Section><Row testID="computer-detail-resources-page" lead={tile("resources")} title="Resources" chevron onPress={() => nav.push({ name: "resources" })} /></Section></If>

        <If when={e().server}>{(s) => <Section>
          <Row testID="computer-detail-settings" lead={tile("settings")} title="Name, address, rules and access" chevron onPress={() => nav.push({ name: "settings-computer", id: s().id })} />
        </Section>}</If>
      </>}</If>
      <View class="h-6" />
    </Page>
  );
}
