import { cleanup, computed, effect, keymap, lifecycle, Scroll, signal, Text, untracked, View, type Signal } from "nsh";
import { Button } from "nsh/base";
import { Window } from "nsh/desktop";
import { getAgentUse, changeAgentUse, getWatch, setWatch, type AgentUseStatus, type WatchSwitch } from "../../core/settings/computer";
import { chromeAccess, chromeBusy, type ChromeAccess } from "../../core/settings/computerModel";
import { grantOf, grantRow, restartWords, type ComputerGrant, type GrantRow } from "../../core/settings/macGrants";
import { guidePermission, useGuideScope, type GuideScope } from "./permissionGuide";
import { GuideTurns, guideLine } from "../../core/mac/permissionGuide";
import { failureText } from "../../core/more/daemon";
import { restartTryWords, type RestartTry } from "../../core/computer/restartFollow";
import { permissionName } from "../../core/computer/needsFixing";
import { checkAgain, openSettingsAfterRestart, restartAndFollow, restarting, triedFor } from "../computer/restartTries";
import { BrainHostPanel } from "../brain/BrainHostSheet";
import { Icon, type IconName } from "../kit/Icon";
import { Row, RowButton, Section, SwitchRow } from "../kit/kit";
import { StateLine } from "../kit/RowTile";
import { Segmented } from "../kit/Segmented";
import manifest from "../nsh.json";
import { appUpdateRow } from "../../core/update/appUpdate";
import { appUpdateOwner } from "../update/update";
import { appearance, chooseAppearance, type Appearance } from "../more/settings/Settings";
import type { MorePage } from "../more/routes";
import { FriendsSections } from "../more/friends/FriendsSettings";
import { pet } from "../pets/pets";
import { connection, current, switches } from "../session";
import { runDesktopCommand } from "../shell/desktop/Overlays";
import { pageNav } from "../shell/nav";
import { atLogin, readStartAtLogin, setStartAtLogin } from "./login";
import { ShortcutRecorder } from "./QuickChatShortcut";
import { daemonPairing, isThisMac, MAC_TITLE_BAR, setMacLAN, showMainWindow, type DaemonPairing } from "./local";
import { MaterialTint } from "./materials";
import { quickScreen, readQuickScreenState, setQuickScreen } from "./glance";

/**
 * Settings (⌘,; DESIGN-MAC.md §2.5, `m-settings`, `m-access`): a window of its own, 720 × 560, with a 190 sidebar in
 * the sidebar material (rows 28 tall at 13, 17 icons) and a page per decision. Paired devices live on This Mac.
 */
export const MAC_SETTINGS = "mewla-settings";
const SIZE = { width: 720, height: 560 };
const SIDEBAR = 190;

export type MacSettingsPage = "general" | "connections" | "agents" | "access" | "labs" | "pet";
const PAGES: ReadonlyArray<{ key: MacSettingsPage; label: string; icon: IconName }> = [
  { key: "general", label: "General", icon: "settings" },
  { key: "connections", label: "Connections", icon: "link" },
  { key: "agents", label: "Agents", icon: "brain" },
  { key: "access", label: "Privacy & access", icon: "shield-check" },
  { key: "labs", label: "Labs", icon: "flask" },
  { key: "pet", label: "Pet", icon: "paw" },
];

export const macSettingsPage = signal<MacSettingsPage>("general");

/** The perch's shortcut as the system gave it (mac.ts registers it), or null while another app holds it. */
export const macShortcut = signal<string | null>(null);

/** Settings… (the cat's menu, the Mewla menu, ⌘,, This Mac's Settings row): the window, in front. */
export function openMacSettings(page?: MacSettingsPage): void {
  if (page) macSettingsPage.set(page);
  Window.open(MacSettings, {
    id: MAC_SETTINGS,
    kind: "normal",
    title: "Settings",
    defaultSize: SIZE,
    // Centred on the screen, as m-settings draws it (not at the main window's corner).
    defaultPosition: "center",
    minSize: SIZE,
    resizable: false,
    maximizable: false,
    titleBar: MAC_TITLE_BAR,
    transparent: true,
  }).focus();
}

/** A page that lives in the window's own stack (the model providers, the pet): the window shows it there. */
function openInWindow(route: MorePage): void {
  showMainWindow();
  runDesktopCommand({ kind: "go", key: "settings" });
  pageNav.push(route);
}

function SidebarRow(props: { page: (typeof PAGES)[number] }) {
  const chosen = () => macSettingsPage() === props.page.key;
  return (
    <Button testID={`mac-settings-${props.page.key}`} role="tab" accessibilityLabel={props.page.label} selected={chosen()} onPress={() => macSettingsPage.set(props.page.key)}
      class={`flex-row items-center gap-2 rounded-md px-2 ${chosen() ? "bg-accent" : "hover:bg-accent"}`} style={{ height: 28 }}>
      <Icon name={props.page.icon} size={17} tone={chosen() ? undefined : "soft"} />
      <Text class={chosen() ? "text-mac-row font-semibold" : "text-mac-row"}>{props.page.label}</Text>
    </Button>
  );
}

function Heading(props: { title: string }) {
  return <Text role="header" class="text-body font-bold" style={{ marginBottom: 4 }}>{props.title}</Text>;
}

function General(props: { shortcut: () => string | null }) {
  readStartAtLogin();
  // A click on the key cap records a new one (§2.5).
  const recording = signal(false);
  return (
    <View>
      <Heading title="General" />
      <Section>
        <SwitchRow testID="mac-settings-login" title="Start at login" checked={atLogin()} onChange={(on) => void setStartAtLogin(on)} />
        <Row title="Quick chat" accessibilityLabel={props.shortcut() ? `Quick chat, ${keymap.label(props.shortcut()!)}` : "Quick chat, held by another app"}
          trailing={<ShortcutRecorder compact testID="mac-settings-shortcut" recording={recording} onRecording={(on) => recording.set(on)} />} />
      </Section>
      <Section>
        <Row title="Appearance" trailing={<View style={{ width: 230 }}><Segmented<Appearance> testID="mac-settings-appearance" accessibilityLabel="Appearance"
          options={[{ key: "system", label: "System" }, { key: "light", label: "Light" }, { key: "dark", label: "Dark" }]} value={appearance()} onChange={chooseAppearance} /></View>} />
      </Section>
      <Section>
        <MacVersionRow />
      </Section>
    </View>
  );
}

/** "Mewla X", with this app's update beside it while one waits (§2.5): Update to Y, its progress, or Try again. */
function MacVersionRow() {
  const model = () => appUpdateRow(appUpdateOwner().state());
  const action = () => {
    const row = model();
    return row?.action === "Update" ? `Update to ${row.subtitle?.replace(/^v/, "")}` : row?.action === "Retry" && row.title === "Update failed" ? "Try again" : null;
  };
  return (
    <Row testID="mac-settings-version" title={`Mewla ${manifest.version}`}
      value={model()?.progress !== undefined ? model()!.value : undefined}
      trailing={<If when={action()}>{(label) => <RowButton testID="mac-settings-update" label={label()} onPress={() => appUpdateOwner().press()} />}</If>} />
  );
}

function Connections() {
  const pairing = signal<DaemonPairing | null>(null);
  const changing = signal(false);
  const error = signal("");
  const turnOffLAN = async () => {
    if (changing()) return;
    changing.set(true);
    error.set("");
    try {
      await setMacLAN(false);
      pairing.set(await daemonPairing());
    } catch (cause) {
      error.set(cause instanceof Error ? cause.message : String(cause));
    } finally {
      changing.set(false);
    }
  };
  effect(() => {
    if (connection() !== "connected" || !isThisMac(current())) return;
    untracked(() => {
      void daemonPairing().then((next) => pairing.set(next)).catch(() => pairing.set(null));
    });
  });
  const host = (address?: string) => (address ? address.replace(/^[a-z]+:\/\//, "").replace(/\/$/, "") : "");
  return (
    <View>
      <Heading title="Connections" />
      <ThisMacOnly />
      <If when={isThisMac(current())}><>
      <Section title="Phones reach this Mac">
        <Row testID="mac-settings-remote" title="Anywhere" value={host(pairing()?.phone_address) || "Off"} />
        <Row testID="mac-settings-wifi" title="This Wi‑Fi" value={host(pairing()?.wifi_address) || "Not on Wi‑Fi"} />
        <If when={pairing()?.mac_lan}>
          <Row title="Trusted LAN access" trailing={<RowButton testID="mac-lan-off" label={changing() ? "Turning off…" : "Turn off LAN"} onPress={() => void turnOffLAN()} />} />
        </If>
        <If when={error()}>{(message) => <Text class="text-sub">{message()}</Text>}</If>
      </Section>
      </></If>
    </View>
  );
}

/** Another computer is the current one: these pages are this Mac's, so they say whose they are not. */
function ThisMacOnly() {
  return (
    <If when={current() && !isThisMac(current())}>
      <Text testID="mac-settings-other" class="text-sub text-muted-foreground" style={{ marginTop: 8 }}>{`${current()!.name} is in use, not this Mac.`}</Text>
    </If>
  );
}

function Agents() {
  return (
    <View>
      <Heading title="Agents" />
      <Section title="Brain's host" label={<View class="mb-2 mt-6 px-4"><Text class="text-caption font-semibold text-muted-foreground">Brain's host</Text></View>}>
        <View class="-mx-4"><BrainHostPanel onClose={() => {}} /></View>
      </Section>
      <Section>
        <Row testID="mac-settings-providers" title="Model providers" chevron onPress={() => openInWindow({ name: "settings-providers" })} />
      </Section>
    </View>
  );
}

/**
 * One of macOS's grants as the daemon reads it afresh (the same state the card in Brain's thread follows; no second
 * toggle): Allowed; Allow, which opens its list in System Settings with the panel to drag Mewla in (whether Mewla's row
 * is off or gone); or, given but not yet in effect, Restart Mewla, which Mewla also does by itself once quiet.
 */
/** What a grant's Allow left to do (the guide's line), or why it failed, under its row until the grant counts. */
type GrantNote = { text: string; failed: boolean } | null;

function Grant(props: {
  title: string; row: GrantRow | null; grant?: ComputerGrant; note?: GrantNote; testID: string;
  /** What the person's Restart Mewla left (restartTries), while the grant still waits. */
  tried?: RestartTry | null; restarting?: boolean;
  onAllow: () => void; onRestart: () => void; onCheck: () => void; onSettings: () => void;
}) {
  // After a Restart Mewla that did not put it in effect: what it did, and the step left (REVIEW-919a184d9), never the
  // same press again but after a failed request.
  const after = () => (props.row === "restart" && props.tried ? restartTryWords(props.tried, { thisMac: true, name: "This Mac", permission: permissionName(props.grant?.id) }) : null);
  // Waiting for Mewla to start again: why, in the computer page's words (given, or an update), unless the guide says more.
  const note = (): GrantNote => {
    if (props.row === "allowed") return null;
    // A note with no words (the guide with nothing left to say) leaves the row's own.
    if (props.note?.text) return props.note;
    if (after()) return { text: after()!.line, failed: props.tried?.end === "failed" };
    return props.row === "restart" ? { text: restartWords(props.grant), failed: false } : null;
  };
  const next = () => {
    const step = after()?.next;
    return step === "settings" ? props.onSettings() : step === "check" ? props.onCheck() : props.onRestart();
  };
  return (
    <Row testID={props.testID} title={props.title} subtitle={note()?.text || undefined} subtitleTone={note()?.failed ? "error" : undefined}
      trailing={<>
        <If when={props.row === "allowed"}><StateLine testID={`${props.testID}-state`} tone="ok" label="Allowed" /></If>
        <If when={props.row === "allow"}><RowButton testID={`${props.testID}-allow`} label="Allow" accessibilityLabel={`Allow ${props.title}`} onPress={props.onAllow} /></If>
        <If when={props.row === "restart"}><RowButton testID={`${props.testID}-restart`} label={after()?.button ?? "Restart Mewla"}
          accessibilityLabel={after() ? `${after()!.button}: ${props.title}` : `Restart Mewla to apply ${props.title}`} busy={props.restarting} onPress={next} /></If>
      </>} />
  );
}

/** Chrome: the extension on, the one button that fixes it, or the plain state (see chromeAccess); a failed try's
 * reason under it. */
function ChromeRow(props: { access: ChromeAccess | null; fix: () => void }) {
  const reason = () => {
    const access = props.access;
    return access?.kind === "action" ? access.reason : undefined;
  };
  return (
    <Row testID="mac-access-chrome" title="Chrome" subtitle={reason()} subtitleTone="error"
      trailing={<If when={props.access}>{(access) =>
        <If when={access().kind === "action"} else={<StateLine testID="mac-access-chrome-state" tone={access().kind === "on" ? "ok" : "off"} label={access().label} />}>
          <RowButton testID="mac-access-chrome-fix" label={access().label} accessibilityLabel={`${access().label} for Chrome`} onPress={props.fix} />
        </If>}
      </If>} />
  );
}

/** Each Allow's turn: a press again before the last one answered wins; the earlier answer, late, is dropped, as is one
 * from before a switch to another computer or from a page that is gone. */
const allows = new GuideTurns();

/** A grant's Allow: the guide, its line under the row, and the row read again once the daemon counts the grant. */
function allowWithGuide(
  id: "screen_recording" | "accessibility",
  agentUse: Signal<AgentUseStatus | null>,
  notes: Signal<Record<string, GrantNote>>,
  scope: GuideScope,
): void {
  const server = untracked(current);
  if (!server) return;
  const turn = allows.start(server.id);
  // This page's press, on this computer, with no switch since (away and back included).
  const switchedAt = untracked(switches);
  const live = () => scope.alive && allows.current(turn, untracked(current)?.id) && untracked(switches) === switchedAt;
  const set = (note: GrantNote) => live() && notes.set({ ...untracked(notes), [id]: note });
  set(null);
  void guidePermission(server, id, {
    scope,
    onLine: (text) => set({ text, failed: false }),
    onGiven: (status) => {
      if (!live()) return;
      agentUse.set(status);
      set(null);
    },
  }).then((guided) => {
    if (!guided.current || !live()) return;
    agentUse.set(guided.status);
    set({ text: guideLine(guided.answer, id), failed: false });
  }).catch((error) => set({ text: failureText(error, "System Settings didn't open. Try again."), failed: true }));
}

/** A grant's Restart Mewla, followed to what it did (restartTries): the button waits meanwhile; what it left, the row says. */
function restartWithFollow(
  id: "screen_recording" | "accessibility",
  agentUse: Signal<AgentUseStatus | null>,
  notes: Signal<Record<string, GrantNote>>,
  scope: GuideScope,
): void {
  const server = untracked(current);
  if (!server || untracked(restarting).includes(server.id)) return;
  const switchedAt = untracked(switches);
  const live = () => scope.alive && untracked(current)?.id === server.id && untracked(switches) === switchedAt;
  const set = (note: GrantNote) => live() && notes.set({ ...untracked(notes), [id]: note });
  const name = permissionName(id);
  set({ text: "Restarting Mewla…", failed: false });
  void restartAndFollow(server, id, live, () => set({ text: `Mewla is back. Reading ${name}…`, failed: false })).then((result) => {
    if (!live()) return;
    // Joined to another permission's restart (stale while here): the rows read again.
    if (result.end === "stale" || !result.status) {
      set(null);
      return void getAgentUse(server).then((next) => live() && agentUse.set(next)).catch(() => {});
    }
    agentUse.set(result.status);
    set(result.end === "changed" && result.back ? { text: `Mewla restarted, and macOS doesn't count ${name} for it.`, failed: false } : null);
  });
}

/** A grant still waiting after a Restart Mewla: System Settings on its list, opened by this Mac's daemon (macOS lists
 * Mewla on there already: the host's guide has no step to show); the row then offers one restart more. */
function settingsAfterRestart(
  id: "screen_recording" | "accessibility",
  agentUse: Signal<AgentUseStatus | null>,
  notes: Signal<Record<string, GrantNote>>,
  scope: GuideScope,
): void {
  const server = untracked(current);
  if (!server) return;
  const switchedAt = untracked(switches);
  const live = () => scope.alive && untracked(current)?.id === server.id && untracked(switches) === switchedAt;
  const set = (note: GrantNote) => live() && notes.set({ ...untracked(notes), [id]: note });
  set(null);
  void openSettingsAfterRestart(server, id, live).then((next) => live() && agentUse.set(next)).catch((error) => set({ text: failureText(error, "System Settings didn't open. Try again."), failed: true }));
}

/** A grant's Check again after a Restart Mewla: one reading; the row follows it. */
function checkWithFollow(
  id: "screen_recording" | "accessibility",
  agentUse: Signal<AgentUseStatus | null>,
  notes: Signal<Record<string, GrantNote>>,
  scope: GuideScope,
): void {
  const server = untracked(current);
  if (!server) return;
  const switchedAt = untracked(switches);
  const live = () => scope.alive && untracked(current)?.id === server.id && untracked(switches) === switchedAt;
  const set = (note: GrantNote) => live() && notes.set({ ...untracked(notes), [id]: note });
  set(null);
  void checkAgain(server, id, live).then((next) => live() && agentUse.set(next)).catch((error) => set({ text: failureText(error, "This Mac didn't answer. Check again."), failed: true }));
}

function Access() {
  const agentUse = signal<AgentUseStatus | null>(null);
  // Watch's switch; null hides the group (a daemon without /watch, or no Watch on this Mac).
  const watch = signal<WatchSwitch | null>(null);
  const readWatch = () => {
    const server = untracked(current);
    if (server && isThisMac(server)) void getWatch(server).then((status) => watch.set(status)).catch(() => watch.set(null));
  };
  effect(() => {
    if (connection() === "connected" && isThisMac(current())) untracked(readWatch);
  });
  const turnWatch = (on: boolean) => {
    const server = untracked(current);
    if (!server) return;
    watch.set({ enabled: on });
    void setWatch(server, on).then((status) => watch.set(status)).catch((error) => {
      console.warn("watch:", error);
      readWatch();
    });
  };
  const read = () => {
    const server = untracked(current);
    if (!server || !isThisMac(server)) return;
    void getAgentUse(server).then((status) => agentUse.set(status)).catch(() => agentUse.set(null));
  };
  // macOS gives no event for a grant: read again every 3 s while the page is open, and as Mewla comes back to the front
  // (from System Settings), so a row follows what macOS holds now, never a kept answer. While Mewla adds its extension
  // it drives Chrome in front of this window: read every second whatever is in front, so the row shows the moment it
  // is done, or why it did not finish (the owner's Mac, 11-26: "Getting ready…" for a minute after either).
  const busy = computed(() => chromeBusy(agentUse()));
  // Opened while another app is in front (the owner's Mac, 11-27: blank rows until Mewla came forward): one read now.
  effect(() => {
    if (connection() === "connected" && isThisMac(current())) untracked(read);
  });
  effect(() => {
    if (connection() !== "connected" || !isThisMac(current())) return;
    const following = busy();
    if (lifecycle() !== "active" && !following) return;
    untracked(read);
    const timer = setInterval(read, following ? 1_000 : 3_000);
    cleanup(() => clearInterval(timer));
  });
  const row = (id: string) => grantRow(grantOf(agentUse()?.computer?.permissions, id)?.state);
  const grant = (id: string) => grantOf(agentUse()?.computer?.permissions, id);
  const notes = signal<Record<string, GrantNote>>({});
  // The host's guide (macOS's own request first, else System Settings with the panel); the daemon follows the grant
  // and applies it itself. The row says what is left, or why it failed (Allow stays, to try again).
  const guides = useGuideScope();
  const allow = (id: "screen_recording" | "accessibility") => allowWithGuide(id, agentUse, notes, guides);
  // Given in System Settings, in effect only after Mewla starts again: the daemon restarts, Sessions and Workers keep running.
  const restart = (id: "screen_recording" | "accessibility") => restartWithFollow(id, agentUse, notes, guides);
  const check = (id: "screen_recording" | "accessibility") => checkWithFollow(id, agentUse, notes, guides);
  const settings = (id: "screen_recording" | "accessibility") => settingsAfterRestart(id, agentUse, notes, guides);
  const tried = (id: string) => triedFor(current(), id, agentUse());
  const waits = () => restarting().includes(current()?.id ?? "");
  const fixBrowser = () => {
    const server = untracked(current);
    const fix = untracked(agentUse)?.browser.fix;
    if (server && fix) void changeAgentUse(server, { fix }).then((next) => agentUse.set(next)).catch((error) => console.warn("chrome:", error));
  };
  return (
    <View>
      <Heading title="Privacy & access" />
      <ThisMacOnly />
      <If when={isThisMac(current())}><>
      <Section title="What agents may use on this Mac">
        <Grant testID="mac-access-screen" title="Screen recording" row={row("screen_recording")} grant={grant("screen_recording")} note={notes()["screen_recording"]} onAllow={() => allow("screen_recording")} onRestart={() => restart("screen_recording")} onCheck={() => check("screen_recording")} onSettings={() => settings("screen_recording")} tried={tried("screen_recording")} restarting={waits()} />
        <Grant testID="mac-access-accessibility" title="Accessibility (click and type)" row={row("accessibility")} grant={grant("accessibility")} note={notes()["accessibility"]} onAllow={() => allow("accessibility")} onRestart={() => restart("accessibility")} onCheck={() => check("accessibility")} onSettings={() => settings("accessibility")} tried={tried("accessibility")} restarting={waits()} />
        <ChromeRow access={chromeAccess(agentUse())} fix={fixBrowser} />
      </Section>
      <Section title="New devices">
        <Row testID="mac-access-devices" title="A new phone or browser" value="Asks you first" />
      </Section>
      <If when={watch()}>{(on) => <Section title="Watch">
        <SwitchRow testID="mac-access-watch" title="Notice what changes in your projects" checked={on().enabled} onChange={turnWatch} />
      </Section>}</If>
      </></If>
    </View>
  );
}

/**
 * Labs: trials, each off until turned on. Friends (more/friends: the current computer's, as on the phone), then Screen in Quick Chat (mac/glance.ts): Quick Chat reads the window it opens
 * over, and Brain may act on the screen. Turned on, Mewla takes the person to the first permission it lacks
 * (System Settings at its list, with the panel), so only the switch there is left; the rows stay until both count.
 */
function Labs() {
  const agentUse = signal<AgentUseStatus | null>(null);
  const read = () => {
    const server = untracked(current);
    if (!server || !isThisMac(server)) return;
    void readQuickScreenState();
    void getAgentUse(server).then((status) => agentUse.set(status)).catch(() => agentUse.set(null));
  };
  effect(() => {
    if (connection() !== "connected" || !isThisMac(current())) return;
    untracked(read);
    // macOS gives no event for a grant: read again while the page is open.
    const timer = setInterval(read, 3_000);
    cleanup(() => clearInterval(timer));
  });
  const grants = ["accessibility", "screen_recording"] as const;
  const row = (id: string) => grantRow(grantOf(agentUse()?.computer?.permissions, id)?.state);
  const grant = (id: string) => grantOf(agentUse()?.computer?.permissions, id);
  const missing = () => grants.filter((id) => row(id) !== "allowed");
  const notes = signal<Record<string, GrantNote>>({});
  const guides = useGuideScope();
  const allow = (id: "screen_recording" | "accessibility") => allowWithGuide(id, agentUse, notes, guides);
  const restart = (id: "screen_recording" | "accessibility") => restartWithFollow(id, agentUse, notes, guides);
  const check = (id: "screen_recording" | "accessibility") => checkWithFollow(id, agentUse, notes, guides);
  const settings = (id: "screen_recording" | "accessibility") => settingsAfterRestart(id, agentUse, notes, guides);
  const tried = (id: string) => triedFor(current(), id, agentUse());
  const waits = () => restarting().includes(current()?.id ?? "");
  const turn = (on: boolean) => {
    void setQuickScreen(on).then(() => {
      const first = untracked(missing)[0];
      if (on && first && untracked(() => row(first)) === "allow") allow(first);
    }).catch((error) => {
      console.warn("quick screen:", error);
      read();
    });
  };
  return (
    <View>
      <Heading title="Labs" />
      {/* Friends: the current computer's account and switch, the same sections as the phone's Labs → Friends. */}
      <FriendsSections nav={{ push: openInWindow, pop: () => {} }} />
      <ThisMacOnly />
      <If when={isThisMac(current()) && quickScreen()}><>
        <Section>
          <SwitchRow testID="mac-labs-quick-screen" title="Screen in Quick Chat" checked={quickScreen()?.enabled === true} onChange={turn} />
        </Section>
        <If when={quickScreen()?.enabled && agentUse() && missing().length > 0}><Section>
          <Grant testID="mac-labs-accessibility" title="Accessibility" row={row("accessibility")} grant={grant("accessibility")} note={notes()["accessibility"]} onAllow={() => allow("accessibility")} onRestart={() => restart("accessibility")} onCheck={() => check("accessibility")} onSettings={() => settings("accessibility")} tried={tried("accessibility")} restarting={waits()} />
          <Grant testID="mac-labs-screen" title="Screen recording" row={row("screen_recording")} grant={grant("screen_recording")} note={notes()["screen_recording"]} onAllow={() => allow("screen_recording")} onRestart={() => restart("screen_recording")} onCheck={() => check("screen_recording")} onSettings={() => settings("screen_recording")} tried={tried("screen_recording")} restarting={waits()} />
        </Section></If>
      </></If>
    </View>
  );
}

function Pet() {
  return (
    <View>
      <Heading title="Pet" />
      <Section>
        <Row testID="mac-settings-pet" lead={{ kind: "art", src: pet().art.portrait }} title="Pet" value={pet().name} chevron onPress={() => openInWindow({ name: "settings-pet" })} />
      </Section>
    </View>
  );
}

/** The Settings window's content. */
export function MacSettings() {
  return (
    <View testID="mac-settings" class="flex-1 flex-row text-foreground">
      <View class="border-r border-border" style={{ width: SIDEBAR, paddingTop: MAC_TITLE_BAR.height! + 2, paddingHorizontal: 10 }}
        macos={{ backdrop: { material: "sidebar", blending: "behindWindow" } }} desktop={{ windowDrag: true }}>
        <MaterialTint material="sidebar" />
        <View role="tablist" class="gap-0">
          {PAGES.map((page) => <SidebarRow page={page} />)}
        </View>
      </View>
      <Scroll keyboardShouldPersistTaps="handled" class="flex-1 bg-background" contentStyle={{ paddingHorizontal: 24, paddingTop: 18, paddingBottom: 24 }}>
        <View desktop={{ windowDrag: true }} style={{ height: 4 }} />
        <If when={macSettingsPage() === "general"}><General shortcut={macShortcut} /></If>
        <If when={macSettingsPage() === "connections"}><Connections /></If>
        <If when={macSettingsPage() === "agents"}><Agents /></If>
        <If when={macSettingsPage() === "access"}><Access /></If>
        <If when={macSettingsPage() === "labs"}><Labs /></If>
        <If when={macSettingsPage() === "pet"}><Pet /></If>
      </Scroll>
    </View>
  );
}
