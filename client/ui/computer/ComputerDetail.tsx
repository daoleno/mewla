import { cleanup, effect, lifecycle, platform, signal, Text, untracked, View } from "nsh";
import { openPermissions } from "../permissions/jump";
import { computerWorkCounts, workersOn } from "../../core/computer/computerWork";
import { canSwitch, computerEntry, LOAD_FRESH_MS, loadOfReading, loadTiles, type ComputerEntry } from "../../core/computer/reach";
import type { PeerLoad } from "../../core/computer/computers";
import { ResourcePoller } from "../../core/resources/poll";
import { hasMachineReading, type ResourceTelemetry } from "../../core/resources/resourceTelemetry";
import { setServerAutoConnect } from "../../core/servers";
import { color } from "../kit/colors";
import { Page, Row, RowButton, Section, StatGrid, StatTile } from "../kit/kit";
import type { StateTone } from "../../core/more/colour";
import { tile } from "../kit/RowTile";
import { checks } from "../more/settings/computers";
import { connection, current, servers, switchTo, workers } from "../session";
import { goHome, nav } from "../shell/nav";
import { clock } from "../calendar/clock";
import { AgentVersions } from "./AgentVersions";
import { computersView, computerTwins, otherState, pairsHere, when } from "./computers";
import { daemon } from "../more/daemon";
import type { Daemon } from "../../core/more/daemon";
import { sessionWorkOf } from "./sessionWorks";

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
 * One computer's page, the same whatever way it is reached. It is about the computer: whether it is reachable (and, in
 * the same line, how many of Brain's Workers run there), what only the person can mend first (it refused the computer
 * in use, it forgot this app, an agent could not be updated), then how loaded it is, its agents' versions, how this app
 * uses it and what it can do from here (use it, pair it), and its settings. The Work itself is on the Work page and its
 * Sessions in All Sessions, not here. Opening it never switches computers.
 */
export function ComputerDetail(props: { computerKey: string }) {
  const entry = () => computerEntry(props.computerKey, { servers: servers(), currentId: current()?.id, view: computersView(), checks: checks() });
  // What it was when the page opened: a computer gone since (removed, forgotten by the computer in use) keeps its name.
  const opened = untracked(entry);
  const name = () => entry()?.name ?? opened?.name ?? "Computer";
  // Removed from its settings: the page leaves too, once it is on top again (the settings page leaves first).
  const removed = () => Boolean(opened?.server) && !servers().some((s) => s.id === opened!.server!.id);
  const onTop = () => {
    const top = nav.routes().at(-1);
    return top?.name === "peer" && top.key === props.computerKey;
  };
  let left = false;
  effect(() => {
    if (left || !removed() || !onTop()) return;
    left = true;
    untracked(() => nav.pop());
  });
  // A computer seen only through the one in use is unknown while that one has not said (a reconnect): not gone.
  const unheard = () => !entry() && !opened?.server && computersView() === null;
  /** How many of Brain's Workers run there, while it is heard from: whether it is busy. Nothing when none does. */
  const running = () => {
    const e = entry();
    if (!e || stateWords(e).tone !== "ok") return "";
    const { working } = computerWorkCounts(workersOn(workers(), e), sessionWorkOf);
    return working ? `${working} running` : "";
  };

  // The computer in use says no load in its own `computers` view: it is read as its Resources page reads it, while
  // this page is in front. Kept with the computer it was read from, so a switch never shows another's figures.
  const own = signal<{ from: Daemon; telemetry: ResourceTelemetry } | null>(null);
  let poller: ResourcePoller | null = null;
  let polling: Daemon | null = null;
  effect(() => {
    const bound = daemon();
    const wanted = bound && entry()?.reach === "current" && connection() === "connected" && lifecycle() === "active" && onTop() ? bound : null;
    untracked(() => {
      if (wanted === polling) return;
      poller?.stop();
      polling = wanted;
      const held = own()?.from === wanted ? own()!.telemetry : null;
      poller = wanted ? new ResourcePoller(wanted, ({ telemetry }) => telemetry && own.set({ from: wanted, telemetry }), undefined, held) : null;
      poller?.start();
    });
  });
  cleanup(() => poller?.stop());
  const load = (): PeerLoad | undefined => {
    const e = entry();
    if (e?.reach !== "current") return e?.peer?.load;
    const read = own();
    return connection() === "connected" && read && read.from === daemon() && hasMachineReading(read.telemetry) ? loadOfReading(read.telemetry) : undefined;
  };
  /** A sample that is no longer now is said with its time. */
  const asOf = () => {
    const at = load()?.sampledAt;
    return at && clock().now - at > LOAD_FRESH_MS ? `As of ${when(at)}` : undefined;
  };
  // Its load, standing open, only what it said while online: nothing from before. No way to the Resources page here:
  // that has one home, its row on the cat's page (client/DESIGN.md, One home per destination).
  const resources = () => (
    <If when={load()}>{(l) => <Section testID="computer-detail-resources">
      <Row testID="computer-detail-resources-row" lead={tile("resources")} title="Resources" subtitle={asOf()} />
      <View class="px-3 pb-3"><StatGrid testID="computer-detail-load">
        <Each of={loadTiles(l())} key={(t) => t.label}>{(t) => <StatTile testID={`computer-detail-${t().label.toLowerCase()}`} label={t().label} value={t().value} detail={t().detail} share={t().share} />}</Each>
      </StatGrid></View>
    </Section>}</If>
  );
  /** How this app may use it: nothing to say for the computer in use, whose state line says it. */
  const refused = () => entry()?.peer?.lets === false;
  const reached = () => entry()?.reach === "via" || entry()?.reach === "both";
  const connects = () => {
    const e = entry();
    return Boolean(e) && (canSwitch(e!.reach) || (reached() && !refused()) || (e!.reach === "via" && !pairsHere()));
  };

  return (
    <Page display title={name()} testID="computer-detail">
      <View class="flex-row items-center gap-2 pb-2 pl-1">
        <View class="size-2 rounded-full" style={{ backgroundColor: color(entry() && stateWords(entry()!).tone === "ok" ? "ok" : "soft") }} />
        <Text testID="computer-detail-state" class="text-sub text-muted-foreground">{entry() ? [computerTwins()[props.computerKey], stateWords(entry()!).word, running()].filter(Boolean).join(" · ") : unheard() ? `Not known until ${current()?.name || "the computer in use"} answers` : "No longer listed"}</Text>
      </View>

      <If when={entry()} else={<If when={!unheard()}><Section><Row testID="computer-detail-gone" title="This computer is no longer paired or used from here" subtitle="It was removed, or the computer in use no longer reaches it." /></Section></If>}>{(e) => <>
        {/* What only the person can mend, first: it said no to the computer in use, or it no longer knows this app. */}
        <If when={e().reach === "none" || ((e().reach === "via" || e().reach === "both") && e().peer?.lets === false)}><Section testID="computer-detail-attention">
          <If when={e().reach === "none"}><Row testID="computer-detail-pair-again" lead={tile("alert-circle")} title="It no longer knows this app" chevron onPress={() => nav.push({ name: "pair" })} /></If>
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

        {/* Its load, then its agents; an agent that could not be updated stays above both. Only a computer paired
            with this app answers for its agents. */}
        <If when={e().server} else={resources()}>{(s) => <AgentVersions server={s()} up={e().reach === "current" ? connection() === "connected" : !otherState(s()).dim}>{resources()}</AgentVersions>}</If>

        <If when={connects()}><Section title="Connection" testID="computer-detail-use">
          <If when={canSwitch(e().reach)}><Row testID="computer-detail-paired" lead={tile("link")} title="Paired with this app"
            trailing={<RowButton testID="computer-detail-switch" label="Use" accessibilityLabel={`Use ${e().name}`} onPress={() => useComputer(e())} />} /></If>
          {/* What the computer in use can do with it (start Workers there, read its files), and what only pairing this
              app with it gives (use it directly: switch to it, its terminals, its screen). */}
          <If when={reached() && !refused()}><Row testID="computer-detail-via" lead={tile("git-network")} title={`Brain on ${current()?.name || "the computer in use"} can run Workers here`} /></If>
          {/* A browser's page cannot pair another computer: there its terminals and screen are in Mewla on it. One that
              took back its yes is paired from the row above that says so, not twice. */}
          <If when={e().reach === "via"}><If when={pairsHere()} else={<Row testID="computer-detail-direct" lead={tile("qr-code")} title={`Its terminals and screen: in Mewla on ${e().name}`} />}>
            <If when={!refused()}><Row testID="computer-detail-pair" lead={tile("qr-code")} title="Pair with this app" subtitle="To use it directly: its terminals and screen" chevron onPress={() => nav.push({ name: "pair" })} /></If>
          </If></If>
        </Section></If>

        <If when={e().server}>{(s) => <Section>
          <Row testID="computer-detail-settings" lead={tile("settings")} title="Name, address and rules" chevron onPress={() => nav.push({ name: "settings-computer", id: s().id })} />
        </Section>}</If>
      </>}</If>
      <View class="h-6" />
    </Page>
  );
}
