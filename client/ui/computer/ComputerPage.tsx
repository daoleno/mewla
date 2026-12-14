import { density } from "../kit/density";
import { announce, cleanup, effect, Image, lifecycle, platform, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { fixButtonKind, permissionName, type FixRow } from "../../core/computer/needsFixing";
import { guideLine, remoteGuideLine } from "../../core/mac/permissionGuide";
import { failureText } from "../../core/more/daemon";
import { setServerAutoConnect, type StoredServer } from "../../core/servers";
import { getOrCreateLocalDeviceIdentity } from "../../core/auth";
import { phonesAndBrowsers, type DeviceRow } from "../../core/mac/thisMac";
import { changeAgentUse, installDaemonUpdate, listPairedDevices } from "../../core/settings/computer";
import { computerProblemsMayChange } from "../../core/settings/computerModel";
import { connectionTone, fixRowLead, fixRowTone } from "../../core/computer/colour";
import { color } from "../kit/colors";
import { Icon, type IconName } from "../kit/Icon";
import { Notice, Page, PillButton, Row, RowButton, Section } from "../kit/kit";
import { stateTextColor, tile } from "../kit/RowTile";
import { followFriends, friendsEnabled, unread } from "../more/friends/state";
import { flowState } from "../more/extensions/plugins";
import type { MorePage, PageNav } from "../more/routes";
import type { Route } from "../shell/routes";
import { checks, currentPathMark, forgetConnectionIssue, probeComputers, removedNotice, statusWord, waitingWith } from "../more/settings/computers";
import { computersView, computerTwins, otherState, switchName, when } from "./computers";
import { unpairedPeers } from "../../core/computer/computers";
import { computerEntry, serverKey } from "../../core/computer/reach";
import { computerWorkRows } from "../../core/computer/computerWork";
import { openComputer, useComputer as useEntry, workersOn } from "./ComputerDetail";
import { sessionWorkOf } from "./sessionWorks";
import { pet } from "../pets/pets";
import { tray } from "../tray/state";
import { connection, current, resumeConnection, servers, shownConnection, switches, switchTo, transportPath, workers } from "../session";
import { sameComputerSince, settleOnComputer, type OnComputer } from "../../core/computer/onComputer";
import { checkAgain, openSettingsAfterRestart, restartAndFollow } from "./restartTries";
import { goHome, nav } from "../shell/nav";
import { wide } from "../shell/layout";
import { isMacApp, isThisMac, joinLocalDaemon, localProblem, thisMacChosen, thisMacName } from "../mac/local";
import { thisMacSays } from "../../core/mac/thisMac";
import { openMacSettings } from "../mac/MacSettings";
import { guidePermission, guidesHere, useGuideScope } from "../mac/permissionGuide";
import { openPairPhone } from "../mac/PairPhone";
import { appUpdateWaiting } from "../update/update";
import { computerAgentUse, computerOptionalUpdate, computerUpdate, fixRows, readComputer } from "./state";
import { offCount } from "../../core/permissions/items";
import { openPermissions } from "../permissions/jump";

export { catNeedsYou } from "./state";

/** The header block's connection line (SPEC §1.3: the computer page says the connection in its header). */
const WORDS = { connected: "Connected", connecting: "Connecting…", waiting: "Offline", idle: "Not connected" } as const;

/**
 * The rare places, each with its value (SPEC §11 Computer page row) where the phone already knows it: Extensions'
 * connected accounts once listed, Friends' unread. Screen, Stats and Resources would each need a request of their own.
 */
const RARE: { title: string; icon: IconName; route: MorePage | Route; lab?: boolean; value?: () => string | undefined }[] = [
  { title: "Calendar", icon: "calendar", route: { name: "calendar" }, value: () => (tray().todayCount > 0 ? String(tray().todayCount) : undefined) },
  { title: "Screen", icon: "desktop", route: { name: "screen" } },
  { title: "Extensions", icon: "plugins", route: { name: "extensions" }, value: () => (flowState().loaded && flowState().accounts.length ? String(flowState().accounts.length) : undefined) },
  { title: "Stats", icon: "stats", route: { name: "stats" } },
  { title: "Resources", icon: "resources", route: { name: "resources" } },
  { title: "Friends", icon: "people", route: { name: "friends" }, lab: true, value: () => (unread() > 0 ? `${unread()} new` : undefined) },
];

/** Friends is asked about once, the first time the computer page shows (not at every start). */
let followingFriends = false;

/** What a long press on the connection line revealed (how the phone reaches the computer), for a few seconds. */
const pathDetail = signal("");
let pathTimer: ReturnType<typeof setTimeout> | null = null;

function showPathDetail(detail: string): void {
  pathDetail.set(detail);
  announce(detail);
  if (pathTimer) clearTimeout(pathTimer);
  pathTimer = setTimeout(() => pathDetail.set(""), 4_000);
}

/** Another computer paired with this app: its row's Use switches to it (home says Connecting… until it is up). */
function useComputer(server: StoredServer): void {
  const entry = computerEntry(serverKey(server), { servers: servers(), currentId: current()?.id, view: computersView() });
  if (entry) useEntry(entry);
}

/** "2 working · 1 needs you": the Work Brain runs on a computer, as its row says it; empty when none runs. */
function workWords(key: string, reach: "current" | "other"): string {
  const rows = computerWorkRows(workersOn(workers(), { key, reach: reach === "current" ? "current" : "via" }), sessionWorkOf);
  return [rows.needs.length ? `${rows.needs.length} need${rows.needs.length === 1 ? "s" : ""} you` : "", rows.working.length ? `${rows.working.length} working` : ""].filter(Boolean).join(" · ");
}

/** "Connected · 18 ms" while the phone has measured the way there, else "Connected · LAN" (how it reaches it), else the word. */
function connectionTail(): string {
  if (connection() !== "connected") return "";
  const rtt = transportPath()?.rttMs;
  if (rtt !== null && rtt !== undefined && Number.isFinite(rtt) && rtt > 0) return `${Math.round(rtt)} ms`;
  return currentPathMark()?.label ?? "";
}

/** "This Mac · Mewla 0.5.0" for this Mac's own daemon while connected (DESIGN-MAC.md §2.4); else empty. */
function thisMacWords(): string {
  if (!isThisMac(current()) || shownConnection() !== "connected") return "";
  const version = computerUpdate()?.version;
  return version ? `This Mac · Mewla ${version}` : "This Mac";
}

/** This Mac's Phones and browsers, read when the page shows this Mac (empty elsewhere). */
function useThisMacDevices(): () => DeviceRow[] {
  const rows = signal<DeviceRow[]>([]);
  effect(() => {
    const server = current();
    if (!server || !isThisMac(server) || connection() !== "connected") return rows.set([]);
    void Promise.all([listPairedDevices(server), getOrCreateLocalDeviceIdentity()])
      .then(([devices, identity]) => untracked(current)?.id === server.id && rows.set(phonesAndBrowsers(devices, identity.deviceId, new Date())))
      .catch(() => {});
  });
  return rows;
}

/** One phone or browser paired with this Mac: its name, what it is, when it last reached this Mac. */
function DeviceLine(props: { row: DeviceRow }) {
  return (
    <Row testID={`device-${props.row.id}`} lead={tile(props.row.icon)} title={props.row.name} subtitle={props.row.detail || undefined} subtitleOneLine
      value={props.row.seen} accessibilityLabel={[props.row.name, props.row.detail, props.row.seen ? `last seen ${props.row.seen}` : ""].filter(Boolean).join(", ")} />
  );
}

/** Whether This Mac's Earlier devices are open, kept while the app runs. */
const earlier = signal(false);

/** The header block (SPEC §11 Computer page): the 72 pt cat beside the name at display 32/700, the connection line under it. */
function CatHeader(props: { nav: PageNav }) {
  const mark = () => currentPathMark();
  return (
    <View class="gap-1 pt-2">
      <View class="flex-row items-center gap-3">
        {/* The cat does not move here: its portrait, sitting (SPEC §5), not the nap the idle header shows. This Mac on
            the wide layout has none: the left pane's cat is the screen's (DESIGN-MAC.md §2.3). */}
        <If when={!(isThisMac(current()) && wide())}><Image testID="computer-cat" src={pet().art.portrait} accessibilityElementsHidden style={{ width: 72, height: 72 }} /></If>
        <View class="min-w-0 flex-1 gap-0.5">
          <Button testID="computer-details" accessibilityLabel={`${current()?.name ?? "This computer"}, details`} onPress={() => current() && props.nav.push({ name: "settings-computer", id: current()!.id })}
            class="self-stretch active:opacity-70">
            <Text role="header" class="text-display font-bold tracking-display line-clamp-1">{current()?.name || current()?.url || "Computer"}</Text>
          </Button>
          <View testID="computer-connection" class="flex-row items-center gap-2" onLongPress={mark() ? () => showPathDetail(mark()!.detail) : undefined}
            accessible accessibilityLabel={[WORDS[shownConnection()], connectionTail()].filter(Boolean).join(", ")}>
            {/* Connected is green; this computer offline is red with its word, since work stops (SPEC §10.4); else a soft ring. */}
            <If when={connectionTone(shownConnection()) === "off"} else={<View testID="computer-connection-dot" class="size-2 rounded-full" style={{ backgroundColor: color(connectionTone(shownConnection()) === "ok" ? "ok" : "seal") }} />}><View testID="computer-connection-dot" class="size-2 rounded-full border-2 border-muted-foreground" /></If>
            {/* One space each side of the dot: "Connected · LAN", the row's gap is only the status dot's. */}
            <View class="min-w-0 shrink flex-row">
              <Text class="text-sub" style={{ color: color(stateTextColor(connectionTone(shownConnection()))) }}>{thisMacWords() || WORDS[shownConnection()]}</Text>
              <If when={connectionTail() && !thisMacWords()}><Text testID="computer-path" class="min-w-0 shrink text-sub text-muted-foreground line-clamp-1">{` · ${connectionTail()}`}</Text></If>
            </View>
          </View>
        </View>
      </View>
      <If when={pathDetail()}><Text testID="computer-path-detail" class="text-sub text-muted-foreground">{pathDetail()}</Text></If>
    </View>
  );
}

/**
 * The cat's page (soft-final SPEC §3.6): this computer (its name opens its details, its
 * connection), what needs fixing there and its one fix, the other computers (one tap switches,
 * ⓘ opens details), Pair a computer, the rare places, then Settings.
 */
export function ComputerPage(props: {
  nav: PageNav;
  /** "Claude is not installed" › Switch: the Brain host sheet, which belongs to Brain's menu. */
  onSwitchExecutor: () => void;
}) {
  const busy = signal("");
  const notes = signal<Record<string, string>>({});
  // Mewla for Mac's window: Needs fixing reads like the page's other groups (w-mac), its title in ink and its button
  // the quiet one; the phone keeps its coloured state words (SPEC §10.4).
  const macGroups = density() === "window";
  // What a note is about, when it is about one permission (Allow's guide or its line): the row is one key ("screen") for
  // whichever permission the computer names, so the note shows only while the computer still names that one. An answer
  // that already names the next (the first given meanwhile) writes it after the row changed (REVIEW-3fe96a989).
  const about = signal<Record<string, string>>({});
  const note = (key: string, text: string, permission = "") => {
    notes.set({ ...notes(), [key]: text });
    about.set({ ...about(), [key]: permission });
  };
  const said = (row: FixRow) => {
    const text = notes()[row.key];
    const of = about()[row.key];
    return text && (!of || of === computerAgentUse()?.computer?.permission) ? text : "";
  };
  // Once the computer names another permission (the first given, the next missing), what was said under it was about
  // the first, and goes.
  let named: string | undefined;
  effect(() => {
    const permission = computerAgentUse()?.computer?.permission;
    untracked(() => {
      if (named !== undefined && permission !== named && notes().screen) note("screen", "");
      named = permission;
    });
  });
  // A row's button: on the Mac the row's own control (44 rows, as Privacy & access's Allow); the phone's pill elsewhere.
  // On a phone-width page a long word ("Open System Settings", "Restart Mewla") goes under the row's words, so the
  // permission's name and what it stops keep the row's width (integration: 390 px with a long computer name).
  // The row as it stands now (`row()`): a reading every 5 s gives the same row anew, kept in place by its key, so a
  // press that lands as one arrives acts on the row as it is then, never on a button already replaced (REVIEW-3fe96a989:
  // the press went to a button the reading had just rebuilt, and nothing was asked).
  // Its identity: the computer, the row, and for the permission row the permission it names. The same while only a
  // reading or a Brain snapshot came (the row and its button stay); another computer or permission is a row anew.
  const rowKey = (row: FixRow) => `${untracked(current)?.id ?? ""}|${row.key}${row.key === "screen" ? `|${untracked(computerAgentUse)?.computer?.permission ?? ""}` : ""}`;
  const under = (row: FixRow) => !macGroups && !wide() && (row.button?.length ?? 0) > 6;
  const button = (row: () => FixRow) => (
    <If when={macGroups} else={<PillButton testID={`fix-${row().key}-button`} title={row().button!} small kind={row().key === "update-optional" ? "ghost" : fixButtonKind(fixRows())}
      busy={busy() === row().key} disabled={Boolean(busy())} onPress={() => fix(row())} />}>
      <RowButton testID={`fix-${row().key}-button`} label={row().button!} busy={busy() === row().key} disabled={Boolean(busy())} onPress={() => fix(row())} />
    </If>
  );

  if (!followingFriends) {
    followingFriends = true;
    followFriends();
  }

  // Each computer is asked again whenever this page is shown again: back from a page above it,
  // the app back in front, or a computer added or removed.
  const depth = untracked(() => {
    const routes = props.nav.routes?.() ?? [];
    const at = routes.findIndex((route) => route.name === "computer");
    return at >= 0 ? at + 1 : routes.length;
  });
  let shownAs = "";
  effect(() => {
    const top = (props.nav.routes?.().length ?? depth) === depth;
    const key = `${top && lifecycle() === "active"}|${servers().map((s) => `${s.id}@${s.url}`).join(",")}`;
    untracked(() => {
      if (key === shownAs) return;
      shownAs = key;
      if (!key.startsWith("true|")) return;
      void probeComputers();
      if (connection() === "connected") readComputer();
    });
  });

  // While what it shows can change (an update installing, a fix under way), read again.
  let timer: ReturnType<typeof setInterval> | null = null;
  effect(() => {
    if (timer) clearInterval(timer);
    timer = null;
    const changing = connection() === "connected" && (computerUpdate()?.updating || computerProblemsMayChange(computerAgentUse()));
    if (changing) timer = setInterval(readComputer, computerUpdate()?.updating ? 3_000 : 5_000);
  });
  cleanup(() => timer && clearInterval(timer));
  // Guides started here: once the page is gone, what they answer late changes nothing.
  const guides = useGuideScope();

  // The computer a press was for, as it stands now (a switch away and back counts: core/computer/onComputer).
  const here = (): OnComputer | null => {
    const server = untracked(current);
    return server ? { id: server.id, switches: untracked(switches) } : null;
  };
  /** A row's fix: `work` asks the computer; its answer is applied, or its failure said under the row, only if this is
   * still that computer with no switch since: never written to what another computer shows. */
  async function act<T>(key: string, work: () => Promise<T>, apply: (value: T) => void): Promise<void> {
    const at = here();
    if (busy() || !at) return;
    busy.set(key);
    note(key, "");
    try {
      await settleOnComputer(at, here, work, apply, (error) => note(key, failureText(error, "That didn't finish")));
    } finally {
      busy.set("");
    }
  }

  function fix(row: FixRow): void {
    const server = current();
    const action = row.action;
    if (!server || !action) return;
    switch (action.kind) {
      case "retry":
        void setServerAutoConnect(server.id, true);
        forgetConnectionIssue();
        return resumeConnection();
      case "pair":
        return nav.push({ name: "pair" });
      case "switch_executor":
        return props.onSwitchExecutor();
      case "update":
        return void act(row.key, () => installDaemonUpdate(server), (next) => computerUpdate.set({ ...next, updating: true }));
      case "restart_mewla": {
        // The person's press, as Privacy & access's Restart Mewla: the computer restarts in place, Sessions keep running.
        // Followed to what it did (the button waits meanwhile): the daemon's answer is from before it restarts, so only
        // readings after it, of this computer and permission, say whether it counts now (REVIEW-919a184d9).
        const permission = untracked(computerAgentUse)?.computer?.permission ?? "screen_recording";
        const name = permissionName(permission);
        const at = here();
        const still = () => !!at && sameComputerSince(at, here()) && guides.alive !== false;
        return void act(row.key, () => {
          note(row.key, "Restarting Mewla…");
          return restartAndFollow(server, permission, still, () => still() && note(row.key, `Mewla is back. Reading ${name}…`));
        }, (result) => {
          // Joined to another permission's restart (stale while still here): the row reads again.
          if (result.end === "stale") return void (note(row.key, ""), readComputer());
          if (result.status) computerAgentUse.set(result.status);
          else readComputer();
          // Waiting still, unconfirmed, away or failed: the row itself says it and offers the next step (restartTry).
          note(row.key, result.end === "changed" && result.back ? `Mewla restarted, and macOS doesn't count ${name} for it.` : "");
          if (result.end === "in_effect") announce(`${name} in effect`);
        });
      }
      case "restart_settings": {
        // Still waiting after a restart: System Settings on that permission's list, opened by the computer's daemon,
        // this Mac's too (macOS lists Mewla on there already: the host's guide has no step to show).
        const at = here();
        return void act(row.key, () => openSettingsAfterRestart(server, action.permission, () => !!at && sameComputerSince(at, here())), (next) => computerAgentUse.set(next));
      }
      case "recheck_restart": {
        // One reading of this computer: what the restart left follows it (core afterCheck).
        const permission = untracked(computerAgentUse)?.computer?.permission ?? "screen_recording";
        const at = here();
        return void act(row.key, () => checkAgain(server, permission, () => !!at && sameComputerSince(at, here())), (next) => computerAgentUse.set(next));
      }
      case "agent_use": {
        // A permission on this Mac: the host's guide (macOS's own request first, else System Settings with the panel),
        // never a bare System Settings. The row says what is left until the daemon reads the grant given.
        const permission = untracked(computerAgentUse)?.computer?.permission;
        if (action.fix === "open_settings" && guidesHere(server, permission)) {
          return void act(row.key, () => guidePermission(server, permission, {
            scope: guides,
            onLine: (line) => note(row.key, line, permission),
            // In effect (the daemon's reading, never a restart pending): only then "allowed".
            onGiven: () => {
              note(row.key, "");
              announce(`${permissionName(permission)} allowed`);
              readComputer();
            },
          }), (guided) => {
            if (!guided.current) return;
            computerAgentUse.set(guided.status);
            // macOS already counts it for Mewla (no step in System Settings) while this Mewla still waits: the whole app,
            // quit and opened again, is what is left.
            const waits = guided.status.computer?.permissions?.some((grant) => grant.id === permission && grant.state === "restart");
            note(row.key, guideLine(guided.answer, permission) || (waits ? "macOS counts it already. Quit Mewla and open it again." : ""), permission);
          });
        }
        // Allow on another computer: its daemon opens the list of the permission pressed for, named (never the status's
        // own at the time it reads, which may be the next one once the first was given meanwhile).
        const change = action.fix === "open_settings" && permission ? { fix: "open_settings" as const, permission } : { fix: action.fix };
        return void act(row.key, () => changeAgentUse(server, change), (next) => {
          computerAgentUse.set(next);
          const where = server.name || "the computer";
          // A Mac with Accessibility adds it itself: the row says so.
          if (action.fix === "install_extension" && next.browser.state === "no_extension") note(row.key, `Load the Mewla folder in Chrome on ${where}: Developer mode, then Load unpacked.`);
          if (action.fix === "open_settings") note(row.key, remoteGuideLine(server.name ? switchName(server) : where), permission);
        });
      }
    }
  }

  const others = () => servers().filter((s) => s.id !== current()?.id);
  const devices = useThisMacDevices();
  const optional = computerOptionalUpdate;
  const updateRow = (): FixRow | null => (optional() ? { key: "update-optional", title: `Update available · ${optional()}`, button: "Update", action: { kind: "update" }, blocking: false } : null);

  return (
    // The header block is the page's own title: the name joins Back in the capsule once it has scrolled away.
    <Page title={current()?.name || current()?.url || "Computer"} display hero={<CatHeader nav={props.nav} />} testID="computer-page">
      <If when={removedNotice()}><Notice testID="removed-notice" tone="failed" title={removedNotice()!.title} detail={removedNotice()!.detail} action="OK" onAction={() => removedNotice.set(null)} /></If>

      <If when={fixRows().length || updateRow()}><Section title="Needs fixing" testID="needs-fixing">
          <Each of={[...fixRows(), ...(updateRow() ? [updateRow()!] : [])]} key={rowKey}>{(row: () => FixRow) => (
            <View>
              <Row
                testID={`fix-${row().key}`}
                lead={fixRowLead(row())}
                title={row().title}
                subtitle={row().detail}
                titleTone={macGroups ? undefined : fixRowTone(row())}
                trailing={<If when={row().button && row().action && !under(row())}>{button(row)}</If>}
                below={<If when={row().button && row().action && under(row())}><View class="mt-2 flex-row">{button(row)}</View></If>}
              />
              <If when={said(row()) || row().note}><View class="px-4 pb-3"><Text testID={`fix-${row().key}-note`} class="text-sub text-muted-foreground" android={{ accessibilityLiveRegion: "polite" }}>{said(row()) || row().note}</Text></View></If>
            </View>
          )}</Each>
        </Section></If>

      {/* This Mac (DESIGN-MAC.md §2.4): what connects to it (phones and browsers), with Pair a phone first; the
          computers it can use are their own group below. Old ones fold under Earlier, never hidden or removed. */}
      <If when={isThisMac(current())}><Section title="Phones and browsers on this Mac" testID="this-mac-devices">
          <Row testID="pair-phone-row" lead={tile("qr-code")} title="Pair a phone or browser" chevron onPress={openPairPhone} />
          <Each of={devices().filter((row) => row.recent)} key={(row) => row.id}>{(row) => <DeviceLine row={row()} />}</Each>
          <If when={devices().some((row) => !row.recent)}>
            <Row testID="devices-earlier" title={`Earlier · ${devices().filter((row) => !row.recent).length}`} expanded={earlier()}
              trailing={<Text class="text-sub text-muted-foreground">{earlier() ? "Hide" : "Show"}</Text>} onPress={() => earlier.set(!earlier())} />
            <If when={earlier()}><Each of={devices().filter((row) => !row.recent)} key={(row) => row.id}>{(row) => <DeviceLine row={row()} />}</Each></If>
          </If>
        </Section></If>

      {/* Every computer is one row that opens its own page (ComputerDetail), however this app reaches it; one paired
          with this app has Use beside it, the one-tap switch. Opening a page never switches. */}
      <Section title={isThisMac(current()) ? "Computers this Mac can use" : "Computers"} testID="computers">
        <If when={current() && !isThisMac(current())}><Row
            testID={`computer-${current()!.id}`}
            lead={tile("desktop")}
            title={current()!.name || current()!.url}
            subtitle={[computerTwins()[serverKey(current()!)], statusWord(current()!), workWords(serverKey(current()!), "current")].filter(Boolean).join(" · ")}
            subtitleOneLine
            accessibilityLabel={[current()!.name || current()!.url, "in use", statusWord(current()!)].filter(Boolean).join(", ")}
            accessibilityHint="Opens its page"
            chevron
            onPress={() => openComputer(serverKey(current()!))}
          /></If>
        {/* Mewla for Mac: This Mac is always a row, also before its entry exists, in its own words (owner 11-23). */}
        <If when={isMacApp() && !isThisMac(current()) && !servers().some(isThisMac)}><Row
            testID="computer-this-mac"
            lead={tile("desktop")}
            title={thisMacName()}
            subtitle={thisMacSays({ problem: localProblem(), state: { entry: "none" }, words: "" })}
            onPress={() => {
              thisMacChosen.set(true);
              void joinLocalDaemon();
            }}
          /></If>
        {others().map((server) => {
          const own = () => {
            const base = otherState(server);
            // Paired with this phone, not yet working with the current computer: the person's yes is missing.
            const now = current();
            return now && waitingWith(now).some((other) => other.id === server.id) ? { ...base, word: "Paired · waiting for your yes" } : base;
          };
          const state = () => (isThisMac(server) ? { ...own(), word: thisMacSays({ problem: localProblem(), state: { entry: "other", check: checks()[server.id]?.state }, words: own().word }) } : own());
          const unpaired = () => checks()[server.id]?.state === "unpaired";
          const words = () => [computerTwins()[serverKey(server)], state().word, workWords(serverKey(server), "other")].filter(Boolean).join(" · ");
          // Offline or not answering, it still opens its page: its words say so, the row is not dimmed like a disabled one.
          return (
            <View>
              <Row
                testID={`computer-${server.id}`}
                lead={tile("desktop")}
                title={server.name || server.url}
                subtitle={words() || undefined}
                accessibilityLabel={[server.name || server.url, words()].filter(Boolean).join(", ")}
                accessibilityHint="Opens its page"
                onPress={() => openComputer(serverKey(server))}
                chevron
                trailing={
                  <View class="flex-row items-center gap-2">
                    <If when={state().needsYou}><View testID={`computer-${server.id}-dot`} class="size-2.5 rounded-full bg-seal" /></If>
                    <If when={!unpaired()}><RowButton testID={`computer-${server.id}-use`} label="Use" accessibilityLabel={`Use ${server.name || "this computer"}`} onPress={() => useComputer(server)} /></If>
                  </View>
                }
              />
            </View>
          );
        })}
        {/* The computers the current one uses that this app is not paired with: the same row, its page seen from here. */}
        <Each of={unpairedPeers(computersView(), servers())} key={(peer) => peer.daemonId!}>{(peer) => {
          const via = () => `Through ${current()?.name || "this computer"}`;
          const word = () => [peer().online ? "Online" : peer().lastSeen ? `Offline · last seen ${when(peer().lastSeen!)}` : "Offline", workWords(peer().daemonId!, "other")].filter(Boolean).join(" · ");
          const line = () => [computerTwins()[peer().daemonId!], via(), word()].filter(Boolean).join(" · ");
          return (
            <View>
              <Row testID={`peer-${peer().daemonId}`} lead={tile("desktop")} title={peer().name} subtitle={line()} chevron
                accessibilityLabel={[peer().name, line()].join(", ")} accessibilityHint="Opens its page" onPress={() => openComputer(peer().daemonId!)} />
            </View>
          );
        }}</Each>
        <Row testID="pair-another" lead={tile("add")} title="Pair a computer" chevron onPress={() => nav.push({ name: "pair" })} />
      </Section>

      <Section>
        {/* Friends is a phone Lab: v0.3.1's web app had none. */}
        {RARE.filter((place) => !place.lab || (platform.os !== "web" && friendsEnabled())).map((place) => (
          <Row testID={`computer-${place.route.name}`} lead={tile(place.icon)} title={place.title} value={place.value?.()} chevron onPress={() => nav.push(place.route as Route)} />
        ))}
      </Section>

      <Section>
        {/* Every permission of this computer, in one place (Settings › Permissions): how many are off. */}
        <Row testID="computer-permissions" lead={tile("shield-check")} title="Permissions" value={offCount(computerAgentUse())} chevron onPress={() => openPermissions()} />
        {/* This app's update waits there: the same ink dot as the cat's, until it is installed. */}
        <Row testID="computer-settings" lead={tile("settings")} title="Settings" accessibilityLabel={appUpdateWaiting() ? "Settings, Update available" : "Settings"} chevron onPress={() => (isMacApp() ? openMacSettings() : props.nav.push({ name: "settings" }))}
          trailing={<If when={appUpdateWaiting()}><View testID="computer-settings-update" class="size-2.5 rounded-full bg-primary" /></If>} />
      </Section>
      <View class="h-6" />
    </Page>
  );
}
