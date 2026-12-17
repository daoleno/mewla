import { cleanup, effect, keymap, Scroll, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { Window } from "nsh/desktop";
import { getAgentUse, getWatch, setWatch, type AgentUseStatus, type WatchSwitch } from "../../core/settings/computer";
import { grantOf, grantRow } from "../../core/settings/macGrants";
import { BrainHostPanel } from "../brain/BrainHostSheet";
import { ComputerPermissions } from "../permissions/ComputerPermissions";
import { itemNames, type PermissionItem } from "../../core/permissions/items";
import { Icon, type IconName } from "../kit/Icon";
import { Meter, Row, RowButton, Section, SwitchRow } from "../kit/kit";
import { Segmented } from "../kit/Segmented";
import manifest from "../nsh.json";
import { desktopUpdateControl } from "../../core/update/desktopUpdate";
import { appUpdateOwner } from "../update/update";
import { appearance, chooseAppearance, type Appearance } from "../more/settings/Settings";
import type { MorePage } from "../more/routes";
import { FriendsSections } from "../more/friends/FriendsSettings";
import { pet } from "../pets/pets";
import { connection, current } from "../session";
import { openPage } from "../shell/nav";
import { openWhatsNew } from "../whatsnew/state";
import { followVirtualScreen, virtualScreenState } from "../more/screen/VirtualScreen";
import { chooseUsage, followUsage, usageLockedText, usageState } from "../more/settings/usage";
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

export type MacSettingsPage = "general" | "connections" | "agents" | "permissions" | "labs" | "pet";
const PAGES: ReadonlyArray<{ key: MacSettingsPage; label: string; icon: IconName }> = [
  { key: "general", label: "General", icon: "settings" },
  { key: "connections", label: "Connections", icon: "link" },
  { key: "agents", label: "Agents", icon: "brain" },
  { key: "permissions", label: "Permissions", icon: "shield-check" },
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

/**
 * A page that lives in the window's own stack (the model providers, the pet, the virtual screen): the window shows it
 * over Brain. The window's own Settings page is not under it: on the Mac this window is the one Settings (owner 12-16).
 */
function openInWindow(route: MorePage): void {
  showMainWindow();
  openPage(route);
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
  followVirtualScreen();
  followUsage();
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
      {/* What the window's own Settings held and this one did not (owner 12-16: one Settings on the Mac). */}
      <If when={isThisMac(current()) && !virtualScreenState().unsupported}><Section>
        <Row testID="mac-settings-virtual-screen" title="Virtual screen" value={virtualScreenState().enabled ? "On" : virtualScreenState().enabled === false ? "Off" : undefined} chevron onPress={() => openInWindow({ name: "settings-virtual-screen" })} />
      </Section></If>
      <If when={usageState().enabled !== null}><Section>
        <SwitchRow testID="mac-settings-usage" title="Share anonymous usage counts" subtitle={usageLockedText(usageState().locked) || usageState().error || undefined}
          checked={usageState().enabled === true} busy={usageState().busy} disabled={usageState().locked !== ""} onChange={chooseUsage} />
      </Section></If>
      <Section>
        <MacVersionRow />
        <Row testID="mac-settings-whats-new" title="What's new" chevron onPress={() => {
          showMainWindow();
          openWhatsNew();
        }} />
        <Row testID="mac-settings-licenses" title="Open-source licenses" chevron onPress={() => openInWindow({ name: "settings-licenses" })} />
      </Section>
    </View>
  );
}

/**
 * "Mewla X" and this app's update in one control (owner 12-17: no way to check from Settings): Check for updates (Up
 * to date once it found none), busy while it looks, the download's share, Restart to update once a newer Mewla is
 * ready, Try again with why it failed. Nothing for a build with no update source (Mewla Dev).
 */
function MacVersionRow() {
  const control = () => desktopUpdateControl(appUpdateOwner().state());
  return (
    <Row testID="mac-settings-version" title={`Mewla ${manifest.version}`} subtitle={control()?.detail}
      value={control()?.value}
      trailing={<If when={control()?.label} else={<If when={control()?.progress !== undefined}><View style={{ width: 64 }}><Meter share={control()!.progress!} tone="meter" height={4} /></View></If>}>{(label) =>
        <RowButton testID="mac-settings-update" label={label()} busy={control()?.busy} onPress={() => appUpdateOwner().press()} />}</If>} />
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
      <WatchSection />
    </View>
  );
}

/** Watch's switch (this Mac's daemon): null hides it (a daemon without /watch, or no Watch on this Mac). */
function WatchSection() {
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
  return (
    <If when={isThisMac(current()) ? watch() : null}>{(on) => <Section title="Watch">
      <SwitchRow testID="mac-access-watch" title="Notice what changes in your projects" checked={on().enabled} onChange={turnWatch} />
    </Section>}</If>
  );
}

/** The row a jump opened Permissions at, and whether the jump opened the window (it closes again once that row is done). */
const permissionsItem = signal<PermissionItem | undefined>(undefined);
let openedForItem = false;

/** Open in a card, a line or Labs, for the computer in use: Settings › Permissions at that row. */
export function openMacPermissions(item?: PermissionItem): void {
  openedForItem = Boolean(item) && !Window.get(MAC_SETTINGS);
  permissionsItem.set(item);
  openMacSettings("permissions");
}

/**
 * Permissions (DESIGN mewla-permissions-settings-1214): the computer in use's, as on the phone, never a choice of
 * computer here; another one's opens in the window's stack. A jump's row done: the window it opened closes and the
 * main window comes back.
 */
function Permissions() {
  const done = () => {
    permissionsItem.set(undefined);
    if (!openedForItem) return;
    openedForItem = false;
    Window.get(MAC_SETTINGS)?.close();
    showMainWindow();
  };
  return (
    <View>
      <Text class="text-caption font-semibold text-muted-foreground">{current() ? `${isThisMac(current()) ? "This Mac" : current()!.name} · in use` : ""}</Text>
      <Heading title="Permissions" />
      <Each of={current() ? [current()!] : []} key={(s) => s.id}>{(s) => (
        <ComputerPermissions server={s()} item={permissionsItem()} nav={{ push: openInWindow, pop: () => {} }} onDone={done} />
      )}</Each>
    </View>
  );
}

/**
 * Labs: trials, each off until turned on. Friends (more/friends: the current computer's, as on the phone), then Screen in Quick Chat (mac/glance.ts): Quick Chat reads the window it opens
 * over, and Brain may act on the screen. Turned on, Mewla takes the person to Permissions at the first grant it lacks;
 * a line says what it still needs, with Open, until both count.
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
  const missing = () => grants.filter((id) => row(id) !== "allowed");
  const turn = (on: boolean) => {
    void setQuickScreen(on).then(() => {
      // Turned on with a grant it needs missing: Permissions, at that grant.
      const first = untracked(missing)[0];
      if (on && first) openMacPermissions(first);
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
          <Row testID="mac-labs-needs" title={`Needs ${itemNames(missing())}`}
            trailing={<RowButton testID="mac-labs-needs-open" label="Open" accessibilityLabel={`Open Permissions: ${itemNames(missing())}`} onPress={() => openMacPermissions(missing()[0])} />} />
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
        <If when={macSettingsPage() === "permissions"}><Permissions /></If>
        <If when={macSettingsPage() === "labs"}><Labs /></If>
        <If when={macSettingsPage() === "pet"}><Pet /></If>
      </Scroll>
    </View>
  );
}
